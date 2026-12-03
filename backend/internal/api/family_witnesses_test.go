package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Wedding witnesses: PUT /relations/{id} "witnesses" (limits, invalid persons, spouses, pets, unmarried), person page
// relation JSON, tree socialEdges (witness + godparent), visibility filter (no leak, invisible witnesses kept).
func TestFamilyWeddingWitnesses(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, ca := e.famPlayer(tn, "anna-witness@fam.test")
	adminID := e.user(tn, "admin-witness@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Arndt", "gender": "f",
		"birthDate": "1980-01-01"}, ca), "person")
	add := func(given, kind, other string, extra map[string]any) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Arndt"}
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
	ben := add("Ben", "husband", anna, map[string]any{"gender": "m"})
	w := []string{add("Wanda", "sister", anna, map[string]any{"gender": "f"}), add("Willi", "brother", anna, map[string]any{"gender": "m"}),
		add("Wiebke", "sister", ben, nil), add("Walter", "brother", ben, nil), add("Wolf", "brother", ben, nil)}
	gina := add("Gina", "godmother", anna, map[string]any{"gender": "f"})
	rex := add("Rex", "pet", anna, map[string]any{"kind": "pet", "species": "Hund"})
	zed := add("Zedekiah", "", "", nil) // unconnected: hidden once the visibility filter is on
	if gina == "" || rex == "" {
		t.Fatal("ids")
	}
	var marriage, sibling string
	for _, x := range e.do("GET", "/api/family/persons/"+anna, nil, ca).body["relations"].([]any) {
		m := x.(map[string]any)
		if m["kind"] == "partner" {
			marriage = m["id"].(string)
		}
		if m["kind"] == "sibling" && sibling == "" {
			sibling = m["id"].(string)
		}
	}
	if marriage == "" || sibling == "" {
		t.Fatal("relations missing")
	}
	put := func(id string, ids []string, c *http.Cookie) mtResp {
		t.Helper()
		return e.do("PUT", "/api/family/relations/"+id, map[string]any{"witnesses": ids}, c)
	}
	for _, x := range []struct {
		rel  string
		ids  []string
		code string
	}{
		{marriage, w, "too_many_witnesses"},
		{marriage, []string{w[0], ben}, "invalid_witness"},
		{marriage, []string{anna}, "invalid_witness"},
		{marriage, []string{rex}, "invalid_witness"},
		{marriage, []string{"00000000-0000-0000-0000-000000000001"}, "invalid_witness"},
		{sibling, []string{w[2]}, "not_married"},
	} {
		if r := put(x.rel, x.ids, ca); r.code != 400 || r.body["error"] != x.code {
			t.Errorf("%v: %d %v", x.ids, r.code, r.body)
		}
	}
	r := put(marriage, []string{w[0], w[1], w[0]}, ca)
	if r.code != 200 {
		t.Fatalf("put: %d %v", r.code, r.body)
	}
	if ws := r.body["relation"].(map[string]any)["witnesses"].([]any); len(ws) != 2 || ws[0].(map[string]any)["name"] == "" {
		t.Errorf("witnesses: %v", ws)
	}
	// replacing: Willi out, Wiebke in; the admin adds Zedekiah
	if r := put(marriage, []string{w[0], w[2]}, ca); r.code != 200 {
		t.Fatalf("replace: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/family/relations/"+marriage, map[string]any{"witnesses": []string{w[0], w[2], zed}}, cadm); r.code != 200 {
		t.Fatalf("admin put: %d %v", r.code, r.body)
	}
	// tree: witness edges to both spouses + the godparent edge
	r = e.do("GET", "/api/family/tree", nil, ca)
	count := map[string]int{}
	for _, x := range r.body["socialEdges"].([]any) {
		m := x.(map[string]any)
		count[m["kind"].(string)]++
		if m["kind"] == "godparent" && (m["a"] != gina || m["b"] != anna) {
			t.Errorf("godparent edge: %v", m)
		}
		if m["kind"] == "witness" && m["b"] != anna && m["b"] != ben {
			t.Errorf("witness edge: %v", m)
		}
	}
	if count["witness"] != 6 || count["godparent"] != 1 {
		t.Errorf("socialEdges: %v", count)
	}

	// visibility filter on: Zedekiah is hidden from Anna – not leaked, not removed by her replace
	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})
	leaks := func(what string, body any) {
		t.Helper()
		b, _ := json.Marshal(body)
		if strings.Contains(string(b), zed) || strings.Contains(string(b), "Zedekiah") {
			t.Errorf("%s leaks the hidden witness: %s", what, b)
		}
	}
	r = e.do("GET", "/api/family/persons/"+anna, nil, ca)
	leaks("person page", r.body)
	leaks("tree", e.do("GET", "/api/family/tree", nil, ca).body)
	if r := put(marriage, []string{w[0], zed}, ca); r.code != 400 || r.body["error"] != "invalid_witness" {
		t.Errorf("hidden witness: %d %v", r.code, r.body)
	}
	// Zedekiah counts toward the limit: 3 visible + 1 hidden = 4 ok, 4 visible + 1 hidden = too many
	if r := put(marriage, []string{w[0], w[1], w[3], w[4]}, ca); r.code != 400 || r.body["error"] != "too_many_witnesses" {
		t.Errorf("limit with hidden: %d %v", r.code, r.body)
	}
	r = put(marriage, []string{w[1], w[3], w[4]}, ca)
	if r.code != 200 {
		t.Fatalf("put filtered: %d %v", r.code, r.body)
	}
	leaks("put response", r.body)
	r = e.do("GET", "/api/admin/family/persons/"+anna, nil, cadm)
	for _, x := range r.body["relations"].([]any) {
		if m := x.(map[string]any); m["id"] == marriage {
			ids := map[string]bool{}
			for _, y := range m["witnesses"].([]any) {
				ids[y.(map[string]any)["id"].(string)] = true
			}
			if len(ids) != 4 || !ids[zed] || !ids[w[1]] || ids[w[0]] {
				t.Errorf("admin view: %v", m["witnesses"])
			}
		}
	}
	// a (soft-)deleted person is no witness any more (hard deletes cascade in the DB)
	if r := e.do("DELETE", "/api/admin/family/persons/"+zed, nil, cadm); r.code != 200 {
		t.Fatalf("delete zed: %d %v", r.code, r.body)
	}
	for _, x := range e.do("GET", "/api/admin/family/persons/"+anna, nil, cadm).body["relations"].([]any) {
		if m := x.(map[string]any); m["id"] == marriage && len(m["witnesses"].([]any)) != 3 {
			t.Errorf("witnesses after delete: %v", m["witnesses"])
		}
	}
	// merge: the duplicate's witness entry moves to the surviving person
	if r := e.do("POST", "/api/admin/family/persons/"+w[4]+"/merge", map[string]any{"into": w[0]}, cadm); r.code != 200 {
		t.Fatalf("merge: %d %v", r.code, r.body)
	}
	for _, x := range e.do("GET", "/api/admin/family/persons/"+anna, nil, cadm).body["relations"].([]any) {
		if m := x.(map[string]any); m["id"] == marriage {
			ids := map[string]bool{}
			for _, y := range m["witnesses"].([]any) {
				ids[y.(map[string]any)["id"].(string)] = true
			}
			if len(ids) != 3 || !ids[w[0]] || ids[w[4]] {
				t.Errorf("witnesses after merge: %v", m["witnesses"])
			}
		}
	}
	// merging a spouse re-creates the marriage: its witnesses are carried over
	ben2 := add("Benjamin", "", "", map[string]any{"gender": "m"})
	if r := e.do("POST", "/api/admin/family/persons/"+ben+"/merge", map[string]any{"into": ben2}, cadm); r.code != 200 {
		t.Fatalf("merge spouse: %d %v", r.code, r.body)
	}
	found := false
	for _, x := range e.do("GET", "/api/admin/family/persons/"+anna, nil, cadm).body["relations"].([]any) {
		if m := x.(map[string]any); m["kind"] == "partner" {
			found = true
			if len(m["witnesses"].([]any)) != 3 {
				t.Errorf("witnesses after spouse merge: %v", m["witnesses"])
			}
		}
	}
	if !found {
		t.Error("marriage lost in merge")
	}
}
