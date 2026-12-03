package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

func TestFamilyVisibilityAnchors(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, c := e.famPlayer(tn, "anna-vis@fam.test")
	bob, cb := e.famPlayer(tn, "bob-vis@fam.test")
	adminID := e.user(tn, "admin-vis@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	// Bob signed up via Anna's invite link
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,0)`,
		tn.ID, anna, bob); err != nil {
		t.Fatal(err)
	}
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Vis", "gender": "f"}, c)
	annaID := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Monika", "surname": "Vis",
		"relation": map[string]any{"kind": "mother", "otherId": annaID}}, c)
	monika := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Fremd", "gender": "m"}, cb)
	bobID := famID(t, r, "person")
	if n := e.count(`SELECT count(*) FROM family_anchors WHERE tenant_id=$1`, tn.ID); n != 2 {
		t.Fatalf("anchors (created Monika + invited Bob): %d", n)
	}

	if r := e.do("GET", "/api/admin/family/visibility/"+annaID+"?radius=1", nil, c); r.code != 403 {
		t.Errorf("player must not use the visibility test: %d", r.code)
	}
	r = e.do("GET", "/api/admin/family/visibility/"+annaID+"?radius=1", nil, cadm)
	if r.code != 200 {
		t.Fatalf("visibility: %d %v", r.code, r.body)
	}
	got := map[string]map[string]any{}
	for _, p := range r.body["persons"].([]any) {
		got[p.(map[string]any)["id"].(string)] = p.(map[string]any)
	}
	if m := got[monika]; m == nil || m["dist"] != float64(1) || m["anchored"] != true {
		t.Errorf("Monika: %v", m)
	}
	if b := got[bobID]; b == nil || b["dist"] != nil || b["anchored"] != true {
		t.Errorf("Bob (anchored, no path): %v", b)
	}
	var invited string
	for _, a := range r.body["anchors"].([]any) {
		a := a.(map[string]any)
		if a["kind"] == "invited" && a["direction"] == "of" && a["personId"] == bobID {
			invited = a["id"].(string)
		}
	}
	if invited == "" {
		t.Fatalf("invited anchor missing: %v", r.body["anchors"])
	}
	// Bob's view: anchored to Anna (invited by), not to Monika
	r = e.do("GET", "/api/admin/family/visibility/"+bobID+"?radius=10", nil, cadm)
	if ps := r.body["persons"].([]any); len(ps) != 1 || ps[0].(map[string]any)["id"] != annaID {
		t.Errorf("Bob sees only Anna: %v", ps)
	}

	if r := e.do("DELETE", "/api/admin/family/anchors/"+invited, nil, c); r.code != 403 {
		t.Errorf("player must not remove anchors: %d", r.code)
	}
	if r := e.do("DELETE", "/api/admin/family/anchors/"+invited, nil, cadm); r.code != 200 || r.body["removed"] != true {
		t.Fatalf("remove: %d %v", r.code, r.body)
	}
	r = e.do("GET", "/api/admin/family/visibility/"+bobID+"?radius=10", nil, cadm)
	if ps := r.body["persons"].([]any); len(ps) != 0 || r.body["hidden"] != float64(2) {
		t.Errorf("removed anchor: Bob sees nobody: %v hidden %v", ps, r.body["hidden"])
	}
	// re-linking does not revive a removed anchor
	if n := e.count(`SELECT count(*) FROM family_anchors WHERE removed_at IS NOT NULL AND tenant_id=$1`, tn.ID); n != 1 {
		t.Errorf("removed anchors: %d", n)
	}
	if r := e.do("POST", "/api/admin/family/anchors/"+invited+"/restore", nil, cadm); r.code != 200 || r.body["removed"] != false {
		t.Errorf("restore: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/family/visibility/"+annaID+"?radius=11", nil, cadm); r.code != 400 {
		t.Errorf("radius > 10: %d", r.code)
	}
}

// TestFamilyVisibilityFilter: two families linked by one marriage (Andreas Arndt ∞ Bea Zander), filter on with
// radius 5 (the minimum) – Anna (family A) sees her side incl. Bea, the wife of her uncle Andreas, but none of Bea's
// family (in-laws of in-laws; Andreas is too far for the close in-law rule).
func TestFamilyVisibilityFilter(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, ca := e.famPlayer(tn, "anna-filter@fam.test")
	modID := e.user(tn, "bruno-filter@fam.test", store.RoleModerator)
	cm := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	adminID := e.user(tn, "admin-filter@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Arndt", "gender": "f"}, ca), "person")
	bruno := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bruno", "surname": "Zander", "gender": "m",
		"residence": "Zwickau"}, cm), "person")
	add := func(given, surname, kind, other string, extra map[string]any) string {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": surname, "relation": map[string]any{"kind": kind, "otherId": other}}
		for k, v := range extra {
			body[k] = v
		}
		r := e.do("POST", "/api/admin/family/persons", body, cadm)
		if r.code != 201 {
			t.Fatalf("add %s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	rel := func(kind, a, b string) string {
		t.Helper()
		r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": kind, "personId": a, "otherId": b}, cadm)
		if r.code != 201 {
			t.Fatalf("relation %s: %d %v", kind, r.code, r.body)
		}
		return famID(t, r, "relation")
	}
	martha := add("Martha", "Arndt", "mother", anna, nil)
	andreas := add("Andreas", "Arndt", "brother", martha, nil)
	bea := add("Bea", "Arndt", "daughter", bruno, nil)
	berta := add("Berta", "Zander", "wife", bruno, map[string]any{"profession": "Zahnärztin"})
	rel("mother", berta, bea)
	rel("wife", bea, andreas)
	bernd := add("Bernd", "Zander", "son", bruno, nil)
	rex := add("Rex", "", "pet", bernd, map[string]any{"kind": "pet", "species": "Hund"})
	brunoBerta := ""
	for _, x := range e.do("GET", "/api/admin/family/persons/"+bruno, nil, cadm).body["relations"].([]any) {
		if x := x.(map[string]any); x["kind"] == "partner" {
			brunoBerta = x["id"].(string)
		}
	}
	hidden := []string{bruno, berta, bernd, rex}
	leaks := func(what string, body any) {
		t.Helper()
		b, _ := json.Marshal(body)
		for _, id := range append(hidden, "Zwickau", "Zahnärztin", "Zander") {
			if strings.Contains(string(b), id) {
				t.Errorf("%s leaks %s: %s", what, id, b)
			}
		}
	}

	// tenant settings: validation, then on (radius 3)
	tset := func(fv map[string]any, c *http.Cookie, tid uuid.UUID) mtResp {
		return e.do("PUT", "/api/admin/tenants/"+tid.String(), map[string]any{"name": tn.Name, "settings": map[string]any{"familyVisibility": fv}}, c)
	}
	for _, fv := range []map[string]any{{"enabled": true, "default": 5, "max": 11}, {"enabled": true, "default": 6, "max": 5}, {"enabled": true, "default": 4, "max": 5}} {
		if r := tset(fv, cadm, tn.ID); r.code != 400 || r.body["error"] != "invalid_family_visibility" {
			t.Errorf("invalid %v: %d %v", fv, r.code, r.body)
		}
	}
	company := e.tenant(store.TenantActive, false)
	compAdmin := e.user(company, "admin-filter@company.test", store.RoleTenantAdmin)
	if r := tset(map[string]any{"enabled": true}, e.sessionFor(company, compAdmin, store.RoleTenantAdmin).cookies[0], company.ID); r.code != 400 ||
		r.body["error"] != "family_visibility_family_only" {
		t.Errorf("company tenant: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/settings", nil, ca); r.code != 200 || r.body["familyVisibility"] != nil {
		t.Errorf("settings without filter: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/tree", nil, ca); r.body["hiddenCount"] != float64(0) || len(r.body["nodes"].([]any)) != 8 {
		t.Errorf("unfiltered tree: %v", r.body)
	}
	if r := tset(map[string]any{"enabled": true, "default": 5, "max": 5}, cadm, tn.ID); r.code != 200 {
		t.Fatalf("enable: %d %v", r.code, r.body)
	}
	r := e.do("GET", "/api/settings", nil, ca)
	if fv, _ := r.body["familyVisibility"].(map[string]any); fv == nil || fv["enabled"] != true || fv["default"] != float64(5) ||
		fv["max"] != float64(5) || fv["radius"] != float64(5) {
		t.Errorf("settings: %v", r.body)
	}
	if fv, _ := e.do("GET", "/api/me", nil, ca).body["tenant"].(map[string]any)["familyVisibility"].(map[string]any); fv == nil ||
		fv["max"] != float64(5) || fv["radius"] != nil {
		t.Errorf("me tenant familyVisibility: %v", fv)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "familyRadius": 11}, ca); r.code != 400 {
		t.Errorf("radius 11: %d", r.code)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "familyRadius": 9}, ca); r.code != 200 ||
		r.body["familyVisibility"].(map[string]any)["radius"] != float64(5) {
		t.Errorf("radius 9 → clamped to max: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "familyRadius": 0}, ca); r.code != 200 ||
		r.body["familyVisibility"].(map[string]any)["radius"] != float64(5) {
		t.Errorf("radius 0 → default: %d %v", r.code, r.body)
	}

	// reads
	r = e.do("GET", "/api/family/persons", nil, ca)
	leaks("persons", r.body)
	if n := len(r.body["persons"].([]any)); n != 4 { // Anna, Martha, Andreas, Bea
		t.Errorf("persons: %d %v", n, r.body)
	}
	r = e.do("GET", "/api/family/tree", nil, ca)
	leaks("tree", r.body)
	if r.body["hiddenCount"] != float64(3) || len(r.body["nodes"].([]any)) != 4 {
		t.Errorf("tree: hidden %v nodes %d", r.body["hiddenCount"], len(r.body["nodes"].([]any)))
	}
	if r := e.do("GET", "/api/family/tree?root="+bruno+"&ref="+bruno, nil, ca); r.body["root"] != anna || r.body["ref"] != nil {
		t.Errorf("tree root/ref of a hidden person: %v %v", r.body["root"], r.body["ref"])
	}
	if r := e.do("GET", "/api/family/persons/"+bruno, nil, ca); r.code != 404 {
		t.Errorf("hidden detail: %d", r.code)
	}
	for _, id := range []string{bea, andreas, martha} {
		r := e.do("GET", "/api/family/persons/"+id, nil, ca)
		if r.code != 200 {
			t.Errorf("detail %s: %d", id, r.code)
		}
		leaks("detail", r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+anna+"/kinship/"+bruno, nil, ca); r.code != 404 {
		t.Errorf("kinship to a hidden person: %d", r.code)
	}
	leaks("todos", e.do("GET", "/api/family/todos", nil, ca).body)
	leaks("options", e.do("GET", "/api/family/options", nil, ca).body)
	r = e.do("GET", "/api/family/relation-candidates?kind=friend&of="+anna, nil, ca)
	leaks("candidates", r.body)
	if r := e.do("GET", "/api/family/relation-candidates?kind=friend&of="+bruno, nil, ca); r.code != 404 {
		t.Errorf("candidates of a hidden person: %d", r.code)
	}
	if r := e.do("GET", "/api/people/"+modID.String(), nil, ca); r.code != 404 {
		t.Errorf("profile of a hidden player: %d", r.code)
	}

	// writes on hidden persons/relations: 404 like a missing object
	for _, w := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/family/persons/" + bernd, map[string]any{"residence": "Bonn"}},
		{"DELETE", "/api/family/persons/" + bernd, nil},
		{"DELETE", "/api/family/persons/" + bernd + "/photo", nil},
		{"GET", "/api/family/persons/" + bernd + "/photo/original", nil},
		{"POST", "/api/family/persons/" + bernd + "/confirm", nil},
		{"POST", "/api/family/persons/" + bernd + "/not-recorded", map[string]any{"aspect": "birthday"}},
		{"POST", "/api/family/relations", map[string]any{"kind": "friend", "personId": anna, "otherId": bernd}},
		{"POST", "/api/family/persons", map[string]any{"givenName": "Neu", "surname": "Kind", "relation": map[string]any{"kind": "son", "otherId": bernd}}},
		{"PUT", "/api/family/relations/" + brunoBerta, map[string]any{"civilDate": "1980-01-01"}},
		{"DELETE", "/api/family/relations/" + brunoBerta, nil},
		{"POST", "/api/family/relations/" + brunoBerta + "/dispute", nil},
	} {
		if r := e.do(w.method, w.path, w.body, ca); r.code != 404 {
			t.Errorf("%s %s: %d %v", w.method, w.path, r.code, r.body)
		}
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND given_name='Neu'`, tn.ID); n != 0 {
		t.Errorf("person with a hidden relative was stored: %d", n)
	}

	// admins see everything
	if r := e.do("GET", "/api/admin/family/persons", nil, cadm); len(r.body["persons"].([]any)) != 8 {
		t.Errorf("admin persons: %d", len(r.body["persons"].([]any)))
	}
	if r := e.do("GET", "/api/family/tree", nil, cadm); r.body["hiddenCount"] != float64(0) || len(r.body["nodes"].([]any)) != 8 {
		t.Errorf("admin (admin mode) tree: %v", r.body["hiddenCount"])
	}
	// without admin mode the admin plays within the range like everybody (no person here: only own entries)
	if r := e.do("PUT", "/api/me/admin-mode", map[string]any{"on": false}, cadm); r.code != 200 {
		t.Fatalf("admin mode off: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/tree", nil, cadm); r.body["hiddenCount"] == float64(0) {
		t.Errorf("admin without admin mode must be filtered: %v", r.body["hiddenCount"])
	}
	if r := e.do("GET", "/api/admin/family/persons", nil, cadm); r.code != 403 || r.body["error"] != "admin_mode_off" {
		t.Errorf("admin routes without admin mode: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me", nil, cadm); r.body["user"].(map[string]any)["role"] != "player" ||
		r.body["adminMode"].(map[string]any)["available"] != true || r.body["adminMode"].(map[string]any)["on"] != false {
		t.Errorf("me without admin mode: %v %v", r.body["user"], r.body["adminMode"])
	}
	e.do("PUT", "/api/me/admin-mode", map[string]any{"on": true}, cadm)
	// the admin test shows exactly the filter: Anna with radius 5
	r = e.do("GET", "/api/admin/family/visibility/"+anna+"?radius=5", nil, cadm)
	if r.code != 200 || len(r.body["persons"].([]any)) != 3 || r.body["hidden"] != float64(4) {
		t.Errorf("admin visibility test: %d %v", r.code, r.body)
	}

	// moderator Bruno: only entries about his side in the queue; Anna's new grandmother is outside his radius
	ilse := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Ilse", "surname": "Arndt",
		"relation": map[string]any{"kind": "mother", "otherId": martha}}, ca), "person")
	inQueue := func(c *http.Cookie) bool {
		t.Helper()
		r := e.do("GET", "/api/admin/family-moderation", nil, c)
		if r.code != 200 {
			t.Fatalf("queue: %d %v", r.code, r.body)
		}
		b, _ := json.Marshal(r.body)
		return strings.Contains(string(b), ilse)
	}
	if inQueue(cm) {
		t.Error("moderator sees an entry outside his radius")
	}
	if !inQueue(cadm) {
		t.Error("admin misses the entry")
	}
	if r := e.do("POST", "/api/admin/family-moderation/person/"+ilse+"/approve", nil, cm); r.code != 404 {
		t.Errorf("moderator approves a hidden entry: %d %v", r.code, r.body)
	}
}

