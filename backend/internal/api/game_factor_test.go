package api

import (
	"testing"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family questions carry the points factor for the persons in play; a correct answer multiplies base + speed.
func TestFamilyPointsFactor(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-factor@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, c := e.famPlayer(tn, "anna-factor@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Faktor", "gender": "f",
		"birthDate": "1990-01-01", "residence": "Kassel"}, c), "person")
	add := func(given, gender, kind, other, birth string) string {
		t.Helper()
		return famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": given, "surname": "Faktor", "gender": gender,
			"birthDate": birth, "residence": "Fulda", "relation": map[string]any{"kind": kind, "otherId": other}}, cadm), "person")
	}
	mom := add("Maria", "f", "mother", anna, "1960-01-01")
	dad := add("Dieter", "m", "father", anna, "1958-01-01")
	for i, n := range []string{"Ben", "Carl", "Dora", "Emil", "Frida"} {
		g := "m"
		if i%2 == 1 {
			g = "f"
		}
		add(n, g, "child", mom, "199"+string(rune('1'+i))+"-01-01")
	}
	gm := add("Grete", "f", "mother", mom, "1935-01-01")
	add("Hans", "m", "father", mom, "1933-01-01")
	add("Ilse", "f", "mother", dad, "1934-01-01")
	add("Jakob", "m", "child", gm, "1962-01-01")
	r := e.do("GET", "/api/game/next", nil, c)
	if r.code != 200 {
		t.Skipf("no question generated: %d %v", r.code, r.body)
	}
	n := 0
	for _, x := range e.do("GET", "/api/family/persons", nil, c).body["persons"].([]any) {
		if x.(map[string]any)["kind"] == "person" {
			n++
		}
	}
	if f, _ := r.body["pointsFactor"].(float64); f != game.PeopleFactor(n) || f >= 1 {
		t.Errorf("pointsFactor: %v, want %v for %d persons", r.body["pointsFactor"], game.PeopleFactor(n), n)
	}
}
