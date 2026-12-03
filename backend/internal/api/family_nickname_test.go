package api

import (
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// Nickname (Spitzname): stored, returned on the record and the list rows, shown instead of the given name with
// showNickname, cleared with "" (which also clears the flag), at most 40 characters.
func TestFamilyPersonNickname(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-nick@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Habelt", "gender": "f"}, c), "person")
	willi := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Wilhelm", "surname": "Habelt", "gender": "m",
		"nickname": "  Willi ", "relation": map[string]any{"kind": "father", "otherId": anna}}, c), "person")
	get := func() map[string]any {
		r := e.do("GET", "/api/family/persons/"+willi, nil, c)
		if r.code != 200 {
			t.Fatalf("get: %d %v", r.code, r.body)
		}
		return r.body["person"].(map[string]any)
	}
	row := func() map[string]any {
		for _, p := range e.do("GET", "/api/family/persons", nil, c).body["persons"].([]any) {
			if p := p.(map[string]any); p["id"] == willi {
				return p
			}
		}
		t.Fatal("person missing in the list")
		return nil
	}
	if p := get(); p["nickname"] != "Willi" || p["showNickname"] != false || p["displayName"] != "Wilhelm Habelt" || p["givenName"] != "Wilhelm" {
		t.Fatalf("created: %v", p)
	}
	if r := row(); r["nickname"] != "Willi" || r["showNickname"] != false {
		t.Fatalf("list row: %v", r)
	}
	// the list search finds the nickname
	if ps := e.do("GET", "/api/family/persons?q=willi", nil, c).body["persons"].([]any); len(ps) != 1 {
		t.Fatalf("search by nickname: %v", ps)
	}
	// show the nickname: the display name uses it, the given name stays
	if r := e.do("PUT", "/api/family/persons/"+willi, map[string]any{"showNickname": true}, c); r.code != 200 {
		t.Fatalf("show nickname: %d %v", r.code, r.body)
	}
	if p := get(); p["showNickname"] != true || p["displayName"] != "Willi Habelt" || p["givenName"] != "Wilhelm" {
		t.Fatalf("shown: %v", p)
	}
	if r := row(); r["displayName"] != "Willi Habelt" || r["showNickname"] != true {
		t.Fatalf("list row shown: %v", r)
	}
	// update without the field keeps it; too long → invalid_person / nickname_too_long
	if r := e.do("PUT", "/api/family/persons/"+willi, map[string]any{"residence": "Kassel"}, c); r.code != 200 || get()["nickname"] != "Willi" {
		t.Fatalf("unrelated update: %d %v", r.code, r.body)
	}
	r := e.do("PUT", "/api/family/persons/"+willi, map[string]any{"nickname": strings.Repeat("ä", 41)}, c)
	if r.code != 400 || r.body["error"] != "invalid_person" || !strings.Contains(strings.Join(anyStrings(r.body["fields"]), ","), "nickname_too_long") {
		t.Fatalf("too long: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/family/persons/"+willi, map[string]any{"nickname": strings.Repeat("ä", 40)}, c); r.code != 200 {
		t.Fatalf("40 characters: %d %v", r.code, r.body)
	}
	// clearing the nickname clears the flag
	if r := e.do("PUT", "/api/family/persons/"+willi, map[string]any{"nickname": ""}, c); r.code != 200 {
		t.Fatalf("clear: %d %v", r.code, r.body)
	}
	if p := get(); p["nickname"] != "" || p["showNickname"] != false || p["displayName"] != "Wilhelm Habelt" {
		t.Fatalf("cleared: %v", p)
	}
}

func anyStrings(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
