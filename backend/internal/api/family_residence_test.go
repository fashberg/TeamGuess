package api

import (
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// Residence guesses in "Deine Familien-Aufgaben": the partner's place ("Wohnt … auch in …?") and, for a child
// with parents living apart, one button per place ("Wo wohnt …?"); "Stimmt so" sets the residence, "Stimmt nicht" /
// "Nichts davon" stores the no – each +25 once. Private residences are no source.
func TestFamilyResidenceGuesses(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-res@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Res", "gender": "f",
		"residence": "Kassel"}, c), "person")
	ben := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Ben", "surname": "Res", "gender": "m",
		"relation": map[string]any{"kind": "married", "otherId": anna}}, c), "person")
	ex := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Eva", "surname": "Alt", "gender": "f", "residence": "Göttingen",
		"relation": map[string]any{"kind": "partner", "otherId": ben, "married": true, "status": "former"}}, c), "person")
	kid := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Kai", "surname": "Res", "gender": "m", "birthDate": "2018-04-01",
		"relation": map[string]any{"kind": "child", "otherId": ben}}, c), "person")
	e.do("POST", "/api/family/relations", map[string]any{"kind": "mother", "personId": ex, "otherId": kid}, c)
	guesses := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
			if it := it.(map[string]any); it["kind"] == "residence_suggestion" {
				out[it["personId"].(string)] = it
			}
		}
		return out
	}
	g := guesses()
	if it := g[ben]; it == nil || it["text"] != "Wohnt Ben Res auch in Kassel?" || it["action"] != "residence_guess" || it["points"] != float64(25) {
		t.Fatalf("ben: %v", g)
	}
	if it := g[kid]; it == nil || it["text"] != "Wohnt Kai Res auch in Göttingen?" {
		t.Fatalf("kai: %v", g)
	}
	// Kai: Kassel is no option yet (Ben has no residence); Göttingen from his mother
	if pl := g[kid]["preset"].(map[string]any)["places"].([]any); len(pl) != 1 || pl[0] != "Göttingen" {
		t.Fatalf("kai places: %v", pl)
	}
	// a place that is not offered is refused; "Stimmt so" sets Ben's residence (+25)
	if r := e.do("POST", "/api/family/persons/"+ben+"/residence-guess", map[string]any{"value": "Berlin"}, c); r.code != 409 {
		t.Fatalf("not offered: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+ben+"/residence-guess", map[string]any{"value": "kassel"}, c); r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+ben, nil, c); r.body["person"].(map[string]any)["residence"] != "Kassel" {
		t.Fatalf("residence not set: %v", r.body["person"])
	}
	// now the parents live apart → both places for Kai
	g = guesses()
	if g[ben] != nil || g[kid] == nil || g[kid]["text"] != "Wo wohnt Kai Res?" || len(g[kid]["preset"].(map[string]any)["places"].([]any)) != 2 {
		t.Fatalf("after accept: %v", g)
	}
	// "Nichts davon": +25 once, not offered again
	r := e.do("POST", "/api/family/persons/"+kid+"/residence-guess", map[string]any{"reject": []string{"Göttingen", "Kassel"}}, c)
	if r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if g := guesses(); g[kid] != nil {
		t.Fatalf("rejected guess offered again: %v", g[kid])
	}
	// a private residence is no source for others
	e2, c2 := e.famPlayer(tn, "otto-res@fam.test")
	_ = e2
	otto := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Otto", "surname": "Priv", "gender": "m",
		"residence": "Fulda", "privateFields": []string{"residence"}}, c2), "person")
	e.do("POST", "/api/family/persons", map[string]any{"givenName": "Paula", "surname": "Priv", "gender": "f",
		"relation": map[string]any{"kind": "married", "otherId": otto}}, c)
	for _, it := range guesses() {
		if it["text"] == "Wohnt Paula Priv auch in Fulda?" {
			t.Fatal("private residence leaked")
		}
	}
}
