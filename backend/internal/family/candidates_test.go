package family

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func date(y, m, d int) *time.Time {
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return &t
}

// datedFixture: persons with exact birth/death dates for the plausibility rules.
func datedFixture() *fixture {
	f := newFixture()
	add := func(name, gender string, birth, death *time.Time) {
		id := uuid.New()
		f.ids[name] = id
		f.persons = append(f.persons, Person{ID: id, Kind: KindPerson, GivenName: name, Gender: gender, Birth: PDateOf(birth), Death: PDateOf(death)})
	}
	add("Opa", "m", date(1920, 1, 1), date(1979, 6, 1))   // died 8 months before Kind's birth
	add("Uropa", "m", date(1890, 1, 1), date(1950, 1, 1)) // died long before
	add("Oma", "f", date(1925, 1, 1), date(1980, 1, 1))   // died a month before Kind's birth
	add("Mama", "f", date(1950, 1, 1), nil)
	add("Papa", "m", date(1948, 1, 1), nil)
	add("Kind", "m", date(1980, 2, 1), nil)
	add("Jung", "f", date(1975, 1, 1), nil) // only 5 years older than Kind
	add("Nodate", "f", nil, nil)
	add("Spaet", "f", date(1970, 1, 1), nil) // born after Uropa's death, 10 years before Kind
	add("Teen", "m", date(1965, 1, 1), nil)  // 14 when Oma's husband... see partner cases
	add("Sib", "f", date(1982, 1, 1), nil)
	add("Old", "m", date(1900, 1, 1), date(1960, 1, 1))
	f.pet("Rex", "Hund")
	f.parents("Sib", "Mama")
	return f
}

func vcode(g *Graph, r Relation, opts ValidateOpts) string {
	err := g.Check(Normalize(r), opts)
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Code
	}
	return ""
}

