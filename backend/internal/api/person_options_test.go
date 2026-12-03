package api

import (
	"context"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyPersonOptionsAPI: the own-question editor of a family tenant searches persons (incl. persons without
// login, without oneself), samples random persons, stores picked wrong answers as kind "person", refuses login ids
// and round-trips the persons in the edit form; company tenants get 403 edition.
func TestFamilyPersonOptionsAPI(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, c := e.famPlayer(tn, "anna-opt@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Wagner", "gender": "f"}, c)
	annaID := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Jonas", "surname": "Wagner", "gender": "m",
		"birthDate": "2015-03-02", "relation": map[string]any{"kind": "brother", "otherId": annaID}}, c)
	jonas := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Monika", "surname": "Wagner", "gender": "f",
		"relation": map[string]any{"kind": "mother", "otherId": annaID}}, c)
	monika := famID(t, r, "person")

	if r := e.do("GET", "/api/directory/persons?q=J", nil, c); r.code != 400 {
		t.Errorf("short query: %d", r.code)
	}
	r = e.do("GET", "/api/directory/persons?q=wagner", nil, c)
	if r.code != 200 {
		t.Fatalf("search: %d %v", r.code, r.body)
	}
	got := map[string]map[string]any{}
	for _, p := range r.body["persons"].([]any) {
		got[p.(map[string]any)["id"].(string)] = p.(map[string]any)
	}
	if j := got[jonas]; j == nil || j["relation"] != "Bruder" || j["relationEn"] != "brother" || j["hasLogin"] != false {
		t.Errorf("Jonas (no login): %v", j)
	}
	if got[annaID] != nil || got[monika] == nil {
		t.Errorf("search result: %v", got)
	}
	r = e.do("GET", "/api/directory/random?n=5", nil, c)
	for _, u := range r.body["users"].([]any) {
		if id := u.(map[string]any)["id"]; id != jonas && id != monika {
			t.Errorf("random sample: %v", u)
		}
	}

	// create: give Anna a credit, pick Jonas (person) – a login id is refused
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO player_stats (user_id, tenant_id, credits) VALUES ($1,$2,3)
		ON CONFLICT (user_id) DO UPDATE SET credits=3`, anna, tn.ID); err != nil {
		t.Fatal(err)
	}
	body := func(ref string) map[string]any {
		return map[string]any{"category": "personal", "target": "person", "lang": "de", "text": "Wer backt den besten Apfelkuchen?",
			"distractors": []any{map[string]any{"mode": "pick", "ref": ref}, map[string]any{"mode": "random"}, map[string]any{"mode": "random"}}}
	}
	if r := e.do("POST", "/api/questions", body(anna.String()), c); r.code != 400 || r.body["error"] != "duplicate_option" {
		t.Errorf("own login id: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/questions", body(annaID), c); r.code != 400 || r.body["error"] != "duplicate_option" {
		t.Errorf("own person: %d %v", r.code, r.body)
	}
	bob, cb := e.famPlayer(tn, "bob-opt@fam.test")
	famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Wagner", "gender": "m"}, cb), "person")
	if r := e.do("POST", "/api/questions", body(bob.String()), c); r.code != 400 || r.body["error"] != "unknown_user" {
		t.Errorf("login id: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/questions", body(jonas), c)
	if r.code != 201 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	r = e.do("GET", "/api/questions/"+id, nil, c)
	opts := r.body["options"].([]any)
	if o := opts[1].(map[string]any); o["kind"] != store.OptionPerson || o["ref"] != jonas || o["name"] != "Jonas Wagner" {
		t.Errorf("edit option: %v", o)
	}

	co := e.tenant(store.TenantActive, false)
	coUser := e.user(co, "co-opt@x.test", store.RolePlayer)
	cc := e.sessionFor(co, coUser, store.RolePlayer).cookies[0]
	if r := e.do("GET", "/api/directory/persons?q=wagner", nil, cc); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("company tenant: %d %v", r.code, r.body)
	}
}
