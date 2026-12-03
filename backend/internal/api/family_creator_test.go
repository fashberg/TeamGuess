package api

import (
	"context"
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// TestFamilyTreeCreatorFlag: the person of a tenant admin carries "creator" (easter egg banner), others don't.
func TestFamilyTreeCreatorFlag(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	uid, cp := e.famPlayer(tn, "ada-creator@fam.test")
	ada := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Ada", "surname": "Flag", "gender": "f"}, cp), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Mia", "surname": "Flag", "gender": "f",
		"relation": map[string]any{"kind": "mother", "otherId": ada}}, cp), "person")
	flags := func() map[string]any {
		t.Helper()
		r := e.do("GET", "/api/family/tree", nil, cp)
		out := map[string]any{}
		for _, x := range r.body["nodes"].([]any) {
			n := x.(map[string]any)
			out[n["id"].(string)] = n["creator"]
		}
		return out
	}
	// no admin or moderator person: exactly one person carries the flag as a fallback (stable per viewer)
	f0 := flags()
	n := 0
	for _, v := range f0 {
		if v == true {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("fallback: exactly one creator expected: %v", f0)
	}
	if f1 := flags(); f1[ada] != f0[ada] || f1[mom] != f0[mom] {
		t.Errorf("fallback not stable: %v vs %v", f0, f1)
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET role='tenant_admin' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if f := flags(); f[ada] != true || f[mom] != nil {
		t.Errorf("admin's person flagged, mother not: %v", f)
	}
}