func TestPlausibilityRules(t *testing.T) {
	f := datedFixture()
	g := New(f.persons, f.rels)
	id := f.ids
	female := func(p string) ValidateOpts { return ValidateOpts{RoleOf: id[p], Role: GenderFemale} }
	male := func(p string) ValidateOpts { return ValidateOpts{RoleOf: id[p], Role: GenderMale} }
	cases := []struct {
		name string
		r    Relation
		opts ValidateOpts
		want string
	}{
		{"father died 8 months before birth ok", Relation{Kind: RelParent, A: id["Opa"], B: id["Kind"]}, male("Opa"), ""},
		{"father died decades before", Relation{Kind: RelParent, A: id["Uropa"], B: id["Kind"]}, male("Uropa"), ErrParentDied},
		{"mother died before birth", Relation{Kind: RelParent, A: id["Oma"], B: id["Kind"]}, female("Oma"), ErrImplausibleAge},
		{"parent too young (5 years)", Relation{Kind: RelParent, A: id["Jung"], B: id["Kind"]}, female("Jung"), ErrParentTooYoung},
		{"parent without dates ok", Relation{Kind: RelParent, A: id["Nodate"], B: id["Kind"]}, female("Nodate"), ""},
		{"mother role but male", Relation{Kind: RelParent, A: id["Papa"], B: id["Kind"]}, female("Papa"), ErrGenderMismatch},
		{"second mother", Relation{Kind: RelParent, A: id["Nodate"], B: id["Sib"]}, female("Nodate"), ErrMotherExists},
		{"second mother via gender", Relation{Kind: RelParent, A: id["Nodate"], B: id["Sib"]}, ValidateOpts{}, ErrMotherExists},
		{"father ok", Relation{Kind: RelParent, A: id["Papa"], B: id["Sib"]}, male("Papa"), ""},
		{"parent is sibling", Relation{Kind: RelParent, A: id["Sib"], B: id["Mama"]}, ValidateOpts{}, ErrCycle},
		{"partner born after death", Relation{Kind: RelPartner, A: id["Spaet"], B: id["Uropa"]}, ValidateOpts{}, ErrDisjointLives},
		{"partner minor at death", Relation{Kind: RelPartner, A: id["Old"], B: id["Teen"]}, ValidateOpts{}, ErrDisjointLives},
		{"partner ok", Relation{Kind: RelPartner, A: id["Papa"], B: id["Mama"]}, ValidateOpts{}, ""},
		{"partner with child", Relation{Kind: RelPartner, A: id["Mama"], B: id["Sib"]}, ValidateOpts{}, ErrCloseKin},
		{"sibling gap", Relation{Kind: RelSibling, A: id["Old"], B: id["Kind"]}, ValidateOpts{}, ErrImplausibleAge},
		{"sibling expands to parent edge", Relation{Kind: RelSibling, A: id["Kind"], B: id["Sib"]}, ValidateOpts{}, ""},
		{"sibling expands: mother younger", Relation{Kind: RelSibling, A: id["Old"], B: id["Sib"]}, ValidateOpts{}, ErrParentTooYoung},
		{"godparent younger", Relation{Kind: RelGodparent, A: id["Jung"], B: id["Kind"]}, ValidateOpts{}, ErrImplausibleAge},
		{"godparent dead at birth", Relation{Kind: RelGodparent, A: id["Uropa"], B: id["Kind"]}, ValidateOpts{}, ErrImplausibleAge},
		{"godparent ok", Relation{Kind: RelGodparent, A: id["Mama"], B: id["Kind"]}, ValidateOpts{}, ""},
		{"friend disjoint", Relation{Kind: RelFriend, A: id["Spaet"], B: id["Uropa"]}, ValidateOpts{}, ErrDisjointLives},
		{"colleague ok", Relation{Kind: RelColleague, A: id["Old"], B: id["Opa"]}, ValidateOpts{}, ""},
		{"owner of person", Relation{Kind: RelOwner, A: id["Rex"], B: id["Kind"]}, ValidateOpts{}, ErrInvalidKind},
	}
	for _, c := range cases {
		if got := vcode(g, c.r, c.opts); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	// soft rules can be forced, hard ones can't (incl. the birth-range rules)
	if got := vcode(g, Relation{Kind: RelParent, A: id["Oma"], B: id["Kind"]}, ValidateOpts{Force: true}); got != "" {
		t.Errorf("force soft: %q", got)
	}
	for _, n := range []string{"Uropa", "Jung"} {
		if got := vcode(g, Relation{Kind: RelParent, A: id[n], B: id["Kind"]}, ValidateOpts{Force: true}); got == "" {
			t.Errorf("force hard %s: allowed", n)
		}
	}
	if got := vcode(g, Relation{Kind: RelPartner, A: id["Mama"], B: id["Sib"]}, ValidateOpts{Force: true}); got != ErrCloseKin {
		t.Errorf("force hard: %q", got)
	}
}

func TestCandidates(t *testing.T) {
	f := datedFixture()
	g := New(f.persons, f.rels)
	id := f.ids
	// "<candidate> is the mother of Kind"
	blocked := g.Candidates(id["Kind"], func(c uuid.UUID) (Relation, ValidateOpts, bool) {
		return Normalize(Relation{Kind: RelParent, A: c, B: id["Kind"]}), ValidateOpts{RoleOf: c, Role: GenderFemale}, true
	})
	got := map[uuid.UUID]Blocked{}
	for _, b := range blocked {
		got[b.ID] = b
	}
	for _, n := range []string{"Oma", "Jung", "Sib", "Spaet", "Papa"} {
		if _, ok := got[id[n]]; !ok {
			t.Errorf("%s should be blocked", n)
		}
	}
	for _, n := range []string{"Mama", "Nodate"} {
		if b, ok := got[id[n]]; ok {
			t.Errorf("%s should be allowed, got %+v", n, b)
		}
	}
	if b := got[id["Rex"]]; b.Code != ErrPetRelation || b.Soft {
		t.Errorf("pet: %+v", b)
	}
	if b := got[id["Jung"]]; b.Code != ErrParentTooYoung || b.Soft {
		t.Errorf("Jung: %+v", b)
	}
	// Sib (born 1982) is younger than Kind: hard
	if b := got[id["Sib"]]; b.Code != ErrParentTooYoung || b.Soft {
		t.Errorf("Sib: %+v", b)
	}
	// once Kind has a mother, every other woman is blocked with mother_exists
	f.parents("Kind", "Mama")
	g = New(f.persons, f.rels)
	blocked = g.Candidates(id["Kind"], func(c uuid.UUID) (Relation, ValidateOpts, bool) {
		return Normalize(Relation{Kind: RelParent, A: c, B: id["Kind"]}), ValidateOpts{RoleOf: c, Role: GenderFemale}, true
	})
	found := false
	for _, b := range blocked {
		if b.ID == id["Nodate"] {
			found = b.Code == ErrMotherExists
		}
		if b.ID == id["Mama"] && b.Code != ErrRelationExists {
			t.Errorf("Mama: %+v", b)
		}
	}
	if !found {
		t.Error("Nodate should be blocked with mother_exists")
	}
}
