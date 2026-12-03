package game

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidEggSelection(t *testing.T) {
	// CEO → A, X; A → B, C; B → D, E; X → Y, Z
	ids := map[string]uuid.UUID{}
	for _, n := range []string{"ceo", "a", "x", "b", "c", "d", "e", "y", "z"} {
		ids[n] = uuid.New()
	}
	mgr := map[string]string{"a": "ceo", "x": "ceo", "b": "a", "c": "a", "d": "b", "e": "b", "y": "x", "z": "x"}
	var people []ChartPerson
	for n, id := range ids {
		p := ChartPerson{ID: id}
		if m, ok := mgr[n]; ok {
			mid := ids[m]
			p.ManagerID = &mid
		}
		people = append(people, p)
	}
	sel := func(names ...string) []uuid.UUID {
		out := make([]uuid.UUID, len(names))
		for i, n := range names {
			out[i] = ids[n]
		}
		return out
	}
	for _, c := range []struct {
		name  string
		sel   []uuid.UUID
		want  bool
		wantN int
	}{
		{"one full team", sel("b", "d", "e"), true, 3},
		{"nested teams", sel("a", "b", "c", "d", "e"), true, 5},
		{"whole company", sel("ceo", "a", "x", "b", "c", "d", "e", "y", "z"), true, 9},
		{"duplicates count once", sel("b", "d", "e", "d", "b"), true, 3},
		{"two unrelated teams", sel("b", "d", "e", "x", "y", "z"), false, 6},
		{"lead + some reports", sel("a", "b"), false, 2},
		{"lead + some reports (3)", sel("ceo", "a", "b"), false, 3},
		{"reports without lead", sel("d", "e", "c"), false, 3},
		{"team plus a stray grandchild", sel("a", "b", "c", "d"), false, 4},
		{"too few", sel("x", "y"), false, 2},
		{"unknown id", append(sel("b", "d", "e"), uuid.New()), false, 0},
		{"empty", nil, false, 0},
	} {
		n, ok := ValidEggSelection(people, c.sel)
		if ok != c.want || n != c.wantN {
			t.Errorf("%s: got (%d, %v), want (%d, %v)", c.name, n, ok, c.wantN, c.want)
		}
	}
}

