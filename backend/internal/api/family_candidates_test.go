package api

import (
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// GET /api/family/relation-candidates: the person picker's filter uses the same rules as POST /relations
// (persons born after the child, a second mother, descendants, … are blocked; missing dates never block).
func TestFamilyRelationCandidatesAPI(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "S", "gender": "f", "birthDate": "1990-05-12"}, c)
	anna := famID(t, r, "person")
	add := func(given, gender, birth, kind, other string) string {
		body := map[string]any{"givenName": given, "surname": "S", "gender": gender, "relation": map[string]any{"kind": kind, "otherId": other}}
		if birth != "" {
			body["birthDate"] = birth
		}
		r := e.do("POST", "/api/family/persons", body, c)
		if r.code != 201 {
			t.Fatalf("%s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	daughter := add("Dora", "f", "2015-01-01", "daughter", anna) // born after Anna → can't be Anna's mother
	aunt := add("Tina", "f", "", "friend", anna)                 // no dates → allowed as mother
	young := add("Yvonne", "f", "1979-06-01", "friend", anna)    // only 11 years older → soft block (under 10: hard)
	man := add("Max", "m", "1960-01-01", "friend", anna)         // male → can't be "mother"

	blocked := func(q string) map[string]map[string]any {
		r := e.do("GET", "/api/family/relation-candidates?"+q, nil, c)
		if r.code != 200 {
			t.Fatalf("%s: %d %v", q, r.code, r.body)
		}
		out := map[string]map[string]any{}
		for _, x := range r.body["blocked"].([]any) {
			m := x.(map[string]any)
			out[m["id"].(string)] = m
		}
		return out
	}
	b := blocked("kind=mother&of=" + anna)
	if b[daughter] == nil || b[daughter]["code"] != "cycle" || b[daughter]["soft"] != false {
		t.Errorf("daughter: %v", b[daughter])
	}
	if b[young] == nil || b[young]["code"] != "implausible_age" || b[young]["soft"] != true {
		t.Errorf("young: %v", b[young])
	}
	if b[man] == nil || b[man]["code"] != "gender_mismatch" {
		t.Errorf("man: %v", b[man])
	}
	if b[aunt] != nil || b[anna] != nil {
		t.Errorf("aunt/self must not be listed: %v", b)
	}
	// the server rejects the same cases
	for _, x := range []struct{ p, code string }{{daughter, "cycle"}, {young, "implausible_age"}, {man, "gender_mismatch"}} {
		if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": x.p, "otherId": anna}, c); r.code != 409 || r.body["error"] != x.code {
			t.Errorf("post %s: %d %v", x.code, r.code, r.body)
		}
	}
	// "Trotzdem speichern": a player may force plausibility rules, never hard ones
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": daughter, "otherId": anna, "force": true}, c); r.code != 409 || r.body["error"] != "cycle" {
		t.Errorf("forced cycle: %d %v", r.code, r.body)
	}
	// Tina becomes the mother → every other woman is now blocked with mother_exists, Tina with relation_exists
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": aunt, "otherId": anna}, c); r.code != 201 {
		t.Fatalf("tina mother: %d %v", r.code, r.body)
	}
	b = blocked("kind=mother&of=" + anna)
	if b[young]["code"] != "mother_exists" && b[young]["code"] != "implausible_age" { // soft rules: either one
		t.Errorf("young after mother: %v", b[young])
	}
	if b[aunt]["code"] != "relation_exists" {
		t.Errorf("aunt after mother: %v", b[aunt])
	}
	// subject=new (AddPersonDialog): "<new person> is the mother of …" → Anna already has a mother
	b = blocked("kind=mother&subject=new")
	if b[anna] == nil || b[anna]["code"] != "mother_exists" {
		t.Errorf("new mother of anna: %v", b[anna])
	}
	if b[man] != nil {
		t.Errorf("new mother of max must be allowed: %v", b[man])
	}
	// partner: Anna's daughter can't be her partner (close kin)
	b = blocked("kind=partner&of=" + anna)
	if b[daughter] == nil || b[daughter]["code"] != "close_kin" {
		t.Errorf("partner daughter: %v", b[daughter])
	}
	if r := e.do("GET", "/api/family/relation-candidates?kind=nope&of="+anna, nil, c); r.code != 400 {
		t.Errorf("bad kind: %d", r.code)
	} // two mothers: allowed for everyone with "Trotzdem speichern" (force)
	other := add("Olga", "f", "1950-01-01", "friend", anna)
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": other, "otherId": anna}, c); r.code != 409 || r.body["error"] != "mother_exists" {
		t.Errorf("second mother without force: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": other, "otherId": anna, "force": true}, c); r.code != 200 && r.code != 201 {
		t.Errorf("second mother with force: %d %v", r.code, r.body)
	}
}
