package api

import (
	"context"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Missing genders as to-dos: Männlich / Weiblich set it, "Nichts davon" keeps it open without asking again – +25 once.
func TestFamilyGenderTodos(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-gender@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Gen", "gender": "f"}, c), "person")
	kim := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Kim", "surname": "Gen", "gender": "x",
		"relation": map[string]any{"kind": "child", "otherId": anna}}, c), "person")
	alex := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Alex", "surname": "Gen", "gender": "x",
		"relation": map[string]any{"kind": "child", "otherId": anna}}, c), "person")
	todos := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
			if it := it.(map[string]any); it["kind"] == "missing_gender" {
				out[it["personId"].(string)] = it
			}
		}
		return out
	}
	g := todos()
	if len(g) != 2 || g[kim]["action"] != "gender_answer" || g[kim]["points"] != float64(25) {
		t.Fatalf("todos: %v", g)
	}
	if r := e.do("POST", "/api/family/persons/"+kim+"/gender-answer", map[string]any{"gender": "x"}, c); r.code != 400 {
		t.Errorf("x is no answer: %d", r.code)
	}
	if r := e.do("POST", "/api/family/persons/"+kim+"/gender-answer", map[string]any{"gender": "m"}, c); r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("male: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+kim, nil, c); r.body["person"].(map[string]any)["gender"] != "m" {
		t.Errorf("gender not set: %v", r.body["person"])
	}
	if r := e.do("POST", "/api/family/persons/"+alex+"/gender-answer", map[string]any{"none": true}, c); r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("none: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+alex+"/gender-answer", map[string]any{"none": true}, c); r.code != 409 {
		t.Errorf("second answer: %d", r.code)
	}
	if g := todos(); len(g) != 0 {
		t.Errorf("answered genders still asked: %v", g)
	}
	if r := e.do("GET", "/api/family/persons/"+alex, nil, c); r.body["person"].(map[string]any)["gender"] != "x" {
		t.Errorf("'nichts davon' keeps the gender open: %v", r.body["person"])
	}
	// the +25s reach the leaderboards too (the keys already existed from the person points, so nothing is rebuilt)
	total := e.do("GET", "/api/me", nil, c).body["stats"].(map[string]any)["points"]
	for _, period := range []string{"week", "month", "all"} {
		me, _ := e.do("GET", "/api/leaderboard?period="+period, nil, c).body["me"].(map[string]any)
		if me == nil || me["points"] != total {
			t.Errorf("%s leaderboard: me %v, want %v points", period, me, total)
		}
	}
}

// Two parents of the same child without a partner relation: the to-do names the shared child as the reason.
func TestFamilyMissingPartnerTodoText(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-pair@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Pair", "gender": "f"}, c), "person")
	dad := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Heinz", "surname": "Pair", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": anna}}, c), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Christiane", "surname": "Pair", "gender": "f",
		"relation": map[string]any{"kind": "mother", "otherId": anna}}, c), "person")
	find := func() map[string]any {
		for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
			if it := it.(map[string]any); it["kind"] == "missing_partner" {
				return it
			}
		}
		return nil
	}
	it := find()
	if it == nil {
		t.Fatal("no missing_partner to-do")
	}
	text := it["text"].(string)
	if !strings.Contains(text, "haben eine gemeinsame Tochter (Anna). Wie waren oder sind die beiden verbunden?") ||
		!strings.Contains(text, "Heinz Pair") || !strings.Contains(text, "Christiane Pair") {
		t.Errorf("text: %q", text)
	}
	// "Waren verheiratet" (divorced) counts as a partner relation too
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "married", "personId": dad, "otherId": mom, "married": true, "status": "former"}, c); r.code != 201 {
		t.Fatalf("former marriage: %d %v", r.code, r.body)
	}
	if it := find(); it != nil {
		t.Errorf("still asked: %v", it)
	}
}