func TestValidFamilyEggSelection(t *testing.T) {
	// Grandpa+Grandma → Mom, Uncle; Mom+Dad → Kid1, Kid2; Single → S1, S2; Mother+FatherA → H1; Mother+FatherB → H2;
	// Other+OtherWife → O1 (unrelated); Rex is a pet
	ids := map[string]uuid.UUID{}
	id := func(n string) uuid.UUID {
		if _, ok := ids[n]; !ok {
			ids[n] = uuid.New()
		}
		return ids[n]
	}
	parents := map[string][]string{
		"mom": {"grandpa", "grandma"}, "uncle": {"grandpa", "grandma"},
		"kid1": {"mom", "dad"}, "kid2": {"dad", "mom"},
		"s1": {"single"}, "s2": {"single"},
		"h1": {"mother", "fathera"}, "h2": {"mother", "fatherb"},
		"o1": {"other", "otherwife"},
	}
	var persons []FamilyEggPerson
	for _, n := range []string{"grandpa", "grandma", "mom", "uncle", "dad", "kid1", "kid2", "single", "s1", "s2",
		"mother", "fathera", "fatherb", "h1", "h2", "other", "otherwife", "o1"} {
		p := FamilyEggPerson{ID: id(n)}
		for _, q := range parents[n] {
			p.Parents = append(p.Parents, id(q))
		}
		persons = append(persons, p)
	}
	persons = append(persons, FamilyEggPerson{ID: id("rex"), Pet: true})
	// Kid1 married Sam, who has no visible parents (married in, no children) → member of Mom+Dad's family
	persons = append(persons, FamilyEggPerson{ID: id("sam"), Partners: []uuid.UUID{id("kid1")}})
	sel := func(names ...string) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(names))
		for _, n := range names {
			out = append(out, id(n))
		}
		return out
	}
	for _, c := range []struct {
		name  string
		sel   []uuid.UUID
		n     int
		valid bool
	}{
		{"couple + both kids, in-law missing", sel("mom", "dad", "kid1", "kid2"), 4, false},
		{"in-law partner is part of the family", sel("mom", "dad", "kid1", "kid2", "sam"), 5, true},
		{"in-law partner without their partner", sel("mom", "dad", "kid2", "sam"), 4, false},
		{"in-law partner with partner, family incomplete", sel("kid1", "sam", "mom"), 3, false},
		{"duplicates count once", sel("mom", "dad", "kid1", "kid2", "kid2", "sam"), 5, true},
		{"single parent + kids", sel("single", "s1", "s2"), 3, true},
		{"couple + one of two kids", sel("mom", "dad", "kid1"), 3, false},
		{"grandparents' family + mom's family", sel("grandpa", "grandma", "mom", "uncle", "dad", "kid1", "kid2", "sam"), 8, true},
		{"strict: grandparents' family without the grandchildren", sel("grandpa", "grandma", "mom", "uncle"), 4, false},
		{"grandparents' family without uncle", sel("grandpa", "grandma", "mom", "dad", "kid1", "kid2"), 6, false},
		{"two unrelated families", sel("mom", "dad", "kid1", "kid2", "other", "otherwife", "o1"), 7, false},
		{"two people", sel("single", "s1"), 2, false},
		{"strict: half-sibling family A without the mother's other child", sel("mother", "fathera", "h1"), 3, false},
		{"both half-sibling families (connected via mother)", sel("mother", "fathera", "h1", "fatherb", "h2"), 5, true},
		{"mother + both half-siblings only", sel("mother", "h1", "h2"), 3, false},
		{"pet in selection", sel("single", "s1", "s2", "rex"), 0, false},
		{"unknown id", append(sel("single", "s1", "s2"), uuid.New()), 0, false},
	} {
		n, ok := ValidFamilyEggSelection(persons, c.sel)
		if n != c.n || ok != c.valid {
			t.Errorf("%s: got (%d, %v), want (%d, %v)", c.name, n, ok, c.n, c.valid)
		}
	}
}

// A partner without visible parents who has children is no in-law: they are covered only by their own family.
// Grandpa+Grandma → Mia, Lukas, Paul; Mia+Jonas (no parents) → Greta, Felix; Paul+Sophie (no parents) → Ruby, Lily.
func TestValidFamilyEggSelectionParentIsNoInLaw(t *testing.T) {
	ids := map[string]uuid.UUID{}
	id := func(n string) uuid.UUID {
		if _, ok := ids[n]; !ok {
			ids[n] = uuid.New()
		}
		return ids[n]
	}
	parents := map[string][]string{
		"mia": {"grandpa", "grandma"}, "lukas": {"grandpa", "grandma"}, "paul": {"grandpa", "grandma"},
		"greta": {"mia", "jonas"}, "felix": {"mia", "jonas"}, "ruby": {"paul", "sophie"}, "lily": {"paul", "sophie"},
	}
	partners := map[string][]string{"grandpa": {"grandma"}, "grandma": {"grandpa"}, "mia": {"jonas"}, "jonas": {"mia"}, "paul": {"sophie"}, "sophie": {"paul"}}
	var persons []FamilyEggPerson
	for _, n := range []string{"grandpa", "grandma", "mia", "lukas", "paul", "jonas", "greta", "felix", "sophie", "ruby", "lily"} {
		p := FamilyEggPerson{ID: id(n)}
		for _, q := range parents[n] {
			p.Parents = append(p.Parents, id(q))
		}
		for _, q := range partners[n] {
			p.Partners = append(p.Partners, id(q))
		}
		persons = append(persons, p)
	}
	sel := func(names ...string) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(names))
		for _, n := range names {
			out = append(out, id(n))
		}
		return out
	}
	if _, ok := ValidFamilyEggSelection(persons, sel("grandpa", "grandma", "mia", "lukas", "paul", "sophie", "ruby", "lily", "jonas")); ok {
		t.Error("Jonas without his children must not win")
	}
	if n, ok := ValidFamilyEggSelection(persons, sel("grandpa", "grandma", "mia", "lukas", "paul", "sophie", "ruby", "lily", "jonas", "greta", "felix")); !ok || n != 11 {
		t.Errorf("all three families: got (%d, %v)", n, ok)
	}
	if _, ok := ValidFamilyEggSelection(persons, sel("grandpa", "grandma", "mia", "lukas", "paul")); ok {
		t.Error("strict: the grandparents' family without the grandchildren")
	}
	if n, ok := ValidFamilyEggSelection(persons, sel("mia", "jonas", "greta", "felix")); !ok || n != 4 {
		t.Errorf("Mia's family alone (the bottom generation): got (%d, %v)", n, ok)
	}
}

