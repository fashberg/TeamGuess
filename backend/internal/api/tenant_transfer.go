package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
	"github.com/teamguess/backend/internal/tenantio"
)

// Tenant export/import (super admins only): GET /api/admin/tenants/{id}/export streams a ZIP with all people,
// properties, relations, players, scores, trainer data, history and photos; POST /api/admin/tenants/{id}/import
// replaces all of that in an existing tenant (multipart: "confirm" = tenant slug, "file" = the ZIP).
// Format and table decisions: internal/tenantio and docs/REFERENCE.md "Tenant export/import".

func (s *Server) transferTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	if !requireSuper(w, r) {
		return store.Tenant{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	return t, true
}

func (s *Server) adminBackupTenant(w http.ResponseWriter, r *http.Request) {
	t, ok := s.transferTenant(w, r)
	if !ok {
		return
	}
	name := fmt.Sprintf("teamguess-backup-%s-%s.zip", t.Slug, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	start := time.Now()
	m, err := tenantio.Export(r.Context(), s.DB, s.Storage, t, w)
	if err != nil {
		slog.ErrorContext(r.Context(), "tenant export failed", "tenant", t.Slug, "err", err)
		panic(http.ErrAbortHandler) // headers are out: abort the connection so the download fails visibly
	}
	slog.InfoContext(r.Context(), "audit: tenant backup downloaded", "tenant", t.Slug, "by", principal(r).UserID, "users", m.Counts["users"],
		"persons", m.Counts["family_persons"], "media", m.Media, "missingMedia", m.MissingMedia, "dur", time.Since(start), "critical", true)
}

func (s *Server) adminRestoreTenant(w http.ResponseWriter, r *http.Request) {
	t, ok := s.transferTenant(w, r)
	if !ok {
		return
	}
	maxBytes := int64(max(s.Cfg.TenantImportMaxMB, 1)) << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1<<20)
	// The lock lives only briefly and is renewed while the restore runs: an API stopped mid-restore (rollout,
	// local restart) must not block the tenant for long.
	lockKey := "tenant:import:" + t.ID.String()
	if ok, err := s.RDB.SetNX(r.Context(), lockKey, "1", importLockTTL).Result(); err == nil && !ok {
		// read the upload before answering – an early answer to a large unread body resets the connection and the
		// browser would only show a network error instead of the message
		_, _ = io.Copy(io.Discard, r.Body)
		writeErr(w, http.StatusConflict, "already_running")
		return
	}
	renew, stopRenew := context.WithCancel(context.WithoutCancel(r.Context()))
	go func() {
		tick := time.NewTicker(importLockTTL / 3)
		defer tick.Stop()
		for {
			select {
			case <-renew.Done():
				return
			case <-tick.C:
				s.RDB.Expire(renew, lockKey, importLockTTL)
			}
		}
	}()
	defer func() {
		stopRenew()
		s.RDB.Del(context.WithoutCancel(r.Context()), lockKey)
	}()
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	tmp, err := os.CreateTemp("", "tenant-import-*.zip")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	var confirm string
	var size int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeUploadErr(w, err)
			return
		}
		switch part.FormName() {
		case "confirm":
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			confirm = strings.TrimSpace(string(b))
		case "file":
			if size, err = io.Copy(tmp, io.LimitReader(part, maxBytes+1)); err != nil {
				writeUploadErr(w, err)
				return
			}
			if size > maxBytes {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "too_large", "maxMb": s.Cfg.TenantImportMaxMB})
				return
			}
		}
		part.Close()
	}
	if size == 0 {
		writeErr(w, http.StatusBadRequest, "file_required")
		return
	}
	// typed confirmation is checked server-side too: the import irreversibly replaces all data
	if !strings.EqualFold(confirm, t.Slug) {
		writeErr(w, http.StatusBadRequest, "confirm_mismatch")
		return
	}
	if err := tmp.Close(); err != nil {
		s.fail(w, r, err)
		return
	}

	// don't stop halfway when the browser goes away (the transaction would roll back, but finishing is cleaner)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	start := time.Now()
	lim := tenantio.DefaultLimits
	lim.CanDecrypt = func(enc string) bool { _, err := s.Box.Decrypt(enc); return err == nil } // TOTP: same ENCRYPTION_KEY?
	res, err := tenantio.Import(ctx, s.DB, s.Storage, t, tmp.Name(), lim)
	if err != nil {
		var ie tenantio.Error
		if errors.As(err, &ie) {
			slog.WarnContext(r.Context(), "tenant import refused", "tenant", t.Slug, "err", err)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": ie.Code, "detail": ie.Detail})
			return
		}
		s.fail(w, r, err)
		return
	}
	s.afterTenantImport(ctx, t, res)
	slog.InfoContext(r.Context(), "audit: tenant restored (all data replaced)", "tenant", t.Slug, "by", principal(r).UserID,
		"source", res.Source.Slug, "sourceId", res.Source.ID, "users", res.Counts["users"], "persons", res.Counts["family_persons"],
		"media", res.Media, "remapped", res.Remapped, "keptUsers", res.KeptUsers, "dur", time.Since(start), "critical", true)
	writeJSON(w, http.StatusOK, res)
}

