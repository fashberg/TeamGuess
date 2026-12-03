package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Hidden org chart bonus: first 3 wins a day earn points (points + XP + ledger), the 4th is capped at 0, invalid 400.
func TestGameEggWin(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "egg.test")
	mk := func(name string) uuid.UUID {
		return e.user(tn, name+"."+uuid.NewString()[:6]+"@egg.test", store.RolePlayer)
	}
	lead, r1, r2, other := mk("lead"), mk("r1"), mk("r2"), mk("other")
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE users SET manager_id=$1 WHERE id = ANY($2)`, lead, []uuid.UUID{r1, r2})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.s.Engine.InvalidateDirectory(tn.ID)
	c := e.sessionFor(tn, other, store.RolePlayer).cookies

	// lead + only one report → invalid
	if r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": []uuid.UUID{lead, r1, other}}, c...); r.code != 400 || r.body["error"] != "invalid_selection" {
		t.Fatalf("invalid: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": []uuid.UUID{lead, r1, uuid.New()}}, c...); r.code != 400 {
		t.Fatalf("unknown id: %d %v", r.code, r.body)
	}
	for round := 1; round <= 4; round++ {
		r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": []uuid.UUID{lead, r1, r2, r2}}, c...)
		wantPts, wantCap := float64(150), false
		if round == 4 {
			wantPts, wantCap = 0, true
		}
		if r.code != 200 || r.body["points"] != wantPts || r.body["people"] != float64(3) || r.body["round"] != float64(round) || r.body["capped"] != wantCap {
			t.Fatalf("win %d: %d %v", round, r.code, r.body)
		}
	}
	if n := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, other); n != 450 {
		t.Errorf("player_stats.points = %d", n)
	}
	if n := e.count(`SELECT xp FROM player_stats WHERE user_id=$1`, other); n != 450 {
		t.Errorf("player_stats.xp = %d", n)
	}
	if n := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1 AND reason='easter_egg'`, other); n != 450 {
		t.Errorf("ledger = %d", n)
	}
	if n := e.count(`SELECT wins*1000 + points FROM easter_egg_wins WHERE user_id=$1`, other); n != 4450 {
		t.Errorf("daily row (wins*1000+points) = %d", n)
	}

	// privacy purge removes the claim
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error { _, err := store.PurgeGameData(ctx, tx, other); return err }); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM easter_egg_wins WHERE user_id=$1`, other); n != 0 {
		t.Errorf("purge: %d claims left", n)
	}

}

// Family edition: ids are family tree persons of the viewer; a complete family wins, an incomplete one, pets and
// persons hidden by the visibility filter are invalid; points/rounds are shared with the company logic.
func TestGameEggWinFamily(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, ca := e.famPlayer(tn, "anna-egg."+uuid.NewString()[:6]+"@fam.test")
	adminID := e.user(tn, "admin-egg."+uuid.NewString()[:6]+"@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Ei", "gender": "f",
		"birthDate": "1980-01-01"}, ca), "person")
	add := func(given, gender, kind, other string, extra map[string]any) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Ei", "gender": gender}
		if kind != "" {
			body["relation"] = map[string]any{"kind": kind, "otherId": other}
		}
		for k, v := range extra {
			body[k] = v
		}
		r := e.do("POST", "/api/admin/family/persons", body, cadm)
		if r.code != 201 {
			t.Fatalf("add %s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	father := func(par, child string) {
		t.Helper()
		if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "father", "personId": par, "otherId": child}, cadm); r.code != 201 && r.code != 200 {
			t.Fatalf("father: %d %v", r.code, r.body)
		}
	}
	ben := add("Ben", "m", "husband", anna, nil)
	kid1 := add("Kai", "m", "son", anna, nil)
	kid2 := add("Kira", "f", "daughter", anna, nil)
	father(ben, kid1)
	father(ben, kid2)
	rex := add("Rex", "", "pet", anna, map[string]any{"kind": "pet", "species": "Hund"})
	// unrelated family: hidden once the visibility filter is on
	zed := add("Zed", "m", "", "", nil)
	z1 := add("Zoe", "f", "daughter", zed, nil)
	z2 := add("Zack", "m", "son", zed, nil)

	win := func(ids []string, round int) {
		t.Helper()
		r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": ids}, ca)
		if r.code != 200 || r.body["points"] != float64(50*len(ids)) || r.body["people"] != float64(len(ids)) || r.body["round"] != float64(round) || r.body["capped"] != false {
			t.Fatalf("win %v: %d %v", ids, r.code, r.body)
		}
	}
	invalid := func(what string, ids []string) {
		t.Helper()
		if r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": ids}, ca); r.code != 400 || r.body["error"] != "invalid_selection" {
			t.Errorf("%s: %d %v", what, r.code, r.body)
		}
	}
	invalid("one of two kids", []string{anna, ben, kid1})
	invalid("with pet", []string{anna, ben, kid1, kid2, rex})
	invalid("two unrelated families", []string{anna, ben, kid1, kid2, zed, z1, z2})
	invalid("unknown id", []string{anna, ben, kid1, uuid.NewString()})
	win([]string{anna, ben, kid1, kid2}, 1)
	win([]string{zed, z1, z2}, 2) // everyone visible without the filter

	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})
	invalid("hidden family", []string{zed, z1, z2})
	win([]string{kid2, anna, ben, kid1}, 3)
	if r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": []string{anna, ben, kid1, kid2}}, ca); r.code != 200 || r.body["points"] != float64(0) || r.body["capped"] != true || r.body["round"] != float64(4) {
		t.Errorf("capped: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT coalesce(sum(l.points),0) FROM points_ledger l JOIN users u ON u.id=l.user_id WHERE u.tenant_id=$1 AND l.reason='easter_egg'`, tn.ID); n != 200+150+200 {
		t.Errorf("ledger = %d", n)
	}
}

