package api

import (
	"context"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyTreeHiddenByRadius: the tree reports the hidden persons for every radius the player may choose; a chain
// of relatives disappears step by step, a stranger without any connection stays hidden even at the maximum.
func TestFamilyTreeHiddenByRadius(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-radius@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, cp := e.famPlayer(tn, "pia-radius@fam.test")
	pia := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Pia", "surname": "Kette", "gender": "f"}, cp), "person")
	add := func(given, kind, other string) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Kette", "gender": "f"}
		if kind != "" {
			body["relation"] = map[string]any{"kind": kind, "otherId": other}
		}
		return famID(t, e.do("POST", "/api/admin/family/persons", body, cadm), "person")
	}
	// an ancestor chain: mother, grandmother … 8 generations up (kinship steps 1..8)
	prev := pia
	for _, n := range []string{"G1", "G2", "G3", "G4", "G5", "G6", "G7", "G8"} {
		prev = add(n, "mother", prev)
	}
	add("Fremd", "", "") // no relation at all
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":7}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	r := e.do("GET", "/api/family/tree", nil, cp)
	hr, _ := r.body["hiddenByRadius"].(map[string]any)
	if r.code != 200 || len(hr) != 3 {
		t.Fatalf("hiddenByRadius: %d %v", r.code, r.body["hiddenByRadius"])
	}
	// radius 5: G6, G7, G8 + stranger; 6: G7, G8 + stranger; 7: G8 + stranger
	for k, want := range map[string]float64{"5": 4, "6": 3, "7": 2} {
		if hr[k] != want {
			t.Errorf("radius %s: %v, want %v (%v)", k, hr[k], want, hr)
		}
	}
	if r.body["hiddenCount"] != hr["5"] {
		t.Errorf("hiddenCount %v != hiddenByRadius[5] %v", r.body["hiddenCount"], hr["5"])
	}
}