// afterTenantImport: end the sessions of all replaced/imported accounts (kept super admins excepted), rebuild
// the leaderboards from points_ledger and drop every cache that may hold the old data.
func (s *Server) afterTenantImport(ctx context.Context, t store.Tenant, res tenantio.Result) {
	kept := map[uuid.UUID]bool{}
	for _, id := range res.KeptIDs {
		kept[id] = true
	}
	ids := append(append([]uuid.UUID{}, res.OldUserIDs...), res.NewUserIDs...)
	for _, id := range ids {
		if kept[id] {
			continue
		}
		s.Sessions.DestroyUser(ctx, id)
		s.Engine.InvalidateTrainer(id)
	}
	s.Board.SetHidden(ctx, t.ID, false) // drops the hidden set and all leaderboard keys (rebuilt on demand)
	s.Engine.InvalidateDirectory(t.ID)
	s.invalidateTenant(t.ID)
	s.userMu.Lock()
	clear(s.activeCache)
	clear(s.photoCache)
	s.userMu.Unlock()
}

// importLockTTL: lifetime of the restore lock (renewed every third of it while the restore runs).
const importLockTTL = 2 * time.Minute

func writeUploadErr(w http.ResponseWriter, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	writeErr(w, http.StatusBadRequest, "bad_request")
}

// adminDeleteTenant: DELETE /api/admin/tenants/{id} {confirm: slug} (super admins) – deletes the tenant with all
// its data (DB cascade), photos/uploads and caches, and ends the sessions of its accounts. The super admin's
// own tenant can't be deleted. Demo tenants listed in DEMO_TENANTS are created again on the next API start.
func (s *Server) adminDeleteTenant(w http.ResponseWriter, r *http.Request) {
	t, ok := s.transferTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	// typed confirmation is checked server-side too: deleting cannot be undone
	if !strings.EqualFold(strings.TrimSpace(in.Confirm), t.Slug) {
		writeErr(w, http.StatusBadRequest, "confirm_mismatch")
		return
	}
	if t.ID == principal(r).TenantID {
		writeErr(w, http.StatusConflict, "own_tenant")
		return
	}
	ctx := context.WithoutCancel(r.Context()) // finish even when the browser goes away
	users, media, err := s.DeleteTenant(ctx, t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: tenant deleted", "tenant", t.ID, "slug", t.Slug, "name", t.Name, "edition", t.Edition,
		"users", users, "media", media, "by", principal(r).UserID, "critical", true)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "users": users, "media": media})
}

// DeleteTenant deletes a tenant with all its data (DB cascade), photos/uploads, demo snapshot, sessions and caches.
// Shared by the admin handler and the `server delete-tenant` command (in-memory caches of other processes are
// not reached – restart the API after deleting from the command line). Returns the number of accounts and files.
func (s *Server) DeleteTenant(ctx context.Context, t store.Tenant) (users, media int, err error) {
	rows, _ := s.DB.Sys.Query(ctx, `SELECT id FROM users WHERE tenant_id=$1`, t.ID)
	userIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, 0, err
	}
	if _, err := s.DB.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, t.ID); err != nil {
		return 0, 0, err
	}
	media = s.deleteStoragePrefix(ctx, t.ID.String()+"/") // photos and uploads live under <tenant id>/
	s.dropDemoSnapshot(ctx, t.ID)
	for _, id := range userIDs {
		s.Sessions.DestroyUser(ctx, id)
		s.Engine.InvalidateTrainer(id)
	}
	s.Board.SetHidden(ctx, t.ID, false) // drops the leaderboard keys
	s.Engine.InvalidateDirectory(t.ID)
	s.invalidateTenant(t.ID)
	return len(userIDs), media, nil
}
