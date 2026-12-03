package family

import "testing"

func TestSuggestions(t *testing.T) {
	f := newFixture()
	for _, n := range []string{"Dad", "Mom", "Me", "Bro", "Kid", "Wife"} {
		g := "m"
		if n == "Mom" || n == "Wife" {
			g = "f"
		}
		f.person(n, g, 0, false)
	}
	f.parents("Bro", "Dad", "Mom")
	f.parents("Me", "Dad") // the father was added, the mother not yet
	f.rel(RelPartner, "Me", "Wife", married)
	f.parents("Kid", "Me")
	g := New(f.persons, f.rels)
	id := f.ids
	got := g.SuggestionsFor(id["Me"], 3, nil)
	if len(got) != 2 {
		t.Fatalf("suggestions: %+v", got)
	}
	if s := got[0]; s.Kind != "mother" || s.Person != id["Mom"] || s.Other != id["Me"] || s.Reason != "sibling_parent" {
		t.Errorf("first: %+v", s)
	}
	if s := got[1]; s.Kind != "child" || s.Person != id["Kid"] || s.Other != id["Wife"] || s.Reason != "partner_child" {
		t.Errorf("second: %+v", s)
	}
	// only child: the father's partner is the guess
	f2 := newFixture()
	f2.person("Dad", "m", 0, false)
	f2.person("Mom", "f", 0, false)
	f2.person("Me", "f", 0, false)
	f2.rel(RelPartner, "Dad", "Mom", married)
	f2.parents("Me", "Dad")
	g2 := New(f2.persons, f2.rels)
	if got := g2.SuggestionsFor(f2.ids["Me"], 3, nil); len(got) != 1 || got[0].Person != f2.ids["Mom"] || got[0].Reason != "parent_partner" {
		t.Errorf("only child: %+v", got)
	}
	// skip filter
	if got := g2.SuggestionsFor(f2.ids["Me"], 3, func(Suggestion) bool { return true }); len(got) != 0 {
		t.Errorf("skip: %+v", got)
	}
}
