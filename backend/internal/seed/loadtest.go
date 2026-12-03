package seed

import (
	"context"
	"log/slog"
	"math/rand/v2"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Load test on prod (temporary): dedicated tenant, identified by slug AND domain – only this one gets deleted again.
const (
	LoadtestSlug   = "loadtest"
	loadtestDomain = "loadtest.teamguess.local"
)

// IsLoadtest: tenant was created by EnsureLoadtest.
func IsLoadtest(t store.Tenant) bool {
	if t.Slug != LoadtestSlug {
		return false
	}
	for _, d := range t.EmailDomains {
		if d == loadtestDomain {
			return true
		}
	}
	return false
}

// EnsureLoadtest creates the load test tenant with n people (idempotent, no daily limit).
func EnsureLoadtest(ctx context.Context, d *db.DB, st storage.Store, n int) error {
	if t, err := store.GetTenantBySlug(ctx, d.Sys, LoadtestSlug); err == nil {
		if !IsLoadtest(t) {
			slog.Warn("loadtest: Slug belegt von echtem Mandanten – übersprungen")
		}
		return nil
	}
	off := 0
	t, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Lasttest", Slug: LoadtestSlug,
		EmailDomains: []string{loadtestDomain},
		Settings:     store.TenantSettings{Timezone: "Europe/Berlin", DailyQuestionLimit: &off}}, nil)
	if err != nil {
		return err
	}
	people, err := createOrg(ctx, d, st, t, deptsDE, locationsDE, n, loadtestDomain, rand.New(rand.NewPCG(4711, 1)), orgOpts{photos: true})
	if err != nil {
		return err
	}
	slog.Info("loadtest: Mandant angelegt", "users", len(people))
	return nil
}

// RemoveLoadtest deletes the load test tenant including its data (cascade) and photos.
func RemoveLoadtest(ctx context.Context, d *db.DB, st storage.Store) error {
	t, err := store.GetTenantBySlug(ctx, d.Sys, LoadtestSlug)
	if err != nil || !IsLoadtest(t) {
		return nil
	}
	if l, ok := st.(storage.Lister); ok {
		if objs, err := l.List(ctx, t.ID.String()+"/"); err == nil {
			for _, o := range objs {
				_ = st.Delete(ctx, o.Key)
			}
		}
	}
	if err := pgx.BeginFunc(ctx, d.Sys, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, t.ID)
		return err
	}); err != nil {
		return err
	}
	slog.Info("audit: tenant deleted", "tenant", t.ID, "slug", t.Slug, "reason", "loadtest cleanup", "critical", true)
	return nil
}
