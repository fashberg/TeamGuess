package api

import (
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// Social relations (friend, colleague, neighbor, boss) via the API: new person with a social relation,
// validation, labels, relatives groups, delete (soft) + re-add, tree socialEdges, no kinship and no to-dos.
func TestFamilySocialRelationsAPI(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "holger@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Holger", "surname": "S", "gender": "m", "birthDate": "1987-05-12"}, c)
	holger := famID(t, r, "person")
	// a new person attached only by a social relation ("Lutz is a friend of Holger")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Lutz", "surname": "L", "gender": "m", "birthDate": "1985-03-03",
		"relation": map[string]any{"kind": "friend", "otherId": holger}}, c)
	if r.code != 201 || r.body["points"].(float64) != 150 {
		t.Fatalf("lutz: %d %v", r.code, r.body)
	}
	lutz := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Bodo", "surname": "B", "gender": "m", "birthDate": "1950-09-15",
		"relation": map[string]any{"kind": "boss", "otherId": holger}}, c)
	if r.code != 201 {
		t.Fatalf("bodo: %d %v", r.code, r.body)
	}
	bodo := famID(t, r, "person")
	rel := r.body["relation"].(map[string]any)
	if rel["kind"] != "boss" || rel["aId"] != bodo || rel["bId"] != holger {
		t.Fatalf("boss edge: %v", rel)
	}
	// validation: duplicate (both directions), reverse boss, self
	for _, x := range []struct{ kind, p, o, code string }{
		{"friend", holger, lutz, "relation_exists"}, {"friend", lutz, holger, "relation_exists"},
		{"employee", bodo, holger, "cycle"}, {"boss", holger, bodo, "cycle"}, {"neighbor", holger, holger, "invalid_kind"},
	} {
		if r := e.do("POST", "/api/family/relations", map[string]any{"kind": x.kind, "personId": x.p, "otherId": x.o}, c); r.code != 409 || r.body["error"] != x.code {
			t.Errorf("%s %s: %d %v", x.kind, x.code, r.code, r.body)
		}
	}
	// "Lutz works for Bodo" (employee = reverse boss), colleague and neighbour edges
	for _, x := range [][3]string{{"employee", lutz, bodo}, {"colleague", lutz, holger}, {"neighbor", bodo, lutz}} {
		if r := e.do("POST", "/api/family/relations", map[string]any{"kind": x[0], "personId": x[1], "otherId": x[2]}, c); r.code != 201 {
			t.Fatalf("%s: %d %v", x[0], r.code, r.body)
		}
	}
	// person page of Holger: groups and labels, Bodo's kinship from Holger's view
	r = e.do("GET", "/api/family/persons/"+holger+"?lang=de", nil, c)
	groups := r.body["relatives"].(map[string]any)
	first := func(g string) map[string]any {
		l, _ := groups[g].([]any)
		if len(l) == 0 {
			t.Fatalf("group %s empty: %v", g, groups)
		}
		return l[0].(map[string]any)
	}
	if b := first("bosses"); b["id"] != bodo || b["label"] != "Chef" {
		t.Errorf("bosses: %v", b)
	}
	if f := first("friends"); f["id"] != lutz || f["label"] != "Freund" {
		t.Errorf("friends: %v", f)
	}
	if f := first("colleagues"); f["id"] != lutz || f["label"] != "Kollege" {
		t.Errorf("colleagues: %v", f)
	}
	r = e.do("GET", "/api/family/persons/"+bodo, nil, c)
	if k, _ := r.body["person"].(map[string]any)["kinship"].(map[string]any); k == nil || k["label"] != "dein Chef" || k["class"] != "boss" {
		t.Errorf("bodo kinship: %v", r.body["person"])
	}
	if l := r.body["relatives"].(map[string]any)["employees"].([]any); len(l) != 2 {
		t.Errorf("bodo employees: %v", l)
	}
	// the kinship endpoint stays family-only
	if r := e.do("GET", "/api/family/persons/"+holger+"/kinship/"+bodo, nil, c); r.body["related"] != false {
		t.Errorf("kinship: %v", r.body)
	}
	// tree: social edges separately, family edges untouched
	r = e.do("GET", "/api/family/tree", nil, c)
	if se := r.body["socialEdges"].([]any); len(se) != 5 {
		t.Errorf("socialEdges: %v", se)
	}
	if ed := r.body["edges"].([]any); len(ed) != 0 {
		t.Errorf("edges: %v", ed)
	}
	// to-dos: nobody is isolated, nothing asks for the social persons' parents
	r = e.do("GET", "/api/family/todos", nil, c)
	for _, it := range r.body["items"].([]any) {
		td := it.(map[string]any)
		if td["kind"] == "isolated_person" || td["kind"] == "missing_parents" {
			t.Errorf("todo: %v", td)
		}
	}
	// delete (soft) and re-add: no points again
	var friendID string
	r = e.do("GET", "/api/family/persons/"+holger, nil, c)
	for _, x := range r.body["relations"].([]any) {
		if m := x.(map[string]any); m["kind"] == "friend" {
			friendID = m["id"].(string)
		}
	}
	if r := e.do("DELETE", "/api/family/relations/"+friendID, nil, c); r.code != 200 {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "friend", "personId": holger, "otherId": lutz}, c)
	if r.code != 201 || r.body["points"].(float64) != 0 {
		t.Errorf("re-add: %d %v", r.code, r.body)
	}
}