// Ex-partners are optional. Grandpa + Exwife (former couple) → Uncle; Grandpa + Grandma → Mom; Exwife + Newman →
// Half (the ex-wife's child from her new relationship); Mom's ex Bob has no family of his own.
func TestValidFamilyEggSelectionExes(t *testing.T) {
	ids := map[string]uuid.UUID{}
	id := func(n string) uuid.UUID {
		if _, ok := ids[n]; !ok {
			ids[n] = uuid.New()
		}
		return ids[n]
	}
	parents := map[string][]string{"uncle": {"grandpa", "exwife"}, "mom": {"grandpa", "grandma"}, "half": {"exwife", "newman"}}
	partners := map[string][]string{"grandpa": {"grandma"}, "grandma": {"grandpa"}, "exwife": {"newman"}, "newman": {"exwife"}}
	exes := map[string][]string{"grandpa": {"exwife"}, "exwife": {"grandpa"}, "mom": {"bob"}, "bob": {"mom"}}
	var persons []FamilyEggPerson
	for _, n := range []string{"grandpa", "grandma", "exwife", "newman", "uncle", "mom", "half", "bob"} {
		p := FamilyEggPerson{ID: id(n)}
		for _, q := range parents[n] {
			p.Parents = append(p.Parents, id(q))
		}
		for _, q := range partners[n] {
			p.Partners = append(p.Partners, id(q))
		}
		for _, q := range exes[n] {
			p.Exes = append(p.Exes, id(q))
		}
		persons = append(persons, p)
	}
	sel := func(names ...string) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(names))
		for _, n := range names {
			out = append(out, id(n))
		}
		return out
	}
	for _, c := range []struct {
		name  string
		sel   []uuid.UUID
		valid bool
	}{
		{"grandpa's line without the ex-wife", sel("grandpa", "grandma", "mom", "uncle"), true},
		{"with the ex-wife (her child with Newman not required)", sel("grandpa", "grandma", "mom", "uncle", "exwife"), true},
		{"with Mom's ex (optional)", sel("grandpa", "grandma", "mom", "uncle", "bob"), true},
		{"strict: without Uncle", sel("grandpa", "grandma", "mom"), false},
		{"strict: the ex-wife's family without her son Uncle", sel("exwife", "newman", "half"), false},
		{"ex-wife's line + Uncle via her (Grandpa optional)", sel("exwife", "newman", "half", "uncle"), true},
		{"Bob without his ex", sel("grandpa", "grandma", "uncle", "bob"), false},
	} {
		if _, ok := ValidFamilyEggSelection(persons, c.sel); ok != c.valid {
			t.Errorf("%s: got %v, want %v", c.name, ok, c.valid)
		}
	}
}

func TestValidEggBoardSelection(t *testing.T) {
	a, b, c, r1 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	three := []ChartPerson{{ID: a}, {ID: b}, {ID: c}, {ID: r1, ManagerID: &a}}
	for _, x := range []struct {
		name   string
		people []ChartPerson
		sel    []uuid.UUID
		want   bool
	}{
		{"all roots", three, []uuid.UUID{c, b, a}, true},
		{"all roots + extra", three, []uuid.UUID{a, b, c, r1}, true},
		{"missing a root", three, []uuid.UUID{a, b, r1}, false},
		{"unknown id", three, []uuid.UUID{a, b, c, uuid.New()}, false},
		{"single root", []ChartPerson{{ID: a}, {ID: r1, ManagerID: &a}}, []uuid.UUID{a, r1}, false},
	} {
		if got := ValidEggBoardSelection(x.people, x.sel); got != x.want {
			t.Errorf("%s: got %v", x.name, got)
		}
	}
}
