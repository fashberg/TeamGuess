package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
	"github.com/teamguess/backend/internal/tenantio"
)

// ---- Nightly demo tenant reset (jobs.KindDemoReset) ----
//
// Every night (jobs.DemoResetHours, tenant's local time) each demo tenant goes back to its seeded state: all guest
// accounts and everything created or changed in the tenant (questions, suggestions, reports, family entries, chats,
// photos, join/lobby links, game data, leaderboards, game settings) is replaced, and the shared AI pool is refilled.
//
// The pristine state is kept as a tenant archive (tenantio, the format of the super admin backup) under
// demoSnapshotKey – outside the tenant's storage prefix, so the media proxy never serves it. A reset restores that
// snapshot. Without a usable snapshot (first run, snapshot of another app build, broken file, or after a super admin
// regenerated the demo data) the tenant is wiped, its dataset generated again (seed.GenerateDemoDataset, dataset
// from DEMO_TENANTS) and a new snapshot taken. Only tenants with settings.demo are ever touched.

// demoSnapshotKey: storage key of a demo tenant's pristine snapshot.
func demoSnapshotKey(tenantID uuid.UUID) string { return "_demo/" + tenantID.String() + ".zip" }

// demoTenantTables: tenant-scoped tables a tenant archive doesn't cover (tenantio.SkippedTables) that hold data
// visitors can create – emptied by the reset.
var demoTenantTables = []string{"chat_conversations", "chat_mail_digests", "push_subscriptions", "tenant_invite_codes",
	"invitations", "lobby_links", "family_mod_rejections", "question_of_day_personal", "duel_queue", "duels",
	"oauth_codes", "oauth_tokens", "oauth_grants"}

// ResetDemoTenant resets one demo tenant to its seeded state (job handler of jobs.KindDemoReset; no-op for
// tenants that are not demo tenants).
func (s *Server) ResetDemoTenant(ctx context.Context, tenantID uuid.UUID) error {
	t, err := store.GetTenant(ctx, s.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	if !t.Settings.Demo {
		slog.Warn("demo reset skipped: not a demo tenant", "tenant", t.Slug)
		return nil
	}
	lockKey := "demo:generate:" + t.ID.String() // shared with "Generate demo data" (demo.go)
	if ok, err := s.RDB.SetNX(ctx, lockKey, "1", 15*time.Minute).Result(); err == nil && !ok {
		return errors.New("demo reset: tenant busy")
	}
	defer s.RDB.Del(context.WithoutCancel(ctx), lockKey)
	start := time.Now()
	res, source, err := s.resetDemoData(ctx, t)
	if err != nil {
		slog.Error("demo reset failed", "tenant", t.Slug, "err", err)
		return err
	}
	if err := s.DB.InSys(ctx, func(tx pgx.Tx) error {
		for _, tb := range demoTenantTables {
			if _, err := tx.Exec(ctx, `DELETE FROM `+pgx.Identifier{tb}.Sanitize()+` WHERE tenant_id=$1`, t.ID); err != nil {
				return fmt.Errorf("demo reset %s: %w", tb, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	chatFiles := s.deleteStoragePrefix(ctx, storage.ChatPrefix(t.ID))
	if err := store.ResetDemoAI(ctx, s.DB.Sys, t.ID); err != nil {
		return err
	}
	s.afterTenantImport(ctx, t, res)
	slog.Info("audit: demo tenant reset", "tenant", t.Slug, "source", source, "removedUsers", len(res.OldUserIDs),
		"users", res.Counts["users"], "persons", res.Counts["family_persons"], "chatFiles", chatFiles,
		"dur", time.Since(start), "auto", true, "critical", true)
	return nil
}

// resetDemoData replaces the tenant's people and game data: from the snapshot if possible ("snapshot"), otherwise
// wipe + generate + new snapshot ("generated").
func (s *Server) resetDemoData(ctx context.Context, t store.Tenant) (tenantio.Result, string, error) {
	if path, ok := s.loadDemoSnapshot(ctx, t); ok {
		defer os.Remove(path)
		res, err := tenantio.Import(ctx, s.DB, s.Storage, t, path, tenantio.DefaultLimits)
		if err == nil {
			return res, "snapshot", nil
		}
		slog.Warn("demo reset: snapshot not restored, generating the demo data again", "tenant", t.Slug, "err", err)
	}
	res, err := tenantio.Wipe(ctx, s.DB, s.Storage, t)
	if err != nil {
		return res, "", err
	}
	n, err := seed.GenerateDemoDataset(ctx, s.DB, s.Storage, t, seed.DemoDatasetOf(seed.ParseDemoTenants(s.Cfg.DemoTenants), t.Slug))
	if err != nil {
		return res, "", err
	}
	res.Counts["users"] = n
	if err := s.saveDemoSnapshot(ctx, t); err != nil { // the reset itself succeeded; the next one generates again
		slog.Warn("demo reset: snapshot not saved", "tenant", t.Slug, "err", err)
	}
	return res, "generated", nil
}

// loadDemoSnapshot copies the tenant's snapshot into a temp file; false if there is none or it belongs to another
// app build (the seed data may have changed with it).
func (s *Server) loadDemoSnapshot(ctx context.Context, t store.Tenant) (string, bool) {
	rc, _, _, err := s.Storage.Get(ctx, demoSnapshotKey(t.ID))
	if err != nil {
		return "", false
	}
	defer rc.Close()
	tmp, err := os.CreateTemp("", "demo-snapshot-*.zip")
	if err != nil {
		return "", false
	}
	_, err = io.Copy(tmp, rc)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		var m tenantio.Manifest
		if m, err = tenantio.ReadManifest(tmp.Name()); err == nil && m.App != tenantio.AppBuild() {
			err = fmt.Errorf("snapshot of build %q", m.App)
		}
	}
	if err != nil {
		slog.Info("demo reset: snapshot not usable", "tenant", t.Slug, "err", err)
		os.Remove(tmp.Name())
		return "", false
	}
	return tmp.Name(), true
}

// saveDemoSnapshot exports the tenant (freshly generated demo data) as its new snapshot.
func (s *Server) saveDemoSnapshot(ctx context.Context, t store.Tenant) error {
	var buf bytes.Buffer
	if _, err := tenantio.Export(ctx, s.DB, s.Storage, t, &buf); err != nil {
		return err
	}
	return s.Storage.Put(ctx, demoSnapshotKey(t.ID), buf.Bytes(), "application/zip")
}

// dropDemoSnapshot: the demo data was regenerated by hand – the next reset takes a new snapshot.
func (s *Server) dropDemoSnapshot(ctx context.Context, tenantID uuid.UUID) {
	if err := s.Storage.Delete(ctx, demoSnapshotKey(tenantID)); err != nil {
		slog.Debug("demo snapshot not deleted", "tenant", tenantID, "err", err)
	}
}

// deleteStoragePrefix deletes all files under prefix (stores without listing: nothing) and returns the count.
func (s *Server) deleteStoragePrefix(ctx context.Context, prefix string) int {
	l, ok := s.Storage.(storage.Lister)
	if !ok {
		return 0
	}
	objs, err := l.List(ctx, prefix)
	if err != nil {
		slog.Warn("storage list", "prefix", prefix, "err", err)
		return 0
	}
	n := 0
	for _, o := range objs {
		if s.Storage.Delete(ctx, o.Key) == nil {
			n++
		}
	}
	return n
}
