package api

import (
	"context"
	"sort"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyPersonSees: "Wen meiner Kontakte sieht diese Person?" – Pia (viewer) and her daughter Bea (player,
// same radius 5, max 7) see different parts of an ancestor chain; Bea sees a friend of her son that Pia can't reach.
func TestFamilyPersonSees(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-sees@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, cp := e.famPlayer(tn, "pia-sees@fam.test")
	_, cb := e.famPlayer(tn, "bea-sees@fam.test")
	pia := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Pia", "surname": "Kette", "gender": "f"}, cp), "person")
	bea := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bea", "surname": "Kette", "gender": "f"}, cb), "person")
	add := func(given, kind, other string) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Kette", "gender": "f"}
		if kind != "" {
			body["relation"] = map[string]any{"kind": kind, "otherId": other}
		}
		return famID(t, e.do("POST", "/api/admin/family/persons", body, cadm), "person")
	}
	if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "daughter", "personId": bea, "otherId": pia}, cadm); r.code != 201 {
		t.Fatalf("relation: %d %v", r.code, r.body)
	}
	g := map[int]string{}
	prev := pia
	for i := 1; i <= 8; i++ { // Pia's mother, grandmother … (kinship steps 1..8 from Pia, 2..9 from Bea)
		prev = add("G"+string(rune('0'+i)), "mother", prev)
		g[i] = prev
	}
	kid := add("Kid", "daughter", bea)
	friend := add("Freundin", "", "")
	if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "friend", "personId": friend, "otherId": kid}, cadm); r.code != 201 {
		t.Fatalf("friend: %d %v", r.code, r.body)
	}
	stranger := add("Fremd", "", "")

	path := func(id string) string { return "/api/family/persons/" + id + "/sees" }
	if r := e.do("GET", path(bea), nil, cp); r.code != 409 || r.body["error"] != "filter_off" {
		t.Fatalf("filter off: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":7}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)

	ids := func(v any) []string {
		out := []string{}
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		sort.Strings(out)
		return out
	}
	set := func(l ...string) []string { sort.Strings(l); return l }
	eq := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	r := e.do("GET", path(bea), nil, cp)
	if r.code != 200 {
		t.Fatalf("sees: %d %v", r.code, r.body)
	}
	if r.body["radius"] != float64(5) || r.body["max"] != float64(7) || r.body["atMax"] != false {
		t.Errorf("radius/max: %v", r.body)
	}
	// Bea at 5: Pia, G1..G4, Kid (+ Freundin, outside Pia's reach); at 7 also G5, G6; Pia at 7 reaches G1..G7 + Kid
	if got, want := ids(r.body["seen"]), set(pia, g[1], g[2], g[3], g[4], kid); !eq(got, want) {
		t.Errorf("seen %v, want %v", got, want)
	}
	if got, want := ids(r.body["hidden"]), set(g[5], g[6]); !eq(got, want) {
		t.Errorf("hidden %v, want %v", got, want)
	}
	if r.body["extra"] != float64(1) {
		t.Errorf("extra %v, want 1 (the friend)", r.body["extra"])
	}
	for _, x := range append(ids(r.body["seen"]), ids(r.body["hidden"])...) {
		if x == friend || x == stranger || x == g[8] {
			t.Errorf("id outside the viewer's max view leaked: %s", x)
		}
	}

	// the tree at the viewer's maximum (temporary, ?radius=) shows G6, G7, the saved range (5) hides them
	if tr := e.do("GET", "/api/family/tree?radius=7", nil, cp); tr.code != 200 || !treeHas(tr.body, g[7]) || treeHas(tr.body, g[8]) {
		t.Errorf("tree at max: %d has G7=%v G8=%v", tr.code, treeHas(tr.body, g[7]), treeHas(tr.body, g[8]))
	}
	if tr := e.do("GET", "/api/family/tree", nil, cp); tr.code != 200 || treeHas(tr.body, g[6]) {
		t.Errorf("tree at own range shows G6")
	}

	// Bea at the maximum: nothing hidden any more
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "familyRadius": 7}, cb); r.code != 200 {
		t.Fatalf("settings: %d %v", r.code, r.body)
	}
	r = e.do("GET", path(bea), nil, cp)
	if r.code != 200 || r.body["atMax"] != true || r.body["radius"] != float64(7) || len(ids(r.body["hidden"])) != 0 {
		t.Errorf("at max: %d %v", r.code, r.body)
	}
	if got, want := ids(r.body["seen"]), set(pia, g[1], g[2], g[3], g[4], g[5], g[6], kid); !eq(got, want) {
		t.Errorf("seen at max %v, want %v", got, want)
	}

	// errors: no login, invisible, unknown
	if r := e.do("GET", path(g[1]), nil, cp); r.code != 409 || r.body["error"] != "no_login" {
		t.Errorf("no login: %d %v", r.code, r.body)
	}
	if r := e.do("GET", path(stranger), nil, cp); r.code != 404 {
		t.Errorf("invisible: %d %v", r.code, r.body)
	}
	if r := e.do("GET", path("00000000-0000-0000-0000-000000000001"), nil, cp); r.code != 404 {
		t.Errorf("unknown: %d %v", r.code, r.body)
	}
}

func treeHas(body map[string]any, id string) bool {
	nodes, _ := body["nodes"].([]any)
	for _, n := range nodes {
		if m, ok := n.(map[string]any); ok && m["id"] == id {
			return true
		}
	}
	return false
}
