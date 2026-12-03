package family

import "testing"

func TestHouseholds(t *testing.T) {
	f := newFixture()
	f.person("Henrik", "m", 1942, false)
	f.person("Margarete", "f", 1944, false)
	f.person("Jonas", "m", 1980, false)
	f.person("Ida", "f", 1982, false)
	f.person("Bernd", "m", 1951, false)
	f.person("Sabine", "f", 1958, false)
	f.person("Mia", "f", 1987, false)
	f.person("Tobias", "m", 1990, false)
	f.person("Frank", "m", 1960, false)
	f.person("Emma", "f", 1995, false)
	f.person("Ursula", "f", 1962, false)
	sur := map[string]string{"Henrik": "Lindholm", "Margarete": "Lindholm", "Jonas": "Lindholm", "Ida": "Lindholm", "Bernd": "Müller",
		"Sabine": "Müller", "Mia": "Müller", "Tobias": "Müller", "Frank": "Brenner", "Emma": "Brenner", "Ursula": "Hartmann"}
	for i := range f.persons {
		f.persons[i].Surname = sur[f.persons[i].GivenName]
	}
	f.rel(RelPartner, "Henrik", "Margarete", married)
	f.parents("Jonas", "Henrik", "Margarete")
	f.parents("Ida", "Henrik", "Margarete")
	f.rel(RelPartner, "Bernd", "Sabine", married)
	f.parents("Mia", "Bernd", "Sabine")
	f.parents("Tobias", "Bernd", "Sabine")
	f.rel(RelPartner, "Jonas", "Mia")
	f.rel(RelPartner, "Frank", "Ursula", former)
	f.parents("Emma", "Frank", "Ursula")
	g := New(f.persons, f.rels)
	id := f.ids
	hh := func(n string) *Household { return g.HouseholdOf(id[n]) }
	// Jonas and Mia are not married: each stays in their parents' household
	if h := hh("Henrik"); h.Surname != "Lindholm" || h.Head != id["Henrik"] || h != hh("Margarete") || h != hh("Ida") || h != hh("Jonas") || len(h.Members) != 4 {
		t.Errorf("Henrik + Margarete + Jonas + Ida: %+v", h)
	}
	if h := hh("Sabine"); h.Surname != "Müller" || h.Head != id["Bernd"] || h != hh("Tobias") || h != hh("Mia") {
		t.Errorf("Bernd: %+v", h)
	}
	// separated parents: Frank and Ursula each head their own household; the daughter goes with her father
	if hm, hg := hh("Frank"), hh("Ursula"); hm == hg || hm.Surname != "Brenner" || hg.Surname != "Hartmann" || hh("Emma") != hm {
		t.Errorf("Frank %+v, Ursula %+v, Emma %+v", hm, hg, hh("Emma"))
	}
	if n := len(g.Households()); n != 4 {
		t.Errorf("households: %d", n)
	}
}

// Only marriage makes a common household: unmarried partners and parents keep their own (or their parents').
func TestHouseholdsOnlyMarried(t *testing.T) {
	f := newFixture()
	f.person("Henrik", "m", 1942, false)
	f.person("Margarete", "f", 1944, false)
	f.person("Ida", "f", 1982, false)
	f.person("Ben", "m", 1985, false)
	f.parents("Ida", "Henrik", "Margarete")
	f.rel(RelPartner, "Ida", "Ben") // not married
	for i := range f.persons {
		f.persons[i].Surname = map[string]string{"Henrik": "Lindholm", "Margarete": "Kurz", "Ida": "Lindholm", "Ben": "Lang"}[f.persons[i].GivenName]
	}
	g := New(f.persons, f.rels)
	id := f.ids
	if g.HouseholdOf(id["Margarete"]) == g.HouseholdOf(id["Henrik"]) {
		t.Error("unmarried parents keep separate households")
	}
	if g.HouseholdOf(id["Ida"]) != g.HouseholdOf(id["Henrik"]) {
		t.Error("the daughter goes with the parent whose surname she carries")
	}
	if h := g.HouseholdOf(id["Ben"]); h == g.HouseholdOf(id["Ida"]) || h.Surname != "Lang" {
		t.Errorf("unmarried partner keeps his own: %+v", h)
	}
}