// enableFamilyVisibility switches the filter on through the tenant settings API (tenant cache invalidated).
func (e *manualEnv) enableFamilyVisibility(tn store.Tenant, admin *http.Cookie, fv map[string]any) {
	e.t.Helper()
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), map[string]any{"name": tn.Name, "settings": map[string]any{"familyVisibility": fv}}, admin); r.code != 200 {
		e.t.Fatalf("enable visibility: %d %v", r.code, r.body)
	}
}

func personIDs(r mtResp) map[string]bool {
	out := map[string]bool{}
	for _, p := range r.body["persons"].([]any) {
		out[p.(map[string]any)["id"].(string)] = true
	}
	return out
}

// TestFamilySelfAttachmentModerated: a stranger (invited by Sister) attaches their own person as Sister's brother
// – the edge is confirmed at once (no other login concerned) but stays mod_pending, so Dad and Aunt stay hidden
// until a moderator/admin approves it.
func TestFamilySelfAttachmentModerated(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	sisterU, cs := e.famPlayer(tn, "sister-att@fam.test")
	strangerU, cx := e.famPlayer(tn, "stranger-att@fam.test")
	adminID := e.user(tn, "admin-att@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,0)`,
		tn.ID, sisterU, strangerU); err != nil {
		t.Fatal(err)
	}
	sister := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Sina", "surname": "Att", "gender": "f"}, cs), "person")
	dad := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Dieter", "surname": "Att",
		"relation": map[string]any{"kind": "father", "otherId": sister}}, cadm), "person")
	aunt := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Tante", "surname": "Att",
		"relation": map[string]any{"kind": "sister", "otherId": dad}}, cadm), "person")
	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5})
	stranger := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Fritz", "surname": "Fremd", "gender": "m"}, cx), "person")
	if ids := personIDs(e.do("GET", "/api/family/persons", nil, cx)); !ids[sister] || ids[dad] {
		t.Fatalf("invited stranger sees the inviter only: %v", ids)
	}
	r := e.do("POST", "/api/family/relations", map[string]any{"kind": "brother", "personId": stranger, "otherId": sister}, cx)
	if r.code != 201 {
		t.Fatalf("attach: %d %v", r.code, r.body)
	}
	var relID string
	for _, x := range r.body["relations"].([]any) {
		if x := x.(map[string]any); x["confirmed"] == true {
			relID = x["id"].(string)
		}
	}
	if relID == "" {
		t.Fatalf("self-attachment should be confirmed at once (nobody else with a login): %v", r.body)
	}
	if ids := personIDs(e.do("GET", "/api/family/persons", nil, cx)); ids[dad] || ids[aunt] || !ids[sister] {
		t.Errorf("before moderation: %v", ids)
	}
	if r := e.do("POST", "/api/admin/family-moderation/relation/"+relID+"/approve", nil, cadm); r.code != 200 {
		t.Fatalf("approve: %d %v", r.code, r.body)
	}
	if ids := personIDs(e.do("GET", "/api/family/persons", nil, cx)); !ids[dad] || !ids[aunt] {
		t.Errorf("after moderation: %v", ids)
	}
}

