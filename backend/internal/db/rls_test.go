package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/store"
)

// TestTenantIsolation checks that the app pool (RLS) never sees data of other tenants.
// Requires the local database (docker compose up); skipped otherwise.
func TestTenantIsolation(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close) // registered first → runs last (after deleting the test tenants)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	mk := func(slug string) uuid.UUID {
		tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
		return tn.ID
	}
	a, b := mk("rls-a-"+uuid.NewString()[:8]), mk("rls-b-"+uuid.NewString()[:8])

	var userB uuid.UUID
	if err := d.InTenant(ctx, b, func(tx pgx.Tx) error {
		var e error
		userB, e = store.CreateUser(ctx, tx, b, nil, "b@example.com", "Bea", "player")
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// The expected insert error aborts the transaction; the return value is therefore irrelevant.
	_ = d.InTenant(ctx, a, func(tx pgx.Tx) error {
		users, total, err := store.ListUsers(ctx, tx, store.UserFilter{})
		if err != nil {
			return err
		}
		if total != 0 || len(users) != 0 {
			t.Errorf("tenant A sees %d users of tenant B", total)
		}
		if _, err := store.GetUser(ctx, tx, userB); err != store.ErrNotFound {
			t.Errorf("tenant A can read user of B: %v", err)
		}
		// Writing into another tenant must fail on WITH CHECK.
		if _, err := tx.Exec(ctx, `INSERT INTO departments (tenant_id, name) VALUES ($1, 'x')`, b); err == nil {
			t.Error("tenant A could insert into tenant B")
		}
		return nil
	})

	// Without a tenant set, the app pool sees nothing at all.
	var n int
	if err := d.App.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("app pool without tenant sees %d users", n)
	}
}