// Board meeting bonus: all top-level people (≥ 2) → 250 once a day, then capped; missing root / single root 400;
// family 403; independent of the team solve counter.
func TestGameEggBoard(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false, "board.test")
	mk := func(name string) uuid.UUID {
		return e.user(tn, name+"."+uuid.NewString()[:6]+"@board.test", store.RolePlayer)
	}
	ceo1, ceo2, r1, r2 := mk("ceo1"), mk("ceo2"), mk("r1"), mk("r2")
	setMgr := func(mgr uuid.UUID, ids ...uuid.UUID) {
		t.Helper()
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE users SET manager_id=$1 WHERE id = ANY($2)`, mgr, ids)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		e.s.Engine.InvalidateDirectory(tn.ID)
	}
	setMgr(ceo1, r1, r2)
	c := e.sessionFor(tn, r1, store.RolePlayer).cookies

	if r := e.do("POST", "/api/game/egg-board", map[string]any{"personIds": []uuid.UUID{ceo1, r1, r2}}, c...); r.code != 400 || r.body["error"] != "invalid_selection" {
		t.Fatalf("missing root: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/game/egg-board", map[string]any{"personIds": []uuid.UUID{ceo1, ceo2, r2}}, c...); r.code != 200 || r.body["points"] != float64(250) || r.body["capped"] != false {
		t.Fatalf("win: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/game/egg-board", map[string]any{"personIds": []uuid.UUID{ceo2, ceo1}}, c...); r.code != 200 || r.body["points"] != float64(0) || r.body["capped"] != true {
		t.Fatalf("second: %d %v", r.code, r.body)
	}
	// team solves keep their own counter: the first is still round 1 and rewarded
	if r := e.do("POST", "/api/game/egg-win", map[string]any{"personIds": []uuid.UUID{ceo1, r1, r2}}, c...); r.code != 200 || r.body["round"] != float64(1) || r.body["points"] != float64(150) {
		t.Fatalf("egg-win after board: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, r1); n != 400 {
		t.Errorf("player_stats.points = %d", n)
	}
	if n := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1 AND reason='easter_egg_board'`, r1); n != 250 {
		t.Errorf("board ledger = %d", n)
	}
	if n := e.count(`SELECT wins*10000 + board_wins*1000 + board_points FROM easter_egg_wins WHERE user_id=$1`, r1); n != 12250 {
		t.Errorf("daily row = %d", n)
	}

	// single root → invalid
	setMgr(ceo1, ceo2)
	if r := e.do("POST", "/api/game/egg-board", map[string]any{"personIds": []uuid.UUID{ceo1, ceo2}}, c...); r.code != 400 || r.body["error"] != "invalid_selection" {
		t.Errorf("single root: %d %v", r.code, r.body)
	}

	fam := e.familyTenant("free", false)
	_, fc := e.famPlayer(fam, "board."+uuid.NewString()[:6]+"@fam.test")
	if r := e.do("POST", "/api/game/egg-board", map[string]any{"personIds": []uuid.UUID{ceo1, ceo2}}, fc); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("family: %d %v", r.code, r.body)
	}
}
