package family

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

var completeNow = time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)

// completeFixture: Martina has Anna and Ben with Peter and Carla with Jens (half-siblings); Anna has a son Tim
// (born 2020, a minor); Olga has no birth date and no children.
func completeFixture() *fixture {
	f := newFixture()
	f.person("martina", GenderFemale, 1960, false)
	f.person("peter", GenderMale, 1958, false)
	f.person("jens", GenderMale, 1962, false)
	f.person("anna", GenderFemale, 1985, false)
	f.person("ben", GenderMale, 1988, false)
	f.person("carla", GenderFemale, 1995, false)
	f.person("tim", GenderMale, 2020, false)
	f.person("olga", GenderFemale, 0, false)
	f.parents("anna", "martina", "peter")
	f.parents("ben", "martina", "peter")
	f.parents("carla", "martina", "jens")
	f.parents("tim", "anna")
	return f
}

func (f *fixture) mark(person string, kids ...string) Mark {
	m := Mark{PersonID: f.ids[person], Aspect: AspectChildren, ChildIDs: []uuid.UUID{}}
	for _, k := range kids {
		m.ChildIDs = append(m.ChildIDs, f.ids[k])
	}
	return m
}

func (f *fixture) graphWith(marks ...Mark) *Graph { return NewWithMarks(f.persons, f.rels, marks) }

func TestChildrenCompleteStaleSuperset(t *testing.T) {
	f := completeFixture()
	m := f.ids["martina"]
	if f.graphWith().ChildrenComplete(m, completeNow) {
		t.Fatal("complete without a mark")
	}
	// snapshot misses Carla → stale
	g := f.graphWith(f.mark("martina", "anna", "ben"))
	st := g.ChildrenOf(m, completeNow)
	if st.Complete || !st.Stale || st.Mark == nil {
		t.Fatalf("missing child must make the mark stale: %+v", st)
	}
	// all children → complete
	g = f.graphWith(f.mark("martina", "anna", "ben", "carla"))
	if st := g.ChildrenOf(m, completeNow); !st.Complete || st.Stale || st.Implicit {
		t.Fatalf("all children confirmed: %+v", st)
	}
	// a removed child (snapshot ⊃ current children) doesn't make it stale
	removed := uuid.New()
	mk := f.mark("martina", "anna", "ben", "carla")
	mk.ChildIDs = append(mk.ChildIDs, removed)
	if !f.graphWith(mk).ChildrenComplete(m, completeNow) {
		t.Fatal("superset snapshot must stay complete")
	}
	// empty snapshot = "has no children": complete for Olga, stale once a child is added
	o := f.ids["olga"]
	if !f.graphWith(f.mark("olga")).ChildrenComplete(o, completeNow) {
		t.Fatal("empty snapshot of a childless person must be complete")
	}
	f.person("kid", GenderMale, 2010, false)
	f.parents("kid", "olga")
	if st := f.graphWith(f.mark("olga")).ChildrenOf(o, completeNow); st.Complete || !st.Stale {
		t.Fatalf("new child after an empty snapshot: %+v", st)
	}
}

func TestChildrenCompleteMinors(t *testing.T) {
	f := completeFixture()
	g := f.graphWith()
	if st := g.ChildrenOf(f.ids["tim"], completeNow); !st.Complete || !st.Implicit {
		t.Fatalf("minor must be implicitly complete: %+v", st)
	}
	if st := g.ChildrenOf(f.ids["olga"], completeNow); st.Complete || st.Implicit {
		t.Fatalf("no birth date must never be implicitly complete: %+v", st)
	}
	// 17 vs 18
	f.person("teen", GenderFemale, 0, false)
	b := completeNow.AddDate(-AdultAge, 0, 1) // turns 18 tomorrow
	f.persons[len(f.persons)-1].Birth = PDateOf(&b)
	f.person("adult", GenderFemale, 0, false)
	a := completeNow.AddDate(-AdultAge, 0, 0)
	f.persons[len(f.persons)-1].Birth = PDateOf(&a)
	g = f.graphWith()
	if !g.ChildrenComplete(f.ids["teen"], completeNow) || g.ChildrenComplete(f.ids["adult"], completeNow) {
		t.Fatal("AdultAge threshold")
	}
}

