package game_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// TestReferralOnLogin checks the invitation rules against the local database (docker compose up);
// without database/Redis the test is skipped.
func TestReferralOnLogin(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)

	mkTenant := func(slug string) store.Tenant {
		tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
		return tn
	}
	a, b := mkTenant("ref-a-"+uuid.NewString()[:8]), mkTenant("ref-b-"+uuid.NewString()[:8])
	mkUser := func(tn store.Tenant, name string) uuid.UUID {
		var id uuid.UUID
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			id, e = store.CreateUser(ctx, tx, tn.ID, nil, name+"@example.com", name, "player")
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	codeOf := func(tn store.Tenant, user uuid.UUID) string {
		var code string
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			code, e = store.GetOrCreateReferralCode(ctx, tx, user, tn.ID, game.NewReferralCode)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return code
	}
	points := func(tn store.Tenant, user uuid.UUID) int64 {
		var st store.PlayerStats
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			st, e = store.GetStats(ctx, tx, user)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return st.Points
	}

	inviter := mkUser(a, "inviter")
	code := codeOf(a, inviter)
	if again := codeOf(a, inviter); again != code {
		t.Fatalf("code must be stable: %s vs %s", code, again)
	}
	if eng.OnLogin(ctx, a, inviter, code).Credited {
		t.Error("self-referral must not be credited")
	}

	invitee := mkUser(a, "invitee")
	if !eng.OnLogin(ctx, a, invitee, code).Credited {
		t.Fatal("first login via referral must be credited")
	}
	if eng.OnLogin(ctx, a, invitee, code).Credited {
		t.Error("second login must not credit again")
	}
	// small team (≤ ReferralBoostPlayers players): the invitation counts double
	if got := points(a, inviter); got != 2*game.ReferralPoints {
		t.Errorf("inviter points: got %d want %d", got, 2*game.ReferralPoints)
	}

	// existing user (already logged in) yields no points
	existing := mkUser(a, "existing")
	eng.OnLogin(ctx, a, existing, "")
	if eng.OnLogin(ctx, a, existing, code).Credited {
		t.Error("existing user must not be credited")
	}

	// code from another tenant is invisible due to RLS
	foreign := mkUser(b, "foreign")
	if eng.OnLogin(ctx, b, foreign, code).Credited {
		t.Error("cross-tenant code must not be credited")
	}

	// inviters with opt-out or a deactivated account get nothing
	for _, col := range []string{"admin_opt_out", "account_enabled"} {
		inv := mkUser(a, "inv-"+col)
		c := codeOf(a, inv)
		val := col == "admin_opt_out" // opt-out=true or account_enabled=false
		if _, err := d.Sys.Exec(ctx, `UPDATE users SET `+col+`=$2 WHERE id=$1`, inv, val); err != nil {
			t.Fatal(err)
		}
		if eng.OnLogin(ctx, a, mkUser(a, "new-"+col), c).Credited {
			t.Errorf("%s inviter must not be credited", col)
		}
	}
	if got := points(a, inviter); got != 2*game.ReferralPoints {
		t.Errorf("inviter points changed: %d", got)
	}
}

// TestPromotionOnLogin checks the employee → player unlock per tenant status (local DB, otherwise skip).
func TestPromotionOnLogin(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS gesetzt")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("keine Datenbank: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)

	mkTenant := func(slug, status string) store.Tenant {
		tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Status: status}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID) })
		return tn
	}
	suffix := uuid.NewString()[:8]
	active, invite := mkTenant("pro-a-"+suffix, store.TenantActive), mkTenant("pro-i-"+suffix, store.TenantInvite)
	mkUser := func(tn store.Tenant, name, role string) uuid.UUID {
		var id uuid.UUID
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			id, e = store.CreateUser(ctx, tx, tn.ID, nil, name+"@example.com", name, role)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	roleOf := func(tn store.Tenant, id uuid.UUID) string {
		var u store.User
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			u, e = store.GetUser(ctx, tx, id)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return u.Role
	}
	codeOf := func(tn store.Tenant, user uuid.UUID) string {
		var code string
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			var e error
			code, e = store.GetOrCreateReferralCode(ctx, tx, user, tn.ID, game.NewReferralCode)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return code
	}

	// status "active": employee automatically becomes a player on login
	emp := mkUser(active, "emp", store.RoleEmployee)
	if res := eng.OnLogin(ctx, active, emp, ""); !res.Promoted || roleOf(active, emp) != store.RolePlayer {
		t.Errorf("active: employee must be promoted, got %+v role=%s", res, roleOf(active, emp))
	}
	// admins stay unchanged
	for _, tn := range []store.Tenant{active, invite} {
		adm := mkUser(tn, "adm-"+tn.Slug, store.RoleTenantAdmin)
		if res := eng.OnLogin(ctx, tn, adm, ""); res.Promoted || roleOf(tn, adm) != store.RoleTenantAdmin {
			t.Errorf("%s: admin must stay admin, got %+v", tn.Status, res)
		}
	}

	// status "invite": without a code you stay an employee
	lonely := mkUser(invite, "lonely", store.RoleEmployee)
	if res := eng.OnLogin(ctx, invite, lonely, ""); res.Promoted || roleOf(invite, lonely) != store.RoleEmployee {
		t.Errorf("invite without code must not promote, got %+v", res)
	}
	// … not even with codes from employees, deactivated players or from other tenants
	empInviter := mkUser(invite, "emp-inviter", store.RoleEmployee)
	disabled := mkUser(invite, "disabled-inviter", store.RolePlayer)
	if _, err := d.Sys.Exec(ctx, `UPDATE users SET account_enabled=false WHERE id=$1`, disabled); err != nil {
		t.Fatal(err)
	}
	foreign := mkUser(active, "foreign-inviter", store.RolePlayer)
	for name, code := range map[string]string{"employee": codeOf(invite, empInviter), "disabled": codeOf(invite, disabled),
		"foreign": codeOf(active, foreign)} {
		u := mkUser(invite, "bad-"+name, store.RoleEmployee)
		if res := eng.OnLogin(ctx, invite, u, code); res.Promoted || res.Credited || roleOf(invite, u) != store.RoleEmployee {
			t.Errorf("invite with %s code must not promote, got %+v", name, res)
		}
	}

	// valid code of a player → unlock + points
	inviter := mkUser(invite, "inviter", store.RolePlayer)
	code := codeOf(invite, inviter)
	invitee := mkUser(invite, "invitee", store.RoleEmployee)
	if res := eng.OnLogin(ctx, invite, invitee, code); !res.Promoted || !res.Credited || roleOf(invite, invitee) != store.RolePlayer {
		t.Errorf("invite with valid code must promote + credit, got %+v", res)
	}
	// employee who already logged in (lonely) later gets an invitation → unlock + points (once)
	if res := eng.OnLogin(ctx, invite, lonely, code); !res.Promoted || !res.Credited || roleOf(invite, lonely) != store.RolePlayer {
		t.Errorf("later invite must promote + credit, got %+v", res)
	}
	if res := eng.OnLogin(ctx, invite, lonely, code); res.Promoted || res.Credited {
		t.Errorf("repeated login must neither promote nor credit, got %+v", res)
	}
	// an admin code is valid too
	adminInv := mkUser(invite, "admin-inviter", store.RoleTenantAdmin)
	viaAdmin := mkUser(invite, "via-admin", store.RoleEmployee)
	if res := eng.OnLogin(ctx, invite, viaAdmin, codeOf(invite, adminInv)); !res.Promoted {
		t.Errorf("admin code must promote, got %+v", res)
	}
}
