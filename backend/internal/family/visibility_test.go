package family

import (
	"testing"

	"github.com/google/uuid"
)

// branches: my parents, me + girlfriend (current partner), her parents, her aunt and the aunt's daughter (her cousin).
func branches() *fixture {
	f := newFixture()
	for _, n := range []string{"MyDad", "MyMom", "Me", "Her", "HerDad", "HerMom", "Aunt", "Cousin", "Islander"} {
		f.person(n, "x", 0, false)
	}
	f.parents("Me", "MyDad", "MyMom")
	f.rel(RelPartner, "Me", "Her")
	f.parents("Her", "HerDad", "HerMom")
	f.person("Grandpa", "m", 0, false)
	f.parents("HerDad", "Grandpa")
	f.parents("Aunt", "Grandpa")
	f.parents("Cousin", "Aunt")
	f.pet("Rex", "dog")
	f.rel(RelOwner, "MyDad", "Rex")
	return f
}

func TestVisibleFromKinshipStopsAtSecondMarriage(t *testing.T) {
	f := branches()
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["Cousin"], MaxVisibilityRadius, MetricKinship, nil)
	if !vis[id["Her"]] || dist[id["Her"]] != 4 {
		t.Fatalf("cousin must see her cousin at 4 steps, got %v %d", vis[id["Her"]], dist[id["Her"]])
	}
	if !vis[id["Me"]] {
		t.Error("cousin must see her cousin's partner")
	}
	for _, n := range []string{"MyDad", "MyMom", "Rex", "Islander"} {
		if vis[id[n]] {
			t.Errorf("cousin must not see %s (in-laws of in-laws / unconnected)", n)
		}
	}
	// hops: a big radius jumps across both marriages
	vis, dist = g.VisibleFrom(id["Cousin"], 6, MetricHops, nil)
	if !vis[id["MyDad"]] || dist[id["MyDad"]] != 6 || !vis[id["Rex"]] {
		t.Errorf("hops 6 must reach MyDad (and his dog), got %v %d", vis[id["MyDad"]], dist[id["MyDad"]])
	}
	if vis, _ = g.VisibleFrom(id["Cousin"], 5, MetricHops, nil); vis[id["MyDad"]] {
		t.Error("hops 5 must not reach MyDad")
	}
}

func TestVisibleFromRadiusAnchorsPets(t *testing.T) {
	f := branches()
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["Me"], 1, MetricKinship, map[uuid.UUID]bool{id["Islander"]: true})
	for _, n := range []string{"Me", "MyDad", "MyMom", "Her", "Islander", "Rex"} {
		if !vis[id[n]] {
			t.Errorf("radius 1: %s must be visible", n)
		}
	}
	if vis[id["HerDad"]] {
		t.Error("radius 1: partner's parent (2 steps) must be hidden")
	}
	if _, ok := dist[id["Islander"]]; ok {
		t.Error("anchored person without path must have no distance")
	}
	if dist[id["Me"]] != 0 {
		t.Errorf("self must have distance 0, got %d", dist[id["Me"]])
	}
	if dist[id["Rex"]] != 1 {
		t.Errorf("dad's dog: owner's distance 1, got %d", dist[id["Rex"]])
	}
	if vis, _ := g.VisibleFrom(id["Me"], 0, MetricKinship, nil); len(vis) != 1 {
		t.Errorf("radius 0 sees only oneself, got %d", len(vis))
	}
}

// The cousin's ex-husband is visible because he is the father of her children (counts like her partner); an
// ex-partner without common children is not.
func TestVisibleFromCoParents(t *testing.T) {
	f := branches()
	f.person("ExWithKid", "m", 0, false)
	f.person("CousinKid", "x", 0, false)
	f.person("ExNoKid", "m", 0, false)
	f.rel(RelPartner, "Cousin", "ExWithKid", former)
	f.rel(RelPartner, "Cousin", "ExNoKid", former)
	f.parents("CousinKid", "Cousin", "ExWithKid")
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["Her"], 6, MetricKinship, nil)
	// the ex with a common child counts like the cousin's partner (cousin + 1)
	if !vis[id["CousinKid"]] || !vis[id["ExWithKid"]] || dist[id["ExWithKid"]] != dist[id["Cousin"]]+1 {
		t.Errorf("co-parent: kid %v (%d), ex %v (%d)", vis[id["CousinKid"]], dist[id["CousinKid"]], vis[id["ExWithKid"]], dist[id["ExWithKid"]])
	}
	if vis[id["ExNoKid"]] {
		t.Error("ex-partner without common children must stay invisible")
	}
	if vis, _ := g.VisibleFrom(id["Her"], dist[id["Cousin"]], MetricKinship, nil); vis[id["ExWithKid"]] {
		t.Error("the ex counts one step more than the cousin")
	}
}