func TestSiblingsCompleteHalfSiblings(t *testing.T) {
	f := completeFixture()
	carla := f.ids["carla"]
	// Carla's siblings are the half-siblings Anna and Ben: Martina's and Jens' children must both be complete
	g := f.graphWith(f.mark("martina", "anna", "ben", "carla"))
	if g.SiblingsComplete(carla, completeNow) {
		t.Fatal("Jens unconfirmed → siblings incomplete")
	}
	g = f.graphWith(f.mark("martina", "anna", "ben", "carla"), f.mark("jens", "carla"))
	if !g.SiblingsComplete(carla, completeNow) {
		t.Fatal("both parents confirmed → siblings complete")
	}
	// Peter: Anna's siblings need Peter too
	if g.SiblingsComplete(f.ids["anna"], completeNow) {
		t.Fatal("Peter unconfirmed → Anna's siblings incomplete")
	}
	// unknown parent: Tim has only Anna → never complete
	g = f.graphWith(f.mark("anna", "tim"))
	if g.SiblingsComplete(f.ids["tim"], completeNow) {
		t.Fatal("one recorded parent → never complete")
	}
}

func TestGrandchildrenAndCousinsComplete(t *testing.T) {
	f := completeFixture()
	m := f.ids["martina"]
	all := []Mark{f.mark("martina", "anna", "ben", "carla"), f.mark("anna", "tim")}
	g := f.graphWith(all...)
	if g.GrandchildrenComplete(m, completeNow) {
		t.Fatal("Ben and Carla (adults) unconfirmed → grandchildren incomplete")
	}
	all = append(all, f.mark("ben"), f.mark("carla"))
	if !f.graphWith(all...).GrandchildrenComplete(m, completeNow) {
		t.Fatal("grandchildren complete")
	}
	// cousins of Tim's would-be child: give Tim's generation a second line – Ben's daughter Lea (cousin of Tim)
	f.person("ute", GenderFemale, 1990, false)
	f.person("lea", GenderFemale, 2018, false)
	f.parents("lea", "ben", "ute")
	f.person("kai", GenderMale, 1984, false)
	f.parents("tim", "kai")
	marks := []Mark{f.mark("martina", "anna", "ben", "carla"), f.mark("peter", "anna", "ben"), f.mark("jens", "carla"),
		f.mark("ben", "lea"), f.mark("anna", "tim")}
	// Kai's parents are unknown → Kai's siblings are never complete → Tim's cousins neither
	if f.graphWith(marks...).CousinsComplete(f.ids["tim"], completeNow) {
		t.Fatal("unknown grandparents on Kai's side → cousins incomplete")
	}
	// Lea: parents Ben (siblings Anna, Carla via Martina+Peter, Jens) and Ute (no parents) → incomplete
	if f.graphWith(marks...).CousinsComplete(f.ids["lea"], completeNow) {
		t.Fatal("Ute's parents unknown → cousins incomplete")
	}
	// give Ute parents with confirmed children
	f.person("uma", GenderFemale, 1960, false)
	f.person("udo", GenderMale, 1960, false)
	f.parents("ute", "uma", "udo")
	marks = append(marks, f.mark("uma", "ute"), f.mark("udo", "ute"))
	g = f.graphWith(marks...)
	if g.CousinsComplete(f.ids["lea"], completeNow) {
		t.Fatal("Carla (aunt) unconfirmed → cousins incomplete")
	}
	g = f.graphWith(append(marks, f.mark("carla"))...)
	if !g.CousinsComplete(f.ids["lea"], completeNow) {
		t.Fatal("cousins complete")
	}
}

// The marks are part of the graph version (directory/famview caches pick changes up) and pets/unknown persons are
// ignored.
func TestMarksInVersion(t *testing.T) {
	f := completeFixture()
	f.pet("bello", "Hund")
	base := f.graphWith().Version()
	v1 := f.graphWith(f.mark("martina", "anna", "ben")).Version()
	v2 := f.graphWith(f.mark("martina", "anna", "ben", "carla")).Version()
	if base == v1 || v1 == v2 {
		t.Fatal("marks must change the version")
	}
	// order of the snapshot doesn't matter
	if f.graphWith(f.mark("martina", "ben", "anna")).Version() != v1 {
		t.Fatal("snapshot order changed the version")
	}
	pet := Mark{PersonID: f.ids["bello"], Aspect: AspectChildren}
	unknown := Mark{PersonID: uuid.New(), Aspect: AspectChildren}
	g := f.graphWith(pet, unknown)
	if g.Version() != base || g.ChildrenMark(f.ids["bello"]) != nil || len(g.Marks()) != 0 {
		t.Fatal("pet/unknown marks must be ignored")
	}
}