// The other parent of a common child without a partner relation is suggested as partner on the person page;
// "Waren verheiratet" (was_married) creates a former marriage.
func TestFamilyCoParentSuggestion(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-copa@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Copa", "gender": "f"}, c), "person")
	dad := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Heinz", "surname": "Copa", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": anna}}, c), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Christiane", "surname": "Copa", "gender": "f",
		"relation": map[string]any{"kind": "mother", "otherId": anna}}, c), "person")
	list, _ := e.do("GET", "/api/family/persons/"+dad+"/suggestions", nil, c).body["suggestions"].([]any)
	if len(list) == 0 || list[0].(map[string]any)["kind"] != "partner" || list[0].(map[string]any)["personId"] != mom ||
		list[0].(map[string]any)["reason"] != "co_parent" {
		t.Fatalf("suggestions: %v", list)
	}
	r := e.do("POST", "/api/family/persons/"+dad+"/suggestions/accept", map[string]any{"kind": "was_married", "personId": mom, "otherId": dad}, c)
	if r.code != 201 || r.body["points"] != float64(25) {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	rel := r.body["relations"].([]any)[0].(map[string]any)
	if rel["kind"] != "partner" || rel["married"] != true || rel["status"] != "former" {
		t.Errorf("relation: %v", rel)
	}
	if list, _ := e.do("GET", "/api/family/persons/"+dad+"/suggestions", nil, c).body["suggestions"].([]any); len(list) != 0 {
		t.Errorf("still suggested: %v", list)
	}
}

// A person whose login was never used is edited like a person without login; after the first sign-in only the
// person (and staff) may change it.
func TestFamilyEditUnusedLogin(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-unused@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Unused", "gender": "f"}, c), "person")
	ben := e.user(tn, "ben-unused@fam.test", store.RolePlayer) // invited, never signed in
	id := e.famInsert(tn, store.FamilyPerson{GivenName: "Ben", Surname: "Unused", Gender: family.GenderMale, UserID: &ben})
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "brother", "personId": id.String(), "otherId": anna}, c); r.code != 201 {
		t.Fatalf("brother: %d %v", r.code, r.body)
	}
	ctx := context.Background()
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET first_login_at=NULL, last_active_at=NULL WHERE id=$1`, ben); err != nil {
		t.Fatal(err)
	}
	if r := e.do("PUT", "/api/family/persons/"+id.String(), map[string]any{"residence": "Kassel"}, c); r.code != 200 {
		t.Fatalf("never signed in: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET first_login_at=now() WHERE id=$1`, ben); err != nil {
		t.Fatal(err)
	}
	if r := e.do("PUT", "/api/family/persons/"+id.String(), map[string]any{"residence": "Fulda"}, c); r.code != 403 {
		t.Errorf("signed in: %d %v", r.code, r.body)
	}
}

// Edit range: players update persons without (used) login up to 4 kinship steps – data and photos, children
// included; a second cousin (6 steps) is out of range unless entered by oneself.
func TestFamilyEditRange(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-range@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, c := e.famPlayer(tn, "anna-range@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Range", "gender": "f"}, c), "person")
	add := func(given, kind, other, birth string) string { // entered by the admin (not "own" entries of Anna)
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Range", "gender": "f", "relation": map[string]any{"kind": kind, "otherId": other}}
		if birth != "" {
			body["birthDate"] = birth
		}
		return famID(t, e.do("POST", "/api/admin/family/persons", body, cadm), "person")
	}
	mom := add("Mama", "mother", anna, "1960-01-01")
	gma := add("Oma", "mother", mom, "1935-01-01")
	aunt := add("Tante", "daughter", gma, "1962-01-01")
	cousin := add("Cousine", "daughter", aunt, "1990-01-01")
	little := add("Klein", "daughter", cousin, "2020-01-01") // first cousin once removed (5 steps), a child
	ggma := add("Uroma", "mother", gma, "1910-01-01")
	gaunt := add("Großtante", "daughter", ggma, "1937-01-01")
	gcousin := add("Cousin2", "daughter", add("Kind der Großtante", "daughter", gaunt, "1965-01-01"), "1995-01-01") // 6 steps
	put := func(id string) int {
		return e.do("PUT", "/api/family/persons/"+id, map[string]any{"residence": "Kassel"}, c).code
	}
	for name, id := range map[string]string{"mother": mom, "aunt": aunt, "cousin": cousin, "great-aunt": gaunt} {
		if code := put(id); code != 200 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for name, id := range map[string]string{"cousin's child (5)": little, "second cousin (6)": gcousin} {
		if code := put(id); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// photos: a child within range (niece) – allowed for the aunt, no parent needed
	sis := add("Schwester", "daughter", mom, "1988-01-01")
	niece := add("Nichte", "daughter", sis, "2019-01-01")
	if d := e.do("GET", "/api/family/persons/"+niece, nil, c); d.body["canPhoto"] != true {
		t.Errorf("photo of a niece (child, 3 steps): %v", d.body["canPhoto"])
	}
	if d := e.do("GET", "/api/family/persons/"+little, nil, c); d.body["canPhoto"] != false {
		t.Errorf("photo of a cousin's child (5 steps): %v", d.body["canPhoto"])
	}
}