// The husband of my partner's sister is visible (two partner edges: no kinship label, but family).
func TestVisibleFromInLawPartners(t *testing.T) {
	f := branches()
	f.person("HerSister", "f", 0, false)
	f.person("SisterHusband", "m", 0, false)
	f.person("SisterExNoKid", "m", 0, false)
	f.parents("HerSister", "HerDad", "HerMom")
	f.rel(RelPartner, "HerSister", "SisterHusband", married)
	f.rel(RelPartner, "HerSister", "SisterExNoKid", former)
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["Me"], 4, MetricKinship, nil)
	if !vis[id["SisterHusband"]] || dist[id["SisterHusband"]] != dist[id["HerSister"]]+1 {
		t.Errorf("sister-in-law's husband: %v (%d, sister %d)", vis[id["SisterHusband"]], dist[id["SisterHusband"]], dist[id["HerSister"]])
	}
	if vis[id["SisterExNoKid"]] {
		t.Error("former partner without children stays invisible")
	}
	// and the other way round
	if vis, _ := g.VisibleFrom(id["SisterHusband"], 4, MetricKinship, nil); !vis[id["Me"]] {
		t.Error("the sister's husband sees me as well")
	}
	if vis, _ := g.VisibleFrom(id["Me"], 3, MetricKinship, nil); vis[id["SisterHusband"]] {
		t.Error("one step more than the sister-in-law (3)")
	}
}

// The child of my partner's first cousin is 6 steps away (beyond the affinal kinship limit of 5) and visible with
// radius 6 – and sees me the same way.
func TestVisibleFromPartnersCousinsChild(t *testing.T) {
	f := branches()
	f.person("CousinChild", "x", 0, false)
	f.parents("CousinChild", "Cousin")
	g := New(f.persons, f.rels)
	id := f.ids
	if _, ok := g.Kinship(id["Me"], id["CousinChild"]); ok {
		t.Fatal("precondition: no kinship label (affinal limit)")
	}
	vis, dist := g.VisibleFrom(id["Me"], 6, MetricKinship, nil)
	if !vis[id["CousinChild"]] || dist[id["CousinChild"]] != 6 {
		t.Errorf("partner's cousin's child: %v %d", vis[id["CousinChild"]], dist[id["CousinChild"]])
	}
	if vis, _ := g.VisibleFrom(id["Me"], 5, MetricKinship, nil); vis[id["CousinChild"]] {
		t.Error("radius 5 must not reach it")
	}
	if vis, _ := g.VisibleFrom(id["CousinChild"], 6, MetricKinship, nil); !vis[id["Me"]] {
		t.Error("the cousin's child sees me (partner of a blood relative 5 steps away)")
	}
	// in-laws of in-laws stay invisible: my parents for the cousin's child
	if vis, _ := g.VisibleFrom(id["CousinChild"], 10, MetricKinship, nil); vis[id["MyDad"]] {
		t.Error("in-laws of in-laws must stay invisible")
	}
}

// The other parent of my partner's half-sister (her father's ex) is visible: parent of a blood relative of my partner.
func TestVisibleFromPartnersHalfSiblingParent(t *testing.T) {
	f := branches()
	f.person("DadsEx", "f", 0, false)
	f.person("HalfSister", "f", 0, false)
	f.rel(RelPartner, "HerDad", "DadsEx", former)
	f.parents("HalfSister", "HerDad", "DadsEx")
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["Me"], 4, MetricKinship, nil)
	// the father's ex with a common child counts like his partner (father-in-law + 1)
	if !vis[id["HalfSister"]] || !vis[id["DadsEx"]] || dist[id["DadsEx"]] != dist[id["HerDad"]]+1 {
		t.Errorf("half-sister %v (%d), her mother %v (%d)", vis[id["HalfSister"]], dist[id["HalfSister"]], vis[id["DadsEx"]], dist[id["DadsEx"]])
	}
}

// My partner's brother sees my mother (sister's partner's parent: close on both sides); my partner's cousin doesn't.
func TestVisibleFromCloseInLawFamily(t *testing.T) {
	f := branches()
	f.person("HerBrother", "m", 0, false)
	f.parents("HerBrother", "HerDad", "HerMom")
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["HerBrother"], 4, MetricKinship, nil)
	if !vis[id["MyMom"]] || dist[id["MyMom"]] != 4 {
		t.Errorf("brother-in-law → my mother: %v %d", vis[id["MyMom"]], dist[id["MyMom"]])
	}
	if vis, _ := g.VisibleFrom(id["Cousin"], 10, MetricKinship, nil); vis[id["MyMom"]] || vis[id["MyDad"]] {
		t.Error("my partner's cousin must not see my parents")
	}
}

