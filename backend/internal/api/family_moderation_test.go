package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family moderation queue: player entries are queued (persons, relations incl. social kinds, disputes), staff
// entries aren't; approve confirms (and clears the "Stimmt das?" to-do), reject soft-deletes and reverts the
// points; moderators and admins only; the overview count follows the queue.
func TestFamilyModeration(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, ca := e.famPlayer(tn, "anna-mod@fam.test")
	_, cb := e.famPlayer(tn, "bob-mod@fam.test")
	modID := e.user(tn, "mod-mod@fam.test", store.RoleModerator)
	cm := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	adminID := e.user(tn, "admin-mod@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Weber", "gender": "f"}, ca)
	if r.code != 201 {
		t.Fatalf("anna self: %d %v", r.code, r.body)
	}
	annaP := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Jana", "surname": "Hoffmann", "gender": "f"}, cb)
	if r.code != 201 {
		t.Fatalf("bob self: %d %v", r.code, r.body)
	}
	janaP := famID(t, r, "person")

	queue := func() (int, []map[string]any) {
		t.Helper()
		r := e.do("GET", "/api/admin/family-moderation", nil, cm)
		if r.code != 200 {
			t.Fatalf("queue: %d %v", r.code, r.body)
		}
		var out []map[string]any
		for _, it := range r.body["items"].([]any) {
			out = append(out, it.(map[string]any))
		}
		return int(r.body["count"].(float64)), out
	}
	find := func(items []map[string]any, typ, id string) map[string]any {
		for _, it := range items {
			if it["type"] == typ && it["id"] == id {
				return it
			}
		}
		return nil
	}
	overview := func() int {
		t.Helper()
		r := e.do("GET", "/api/admin/overview", nil, cm)
		for _, x := range r.body["tenants"].([]any) {
			m := x.(map[string]any)
			if m["tenantId"] == tn.ID.String() {
				return int(m["familyPending"].(float64))
			}
		}
		t.Fatalf("overview without tenant: %v", r.body)
		return -1
	}
	points := func() int { return e.count(`SELECT points FROM player_stats WHERE user_id=$1`, anna) }

	// own persons are not moderated
	if n, _ := queue(); n != 0 {
		t.Fatalf("queue after self: %d", n)
	}
	// Anna adds Klaus as Jana's father (Jana has a login → unconfirmed, "Stimmt das?" for Bob)
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Klaus", "surname": "Hoffmann", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": janaP}}, ca)
	if r.code != 201 || r.body["points"].(float64) != 150 {
		t.Fatalf("klaus: %d %v", r.code, r.body)
	}
	klausP := famID(t, r, "person")
	relKlaus := famID(t, r, "relation")
	n, items := queue()
	if n != 2 || overview() != 2 {
		t.Fatalf("queue/overview after klaus: %d %v", n, items)
	}
	it := find(items, "relation", relKlaus)
	if it == nil || it["reason"] != "new" || it["createdBy"].(map[string]any)["name"] != "Anna Weber" ||
		it["text"] != "Anna Weber hat eingetragen: Klaus Hoffmann ist der Vater von Jana Hoffmann." ||
		it["textEn"] != "Anna Weber added: Klaus Hoffmann is Jana Hoffmann's father." {
		t.Fatalf("relation item: %v", it)
	}
	ps := it["persons"].([]any)
	if ps[0].(map[string]any)["id"] != klausP || ps[1].(map[string]any)["id"] != janaP {
		t.Errorf("relation persons: %v", ps)
	}
	if p := find(items, "person", klausP); p == nil || !strings.Contains(p["text"].(string), "Klaus Hoffmann (neue Person)") {
		t.Errorf("person item: %v", p)
	}
	hasFact := func() bool {
		r := e.do("GET", "/api/family/todos", nil, cb)
		for _, x := range r.body["items"].([]any) {
			if m := x.(map[string]any); m["kind"] == "unconfirmed_fact" && m["relationId"] == relKlaus {
				return true
			}
		}
		return false
	}
	if !hasFact() {
		t.Fatal("bob has no 'Stimmt das?' to-do")
	}

	// permissions: players never; company tenants: edition
	if r := e.do("GET", "/api/admin/family-moderation", nil, ca); r.code != 403 {
		t.Errorf("player queue: %d", r.code)
	}
	if r := e.do("POST", "/api/admin/family-moderation/relation/"+relKlaus+"/approve", nil, ca); r.code != 403 {
		t.Errorf("player approve: %d", r.code)
	}
	co := e.tenant(store.TenantActive, false)
	coMod := e.user(co, "mod-co@x.test", store.RoleModerator)
	if r := e.do("GET", "/api/admin/family-moderation", nil, e.sessionFor(co, coMod, store.RoleModerator).cookies[0]); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("company queue: %d %v", r.code, r.body)
	}
	// platform admin via ?tenant=
	sa := e.user(co, "sa-mod@x.test", store.RoleSuperAdmin)
	if r := e.do("GET", "/api/admin/family-moderation?tenant="+tn.ID.String(), nil, e.sessionFor(co, sa, store.RoleSuperAdmin).cookies[0]); r.code != 200 || r.body["count"].(float64) != 2 {
		t.Errorf("super admin queue: %d %v", r.code, r.body)
	}

	// moderator approves the relation → confirmed, out of the queue, Bob's to-do gone
	if r := e.do("POST", "/api/admin/family-moderation/relation/"+relKlaus+"/approve", nil, cm); r.code != 200 {
		t.Fatalf("approve: %d %v", r.code, r.body)
	}
	if hasFact() {
		t.Error("'Stimmt das?' still open after approval")
	}
	if e.count(`SELECT count(*) FROM family_relations WHERE id=$1 AND confirmed_at IS NOT NULL AND NOT mod_pending`, relKlaus) != 1 {
		t.Error("relation not confirmed")
	}
	if r := e.do("POST", "/api/admin/family-moderation/relation/"+relKlaus+"/approve", nil, cm); r.code != 409 || r.body["error"] != "not_pending" {
		t.Errorf("approve twice: %d %v", r.code, r.body)
	}
	// admin approves the person → confirmed (no login)
	if r := e.do("POST", "/api/admin/family-moderation/person/"+klausP+"/approve", nil, cadm); r.code != 200 {
		t.Fatalf("approve person: %d %v", r.code, r.body)
	}
	if e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND confirmed_at IS NOT NULL AND NOT mod_pending`, klausP) != 1 {
		t.Error("person not approved")
	}
	if n, _ := queue(); n != 0 || overview() != 0 {
		t.Fatalf("queue after approvals: %d", n)
	}

	// reject a new person (with a social relation): soft delete, points of person + relation reverted
	before := points()
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Udo", "surname": "Unsinn", "gender": "m",
		"relation": map[string]any{"kind": "friend", "otherId": annaP}}, ca)
	if r.code != 201 || r.body["points"].(float64) != 150 {
		t.Fatalf("udo: %d %v", r.code, r.body)
	}
	udoP := famID(t, r, "person")
	if n, items := queue(); n != 2 || !strings.Contains(find(items, "relation", famID(t, r, "relation"))["text"].(string), " ist der Freund von ") &&
		!strings.Contains(find(items, "relation", famID(t, r, "relation"))["text"].(string), " ist die Freundin von ") {
		t.Fatalf("udo queue: %d %v", n, items)
	}
	// a rejection needs a reason
	for _, body := range []any{nil, map[string]any{"reason": "  "}} {
		if r := e.do("POST", "/api/admin/family-moderation/person/"+udoP+"/reject", body, cm); r.code != 400 {
			t.Fatalf("reject without reason: %d %v", r.code, r.body)
		}
	}
	reason := map[string]any{"reason": "Gibt es nicht"}
	if r := e.do("POST", "/api/admin/family-moderation/person/"+udoP+"/reject", reason, cm); r.code != 200 {
		t.Fatalf("reject person: %d %v", r.code, r.body)
	}
	// undo: the "Rejected" list shows it with the reason; restore → back in the queue, points booked again
	rejected := func(c *http.Cookie) []any {
		r := e.do("GET", "/api/admin/family-moderation/rejected", nil, c)
		if r.code != 200 {
			t.Fatalf("rejected list: %d %v", r.code, r.body)
		}
		return r.body["items"].([]any)
	}
	rl := rejected(cm)
	if len(rl) != 1 || rl[0].(map[string]any)["reason"] != "Gibt es nicht" || rl[0].(map[string]any)["restorable"] != true ||
		!strings.Contains(rl[0].(map[string]any)["text"].(string), "Udo Unsinn") {
		t.Fatalf("rejected: %v", rl)
	}
	if got := points(); got != before {
		t.Errorf("points after reject: %d, want %d", got, before)
	}
	rjID := rl[0].(map[string]any)["id"].(string)
	if r := e.do("POST", "/api/admin/family-moderation/rejected/"+rjID+"/restore", nil, cm); r.code != 200 {
		t.Fatalf("restore: %d %v", r.code, r.body)
	}
	if got := points(); got != before+150 {
		t.Errorf("points after restore: %d, want %d", got, before+150)
	}
	if n, _ := queue(); n != 2 || len(rejected(cm)) != 0 {
		t.Fatalf("queue after restore: %d", n)
	}
	if r := e.do("POST", "/api/admin/family-moderation/rejected/"+rjID+"/restore", nil, cm); r.code != 404 {
		t.Errorf("restore twice: %d", r.code)
	}
	if r := e.do("POST", "/api/admin/family-moderation/person/"+udoP+"/reject", reason, cm); r.code != 200 {
		t.Fatalf("reject person again: %d %v", r.code, r.body)
	}
	if e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND deleted_at IS NOT NULL`, udoP) != 1 {
		t.Error("udo not soft-deleted")
	}
	if got := points(); got != before {
		t.Errorf("points after reject: %d, want %d", got, before)
	}
	if n, _ := queue(); n != 0 {
		t.Fatalf("queue after person reject: %d", n)
	}

	// disputed relation: Anna says Jana is her godmother, Bob disputes → queued as disputed; moderator rejects
	before = points()
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "godmother", "personId": janaP, "otherId": annaP}, ca)
	if r.code != 201 {
		t.Fatalf("godmother: %d %v", r.code, r.body)
	}
	relSis := famID(t, r, "relation")
	if r := e.do("POST", "/api/family/relations/"+relSis+"/dispute", nil, cb); r.code != 200 {
		t.Fatalf("dispute: %d %v", r.code, r.body)
	}
	_, items = queue()
	if it := find(items, "relation", relSis); it == nil || it["reason"] != "disputed" || it["disputedBy"].(map[string]any)["name"] != "Jana Hoffmann" ||
		!strings.HasPrefix(it["text"].(string), "Jana Hoffmann bestreitet: ") {
		t.Fatalf("disputed item: %v", it)
	}
	if r := e.do("POST", "/api/admin/family-moderation/relation/"+relSis+"/reject", map[string]any{"reason": "falsch"}, cm); r.code != 200 {
		t.Fatalf("reject relation: %d %v", r.code, r.body)
	}
	if e.count(`SELECT count(*) FROM family_relations WHERE id=$1 AND deleted_at IS NOT NULL`, relSis) != 1 {
		t.Error("relation not soft-deleted")
	}
	if got := points(); got != before {
		t.Errorf("points after relation reject: %d, want %d (before %d)", got, before, before)
	}

	// a confirmation by the concerned person takes a relation out of the queue
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "colleague", "personId": janaP, "otherId": annaP}, ca)
	relCol := famID(t, r, "relation")
	if n, _ := queue(); n != 1 {
		t.Fatalf("colleague queued: %d", n)
	}
	if r := e.do("POST", "/api/family/relations/"+relCol+"/confirm", nil, cb); r.code != 200 {
		t.Fatalf("confirm: %d %v", r.code, r.body)
	}
	if n, _ := queue(); n != 0 {
		t.Errorf("queue after own confirmation: %d", n)
	}

	// approve-all: only the listed entries; staff entries are never queued
	var list []map[string]any
	for _, g := range []string{"Ida", "Max"} {
		r := e.do("POST", "/api/family/persons", map[string]any{"givenName": g, "surname": "Weber", "gender": "x",
			"relation": map[string]any{"kind": "child", "otherId": annaP}}, ca)
		if r.code != 201 {
			t.Fatalf("%s: %d %v", g, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Adam", "surname": "Admin"}, cadm); r.code != 201 {
		t.Fatalf("admin person: %d %v", r.code, r.body)
	}
	n, items = queue()
	if n != 4 {
		t.Fatalf("queue before approve-all: %d %v", n, items)
	}
	for _, it := range items[:3] {
		list = append(list, map[string]any{"type": it["type"], "id": it["id"]})
	}
	if r := e.do("POST", "/api/admin/family-moderation/approve-all", map[string]any{"items": list}, cm); r.code != 200 || r.body["approved"].(float64) != 3 {
		t.Fatalf("approve-all: %d %v", r.code, r.body)
	}
	if n, _ := queue(); n != 1 || overview() != 1 {
		t.Errorf("queue after approve-all: %d", n)
	}
	// rejecting a person with a login is refused
	if r := e.do("POST", "/api/admin/family-moderation/person/"+annaP+"/reject", map[string]any{"reason": "x"}, cm); r.code != 409 {
		t.Errorf("reject own person (not queued): %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/family-moderation/thing/"+annaP+"/approve", nil, cm); r.code != 400 {
		t.Errorf("bad type: %d %v", r.code, r.body)
	}
}