// TestFamilyClaimConfirmation: with confirmClaims a claimed person waits for confirmation – the claimer sees only
// their own person; the creator confirms via to-do/endpoint, admins/moderators via the queue (reject unlinks).
func TestFamilyClaimConfirmation(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, cc := e.famPlayer(tn, "carla-claim@fam.test")
	_, cm := e.famPlayer(tn, "max-claim@fam.test")
	_, cl := e.famPlayer(tn, "lena-claim@fam.test")
	adminID := e.user(tn, "admin-claim@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	company := e.tenant(store.TenantActive, false)
	compAdmin := e.user(company, "admin-claim@company.test", store.RoleTenantAdmin)
	if r := e.do("PUT", "/api/admin/tenants/"+company.ID.String(), map[string]any{"name": company.Name,
		"settings": map[string]any{"familyVisibility": map[string]any{"confirmClaims": true}}},
		e.sessionFor(company, compAdmin, store.RoleTenantAdmin).cookies[0]); r.code != 400 {
		t.Errorf("confirmClaims on a company tenant: %d %v", r.code, r.body)
	}

	carla := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Carla", "surname": "Claim", "gender": "f"}, cc), "person")
	max := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Max", "surname": "Claim",
		"relation": map[string]any{"kind": "son", "otherId": carla}}, cc), "person")
	opa := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Otto", "surname": "Claim",
		"relation": map[string]any{"kind": "father", "otherId": carla}}, cadm), "person")
	lena := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Lena", "surname": "Claim",
		"relation": map[string]any{"kind": "daughter", "otherId": carla}}, cadm), "person")
	e.enableFamilyVisibility(tn, cadm, map[string]any{"enabled": true, "default": 5, "max": 5, "confirmClaims": true})

	r := e.do("POST", "/api/family/persons/"+max+"/claim", nil, cm)
	if r.code != 200 || r.body["claimPending"] != true {
		t.Fatalf("claim: %d %v", r.code, r.body)
	}
	if fam := e.do("GET", "/api/me", nil, cm).body["family"].(map[string]any); fam["claimPending"] != true || fam["personId"] != max {
		t.Errorf("me: %v", fam)
	}
	if ids := personIDs(e.do("GET", "/api/family/persons", nil, cm)); len(ids) != 1 || !ids[max] {
		t.Errorf("pending claim: only the own person, got %v", ids)
	}
	if r := e.do("GET", "/api/family/persons/"+opa, nil, cm); r.code != 404 {
		t.Errorf("pending claim: grandpa visible: %d", r.code)
	}
	// Carla (creator) gets the to-do; Lena's login is not allowed to confirm
	found := false
	for _, it := range e.do("GET", "/api/family/todos", nil, cc).body["items"].([]any) {
		if it := it.(map[string]any); it["kind"] == "confirm_claim" && it["personId"] == max && it["action"] == "confirm_claim" {
			found = true
		}
	}
	if !found {
		t.Error("creator misses the confirm_claim to-do")
	}
	inQueue := func(id string) map[string]any {
		for _, it := range e.do("GET", "/api/admin/family-moderation", nil, cadm).body["items"].([]any) {
			if it := it.(map[string]any); it["type"] == "claim" && it["id"] == id {
				return it
			}
		}
		return nil
	}
	if it := inQueue(max); it == nil || it["reason"] != "claim" || it["createdBy"] == nil {
		t.Errorf("claim item: %v", it)
	}
	if n := e.count(`SELECT count(*) FROM family_persons fp WHERE tenant_id=$1 AND fp.claim_pending`, tn.ID); n != 1 {
		t.Errorf("claim_pending rows: %d", n)
	}
	if r := e.do("POST", "/api/family/persons/"+max+"/confirm-claim", nil, cc); r.code != 200 {
		t.Fatalf("creator confirms: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+max+"/confirm-claim", nil, cc); r.code != 409 {
		t.Errorf("confirm twice: %d", r.code)
	}
	if ids := personIDs(e.do("GET", "/api/family/persons", nil, cm)); !ids[carla] || !ids[opa] {
		t.Errorf("confirmed claim opens the family: %v", ids)
	}
	if fam := e.do("GET", "/api/me", nil, cm).body["family"].(map[string]any); fam["claimPending"] != false {
		t.Errorf("me after confirmation: %v", fam)
	}
	if inQueue(max) != nil {
		t.Error("confirmed claim still queued")
	}

	// Lena (entered by an admin): only staff can confirm; the admin rejects → unlinked again
	if r := e.do("POST", "/api/family/persons/"+lena+"/claim", nil, cl); r.code != 200 || r.body["claimPending"] != true {
		t.Fatalf("claim lena: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+lena+"/confirm-claim", nil, cm); r.code != 403 {
		t.Errorf("unrelated player confirms: %d %v", r.code, r.body)
	}
	if inQueue(lena) == nil {
		t.Fatal("lena's claim not queued")
	}
	if r := e.do("POST", "/api/admin/family-moderation/claim/"+lena+"/reject", map[string]any{"reason": "nicht sie"}, cadm); r.code != 200 {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if fam := e.do("GET", "/api/me", nil, cl).body["family"].(map[string]any); fam["personId"] != nil || fam["claimPending"] != false {
		t.Errorf("rejected claim: %v", fam)
	}
	// undo the rejection: linked again and back in the queue
	rl := e.do("GET", "/api/admin/family-moderation/rejected", nil, cadm).body["items"].([]any)
	if len(rl) != 1 || rl[0].(map[string]any)["type"] != "claim" || rl[0].(map[string]any)["restorable"] != true {
		t.Fatalf("rejected claims: %v", rl)
	}
	if r := e.do("POST", "/api/admin/family-moderation/rejected/"+rl[0].(map[string]any)["id"].(string)+"/restore", nil, cadm); r.code != 200 {
		t.Fatalf("restore claim: %d %v", r.code, r.body)
	}
	if fam := e.do("GET", "/api/me", nil, cl).body["family"].(map[string]any); fam["personId"] != lena || fam["claimPending"] != true || inQueue(lena) == nil {
		t.Errorf("restored claim: %v", fam)
	}
}

// Playing switches admin mode off: the next question is fetched as an ordinary player.
func TestAdminModePlaySwitchesOff(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-mode@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	if r := e.do("GET", "/api/me", nil, cadm); r.body["adminMode"].(map[string]any)["on"] != true {
		t.Fatalf("test sessions start in admin mode: %v", r.body["adminMode"])
	}
	e.do("GET", "/api/game/next", nil, cadm) // whatever the answer (no family yet), playing ends admin mode
	if r := e.do("GET", "/api/me", nil, cadm); r.body["adminMode"].(map[string]any)["on"] != false {
		t.Errorf("admin mode after playing: %v", r.body["adminMode"])
	}
	// players can't switch admin mode on
	_, cp := e.famPlayer(tn, "player-mode@fam.test")
	if r := e.do("PUT", "/api/me/admin-mode", map[string]any{"on": true}, cp); r.code != 403 {
		t.Errorf("player admin mode: %d", r.code)
	}
}
