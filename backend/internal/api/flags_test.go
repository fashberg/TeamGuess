package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

func TestAdminFlags(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "flags.test")
	admin := e.user(tn, "admin@flags.test", store.RoleTenantAdmin)
	player := e.user(tn, "p@flags.test", store.RolePlayer)
	other := e.user(tn, "o@flags.test", store.RolePlayer)
	adminC := e.session(tn, admin, store.RoleTenantAdmin, "admin@flags.test")
	playerC := e.session(tn, player, store.RolePlayer, "p@flags.test")

	var flagID uuid.UUID
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		for _, rule := range []string{"too_fast_accurate", "robotic_cadence"} {
			if _, err := store.UpsertOpenFlag(ctx, tx, tn.ID, player, rule, map[string]any{"answered": 77}, 0); err != nil {
				return err
			}
		}
		if err := store.SetLeaderboardHidden(ctx, tx, player, true); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT id FROM player_flags WHERE user_id=$1 AND rule='too_fast_accurate'`, player).Scan(&flagID)
	}); err != nil {
		t.Fatal(err)
	}

	// Admins only
	if r := e.do("GET", "/api/admin/flags", nil, playerC); r.code != 403 {
		t.Fatalf("player: %d", r.code)
	}
	r := e.do("GET", "/api/admin/flags", nil, adminC)
	if r.code != 200 {
		t.Fatalf("list: %d %v", r.code, r.body)
	}
	flags := r.body["flags"].([]any)
	hidden := r.body["hidden"].([]any)
	if len(flags) != 2 || len(hidden) != 1 {
		t.Fatalf("flags %v hidden %v", flags, hidden)
	}
	f0 := flags[0].(map[string]any)
	if f0["userName"] != "p@flags.test" || f0["leaderboardHidden"] != true || f0["details"].(map[string]any)["answered"] != float64(77) {
		t.Fatalf("flag %v", f0)
	}

	// Resolve with unhide
	if r := e.do("POST", "/api/admin/flags/"+flagID.String()+"/resolve", map[string]any{"unhide": true}, adminC); r.code != 200 {
		t.Fatalf("resolve: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/flags/"+flagID.String()+"/resolve", nil, adminC); r.code != 404 {
		t.Fatalf("zweimal erledigt: %d", r.code)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1 AND leaderboard_hidden`, player); n != 0 {
		t.Fatal("nicht eingeblendet")
	}
	r = e.do("GET", "/api/admin/flags?status=resolved", nil, adminC)
	if got := r.body["flags"].([]any); len(got) != 1 || got[0].(map[string]any)["resolvedBy"] != "admin@flags.test" {
		t.Fatalf("resolved %v", got)
	}

	// Manually hide and show
	if r := e.do("PUT", "/api/admin/users/"+other.String()+"/leaderboard", map[string]any{"hidden": true}, adminC); r.code != 200 {
		t.Fatalf("hide: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1 AND leaderboard_hidden`, other); n != 1 {
		t.Fatal("nicht ausgeblendet")
	}
	if r := e.do("PUT", "/api/admin/users/"+other.String()+"/leaderboard", map[string]any{}, adminC); r.code != 400 {
		t.Fatalf("ohne hidden: %d", r.code)
	}
	if r := e.do("PUT", "/api/admin/users/"+uuid.NewString()+"/leaderboard", map[string]any{"hidden": true}, adminC); r.code != 404 {
		t.Fatalf("unbekannt: %d", r.code)
	}
	// Admin user list shows the status
	r = e.do("GET", "/api/admin/users?q=o@flags", nil, adminC)
	if u := r.body["users"].([]any); len(u) != 1 || u[0].(map[string]any)["leaderboardHidden"] != true {
		t.Fatalf("admin users %v", r.body)
	}
}

func TestDirectoryLookupLimits(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false, "lookup.test")
	admin := e.user(tn, "admin@lookup.test", store.RoleTenantAdmin)
	player := e.user(tn, "p@lookup.test", store.RolePlayer)
	adminC := e.session(tn, admin, store.RoleTenantAdmin, "admin@lookup.test")
	playerC := e.session(tn, player, store.RolePlayer, "p@lookup.test")
	t.Cleanup(func() {
		for _, k := range []string{"search", "profile", "people", "random"} {
			e.s.RDB.Del(context.Background(), "lk:"+k+":"+player.String(), "lk:"+k+":"+admin.String())
		}
	})

	// Search only from 2 characters
	for _, q := range []string{"", "a", "%20b%20"} {
		if r := e.do("GET", "/api/directory/users?q="+q, nil, playerC); r.code != 400 || r.body["error"] != "query_too_short" {
			t.Fatalf("q=%q: %d %v", q, r.code, r.body)
		}
	}
	if r := e.do("GET", "/api/company-questions/people?q=a", nil, playerC); r.code != 400 {
		t.Fatalf("company people: %d", r.code)
	}
	if r := e.do("GET", "/api/directory/users?q=ad", nil, playerC); r.code != 200 {
		t.Fatalf("q=ad: %d %v", r.code, r.body)
	}
	// Limit per hour → 429 rate_limited
	e.s.RDB.Set(context.Background(), "lk:search:"+player.String(), lookupSearch, 0)
	if r := e.do("GET", "/api/directory/users?q=ad", nil, playerC); r.code != 429 || r.body["error"] != "rate_limited" {
		t.Fatalf("limit: %d %v", r.code, r.body)
	}
	e.s.RDB.Set(context.Background(), "lk:profile:"+player.String(), lookupProfile, 0)
	if r := e.do("GET", "/api/people/"+admin.String(), nil, playerC); r.code != 429 {
		t.Fatalf("profile limit: %d", r.code)
	}
	// Admins are exempt
	e.s.RDB.Set(context.Background(), "lk:profile:"+admin.String(), lookupProfile*10, 0)
	if r := e.do("GET", "/api/people/"+player.String(), nil, adminC); r.code != 200 {
		t.Fatalf("admin: %d %v", r.code, r.body)
	}
}

func TestReadyz(t *testing.T) {
	e := newManualEnv(t)
	if w := e.raw("GET", "/readyz", "", nil); w.Code != 200 {
		t.Fatalf("readyz: %d %s", w.Code, w.Body.String())
	}
	e.s.StartDrain()
	if w := e.raw("GET", "/readyz", "", nil); w.Code != 503 {
		t.Fatalf("draining: %d", w.Code)
	}
	if w := e.raw("GET", "/healthz", "", nil); w.Code != 200 { // liveness stays green
		t.Fatalf("healthz: %d", w.Code)
	}
}
