package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// famTodo: the to-do of a kind for a person (nil if absent).
func famTodo(t *testing.T, e *manualEnv, c *http.Cookie, kind, personID string) map[string]any {
	t.Helper()
	r := e.do("GET", "/api/family/todos", nil, c)
	if r.code != 200 {
		t.Fatalf("todos: %d %v", r.code, r.body)
	}
	for _, it := range r.body["items"].([]any) {
		m := it.(map[string]any)
		if m["kind"] == kind && (personID == "" || m["personId"] == personID) {
			return m
		}
	}
	return nil
}

// famParentsTodo: any parents to-do (missing_parents/_father/_mother/_parent) for a person.
func famParentsTodo(t *testing.T, e *manualEnv, c *http.Cookie, personID string) map[string]any {
	t.Helper()
	for _, k := range []string{"missing_parents", "missing_father", "missing_mother", "missing_parent"} {
		if m := famTodo(t, e, c, k, personID); m != nil {
			return m
		}
	}
	return nil
}

func TestFamilyTodosParentsAndNotRecorded(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, anna := e.famPlayer(tn, "anna-nr@fam.test")
	_, bob := e.famPlayer(tn, "bob-nr@fam.test")
	_, carl := e.famPlayer(tn, "carl-nr@fam.test")

	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Nolte", "gender": "f", "birthDate": "1980-01-02"}, anna)
	if r.code != 201 {
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	annaID := famID(t, r, "person")
	child := func(given, birth string) string {
		r := e.do("POST", "/api/family/persons", map[string]any{"givenName": given, "surname": "Nolte", "gender": "f", "birthDate": birth,
			"relation": map[string]any{"kind": "child", "otherId": annaID}}, anna)
		if r.code != 201 {
			t.Fatalf("child %s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	petra := child("Petra", "2012-05-06")

	// one parent (the mother) known → only the father is asked for, the dialog offers only "father"
	td := famParentsTodo(t, e, anna, petra)
	if td == nil || td["kind"] != "missing_father" || td["notRecord"] != "father" {
		t.Fatalf("one parent known: %v", td)
	}
	if kinds := fmt.Sprint(td["preset"].(map[string]any)["kinds"]); kinds != "[father]" {
		t.Errorf("preset kinds: %s", kinds)
	}
	// both parents known → no parents to-do
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Karl", "surname": "Nolte", "gender": "m", "birthDate": "1978-03-04",
		"relation": map[string]any{"kind": "father", "otherId": petra}}, anna)
	if r.code != 201 {
		t.Fatalf("father: %d %v", r.code, r.body)
	}
	if td := famParentsTodo(t, e, anna, petra); td != nil {
		t.Errorf("both parents known, still a to-do: %v", td)
	}
	// relation dialog: the other's gender is part of the stored relations
	r = e.do("GET", "/api/family/persons/"+petra, nil, anna)
	if rels := r.body["relations"].([]any); len(rels) != 2 || rels[0].(map[string]any)["other"].(map[string]any)["gender"] == nil {
		t.Errorf("relations with gender: %v", rels)
	}

	// "nicht erfassen": Bob marks Tom's father as not recorded → the to-do disappears for everyone
	tom := child("Tom", "2015-07-08")
	if famParentsTodo(t, e, anna, tom) == nil {
		t.Fatal("tom: parents to-do expected")
	}
	if r := e.do("POST", "/api/family/persons/"+tom+"/not-recorded", map[string]any{"aspect": "bogus"}, bob); r.code != 400 {
		t.Errorf("invalid aspect: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+tom+"/not-recorded", map[string]any{"aspect": "owner"}, bob); r.code != 400 {
		t.Errorf("owner on a person: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/family/persons/"+tom+"/not-recorded", map[string]any{"aspect": "father"}, bob)
	if r.code != 200 || len(r.body["notRecorded"].([]any)) != 1 {
		t.Fatalf("set not recorded: %d %v", r.code, r.body)
	}
	if td := famParentsTodo(t, e, anna, tom); td != nil {
		t.Errorf("not recorded still asked: %v", td)
	}
	// the person page shows the note (Anna as guardian of the minor may undo)
	r = e.do("GET", "/api/family/persons/"+tom, nil, anna)
	nr := r.body["person"].(map[string]any)["notRecorded"].([]any)
	if len(nr) != 1 || nr[0].(map[string]any)["aspect"] != "father" || nr[0].(map[string]any)["canUndo"] != true {
		t.Errorf("person notRecorded: %v", nr)
	}
	// Carl (neither admin, the person, a guardian nor the setter) may not undo
	if r := e.do("DELETE", "/api/family/persons/"+tom+"/not-recorded/father", nil, carl); r.code != 403 {
		t.Errorf("carl undo: %d %v", r.code, r.body)
	}
	r = e.do("GET", "/api/family/persons/"+tom, nil, carl)
	if nr := r.body["person"].(map[string]any)["notRecorded"].([]any); len(nr) != 1 || nr[0].(map[string]any)["canUndo"] != false {
		t.Errorf("carl canUndo: %v", nr)
	}
	// the setter undoes → the to-do is back
	if r := e.do("DELETE", "/api/family/persons/"+tom+"/not-recorded/father", nil, bob); r.code != 200 {
		t.Fatalf("undo: %d %v", r.code, r.body)
	}
	if td := famParentsTodo(t, e, anna, tom); td == nil || td["kind"] != "missing_father" {
		t.Errorf("after undo: %v", td)
	}
	if r := e.do("DELETE", "/api/family/persons/"+tom+"/not-recorded/father", nil, bob); r.code != 404 {
		t.Errorf("undo twice: %d", r.code)
	}
	// birthday: not recorded hides the to-do; entering it later clears the mark
	lena := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Lena", "surname": "Nolte", "gender": "f",
		"relation": map[string]any{"kind": "sister", "otherId": annaID}}, anna)
	lenaID := famID(t, lena, "person")
	if famTodo(t, e, anna, "missing_birthday", lenaID) == nil {
		t.Fatal("birthday to-do expected")
	}
	if r := e.do("POST", "/api/family/persons/"+lenaID+"/not-recorded", map[string]any{"aspect": "birthday"}, anna); r.code != 200 {
		t.Fatalf("birthday not recorded: %d %v", r.code, r.body)
	}
	if famTodo(t, e, anna, "missing_birthday", lenaID) != nil {
		t.Error("birthday to-do still shown")
	}

	// "Ich habe keine" (pets): only for the own person; hides add_pets; adding a pet removes the mark
	if famTodo(t, e, anna, "add_pets", "") == nil {
		t.Fatal("add_pets expected")
	}
	if r := e.do("POST", "/api/family/persons/"+annaID+"/not-recorded", map[string]any{"aspect": "pets"}, bob); r.code != 403 {
		t.Errorf("pets for someone else: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+annaID+"/not-recorded", map[string]any{"aspect": "pets"}, anna); r.code != 200 {
		t.Fatalf("no pets: %d %v", r.code, r.body)
	}
	if td := famTodo(t, e, anna, "add_pets", ""); td != nil {
		t.Errorf("add_pets after 'no pets': %v", td)
	}
	r = e.do("POST", "/api/family/persons", map[string]any{"kind": "pet", "givenName": "Bello", "species": "Hund",
		"relation": map[string]any{"kind": "pet", "otherId": annaID}}, anna)
	if r.code != 201 {
		t.Fatalf("pet: %d %v", r.code, r.body)
	}
	r = e.do("GET", "/api/family/persons/"+annaID, nil, anna)
	if nr := r.body["person"].(map[string]any)["notRecorded"].([]any); len(nr) != 0 {
		t.Errorf("pets mark not cleared by a new pet: %v", nr)
	}
}