// Beyond the kinship limit (6) the radius still works: a third cousin (4 up, 4 down = 8) appears at radius 8.
func TestVisibleFromBeyondKinshipLimit(t *testing.T) {
	f := newFixture()
	for _, n := range []string{"Root", "A1", "A2", "A3", "Me", "B1", "B2", "B3", "Third"} {
		f.person(n, "x", 0, false)
	}
	f.parents("A1", "Root")
	f.parents("A2", "A1")
	f.parents("A3", "A2")
	f.parents("Me", "A3")
	f.parents("B1", "Root")
	f.parents("B2", "B1")
	f.parents("B3", "B2")
	f.parents("Third", "B3")
	g := New(f.persons, f.rels)
	id := f.ids
	if _, ok := g.Kinship(id["Me"], id["Third"]); ok {
		t.Fatal("precondition: beyond the kinship limit")
	}
	if vis, _ := g.VisibleFrom(id["Me"], 7, MetricKinship, nil); vis[id["Third"]] {
		t.Error("radius 7 must not reach a third cousin")
	}
	vis, dist := g.VisibleFrom(id["Me"], 8, MetricKinship, nil)
	if !vis[id["Third"]] || dist[id["Third"]] != 8 || dist[id["B3"]] != 7 {
		t.Errorf("radius 8: third cousin %v %d, B3 %d", vis[id["Third"]], dist[id["Third"]], dist[id["B3"]])
	}
}

// Close in-law families: my brother's partner's parents at 4 (2+1), her grandparents and siblings only at 7 (2+2+2).
func TestVisibleFromCloseInLawSum(t *testing.T) {
	f := branches()
	f.person("MySister", "f", 0, false)
	f.person("HerBrother", "m", 0, false)
	f.parents("MySister", "MyDad", "MyMom")
	f.parents("HerBrother", "HerDad", "HerMom")
	g := New(f.persons, f.rels)
	id := f.ids
	vis, dist := g.VisibleFrom(id["MySister"], 6, MetricKinship, nil)
	if !vis[id["HerDad"]] || !vis[id["HerMom"]] || dist[id["HerDad"]] != 4 {
		t.Error("my brother's partner's parents (2+1) must be visible at 4")
	}
	if vis[id["Grandpa"]] || vis[id["HerBrother"]] {
		t.Error("my brother's partner's grandfather and siblings (2+2) must stay hidden below 7")
	}
	if vis, dist := g.VisibleFrom(id["MySister"], 7, MetricKinship, nil); !vis[id["HerBrother"]] || dist[id["HerBrother"]] != 7 || vis[id["Grandpa"]] {
		t.Errorf("2+2 at radius 7: %v %d", vis[id["HerBrother"]], dist[id["HerBrother"]])
	}
	if vis, _ := g.VisibleFrom(id["HerBrother"], 7, MetricKinship, nil); !vis[id["MySister"]] {
		t.Error("and the other way round")
	}
	if vis, _ := g.VisibleFrom(id["MyMom"], 10, MetricKinship, nil); !vis[id["HerBrother"]] {
		t.Error("my son's partner's brother (1+2) is visible")
	}
}

// Grandparents/grandchildren never count on either side of a middle partner edge: my partner's grandfather doesn't
// see my father, and my father doesn't see him.
func TestVisibleFromCloseInLawNoGrandparents(t *testing.T) {
	f := branches()
	g := New(f.persons, f.rels)
	id := f.ids
	if vis, _ := g.VisibleFrom(id["Grandpa"], 10, MetricKinship, nil); vis[id["MyDad"]] {
		t.Error("my partner's grandfather must not see my father")
	}
	if vis, _ := g.VisibleFrom(id["MyDad"], 10, MetricKinship, nil); vis[id["Grandpa"]] {
		t.Error("my father must not see my partner's grandfather")
	}
	if vis, _ := g.VisibleFrom(id["MyDad"], 10, MetricKinship, nil); !vis[id["HerDad"]] {
		t.Error("my father sees my partner's father (1+1)")
	}
}

// The father of my half-sister sees me (co-parent rule) – and I'm visible to him too: blood relative of his child.
func TestVisibleFromChildsBloodRelatives(t *testing.T) {
	f := newFixture()
	for _, n := range []string{"Mom", "Joscha", "Mike", "Emma", "Grandma"} {
		f.person(n, "x", 0, false)
	}
	f.parents("Mom", "Grandma")
	f.parents("Joscha", "Mom")
	f.parents("Emma", "Mom", "Mike")
	f.rel(RelPartner, "Mom", "Mike", former)
	g := New(f.persons, f.rels)
	id := f.ids
	f2 := f
	f2.person("Alina", "f", 0, false)
	f2.rel(RelPartner, "Joscha", "Alina")
	g = New(f2.persons, f2.rels)
	vis, dist := g.VisibleFrom(id["Mike"], 5, MetricKinship, nil)
	// the former partner with a common child counts like a partner: her son at 2, his partner at 3
	if !vis[id["Joscha"]] || dist[id["Joscha"]] != 2 || !vis[id["Grandma"]] || dist[id["Grandma"]] != 2 || dist[id["Alina"]] != 3 {
		t.Errorf("Mike: Joscha %v %d, Grandma %v %d, Alina %d", vis[id["Joscha"]], dist[id["Joscha"]], vis[id["Grandma"]], dist[id["Grandma"]], dist[id["Alina"]])
	}
	if vis, dist := g.VisibleFrom(id["Joscha"], 5, MetricKinship, nil); !vis[id["Mike"]] || dist[id["Mike"]] != 2 {
		t.Errorf("Joscha: Mike %v %d", vis[id["Mike"]], dist[id["Mike"]])
	}
}
