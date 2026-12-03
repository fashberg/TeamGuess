package api

import (
	"context"
	"testing"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestGameFamilyVisibility: with the family visibility filter on, a player whose person has no visible relatives
// gets 409 family_view_too_small from /api/game/next, the leaderboard only lists visible players (ranks among them)
// and the question of the day is marked personal.
func TestGameFamilyVisibility(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":5},"dailyQuestionLimit":0}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	// a family of six the player is not related to (one of them plays too)
	others := []string{"Olga", "Otto", "Oskar", "Olivia", "Ole", "Oda"}
	otherUser, _ := e.famPlayer(tn, "otto@fam.test")
	for _, n := range others {
		p := store.FamilyPerson{GivenName: n, Surname: "Ostermann", Gender: family.GenderNeutral}
		if n == "Otto" {
			p.UserID = &otherUser
		}
		e.famInsert(tn, p)
	}
	me, player := e.famPlayer(tn, "lonely@fam.test")
	e.famInsert(tn, store.FamilyPerson{GivenName: "Lone", Surname: "Lindqvist", UserID: &me})
	for _, u := range []string{me.String(), otherUser.String()} {
		if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO points_ledger (tenant_id, user_id, points, reason) VALUES ($1,$2,100,'answer')`, tn.ID, u); err != nil {
			t.Fatal(err)
		}
	}

	if r := e.do("GET", "/api/game/next", nil, player); r.code != 409 || r.body["error"] != "family_view_too_small" {
		t.Fatalf("next: %d %v", r.code, r.body)
	}
	r := e.do("GET", "/api/leaderboard?period=week", nil, player)
	rows, _ := r.body["rows"].([]any)
	if r.code != 200 || len(rows) != 1 || rows[0].(map[string]any)["userId"] != me.String() || rows[0].(map[string]any)["rank"].(float64) != 1 {
		t.Fatalf("leaderboard: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/game/qotd", nil, player); r.code != 200 || r.body["personal"] != true {
		t.Fatalf("qotd: %d %v", r.code, r.body)
	}
}
