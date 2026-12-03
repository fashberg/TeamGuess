package game

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// householdAnswer: the correct option's German label.
func householdAnswer(g *Generated) string { return g.Options[g.Correct].De }

// TestFamilyHouseholdQuestion: "Zu welcher Familie gehört …?" – the label adds the head's given name when the surname
// repeats ("Familie Brandt (Anja)"), distinct options, the given name + photo when a unique surname gives it away,
// no names of invisible heads.
func TestFamilyHouseholdQuestion(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	ht := householdTemplate() // switched off in FamilyTemplates, still kept working
	tp := &ht
	player := f.users["sabine"]
	rng := rand.New(rand.NewPCG(7, 8))
	// demo family: three Brandt households (Werner, Bernd, Anja with Paul), Neumann = Felix alone (no photo)
	for i := 0; i < 30; i++ {
		g := genFor(d, tp, f.id("paul"), player, rng)
		if g == nil {
			t.Fatal("paul: no question")
		}
		checkGenerated(t, d, g, d.PlayerID(player), nil)
		if householdAnswer(g) != "Familie Brandt (Anja)" || g.Options[g.Correct].En != "The Brandt family (Anja)" || g.Image != "" ||
			g.TextDe != "Zu welcher Familie gehört Paul Brandt?" {
			t.Fatalf("paul: %+v", g)
		}
		seen := map[string]bool{}
		for _, o := range g.Options {
			if !strings.HasPrefix(o.De, "Familie ") || seen[o.De] {
				t.Fatalf("paul: bad options %+v", g.Options)
			}
			seen[o.De] = true
		}
		if g.Reveal.Household != "Familie Brandt (Anja)" || g.Reveal.Highlight != "household" {
			t.Fatalf("paul: reveal %+v", g.Reveal)
		}
	}
	if g := genFor(d, tp, f.id("felix"), player, rng); g != nil {
		t.Fatalf("felix (unique surname, no photo): %+v", g)
	}
	f.persons["felix"].PhotoKey = "photos/felix.jpg"
	d = f.dir()
	if g := genFor(d, tp, f.id("felix"), player, rng); g == nil || g.TextDe != "Zu welcher Familie gehört Felix?" ||
		g.TextEn != "Which family does Felix belong to?" || g.Image == "" || householdAnswer(g) != "Familie Neumann" {
		t.Fatalf("felix with photo: %+v", g)
	}
	// Bernd invisible: the ambiguous "Brandt (Bernd)" household has no label (his name must not show up)
	f.persons["bernd"].Excluded = true
	d = f.dir()
	for i := 0; i < 40; i++ {
		g := genFor(d, tp, f.id("paul"), player, rng)
		if g == nil {
			t.Fatal("paul: no question")
		}
		for _, o := range g.Options {
			if strings.Contains(o.De, "Bernd") {
				t.Fatalf("invisible head's name in an option: %+v", g.Options)
			}
		}
	}
	if g := genFor(d, tp, f.id("ute"), player, rng); g != nil {
		t.Fatalf("ute (household without label): %+v", g)
	}
}

// TestFamilyHouseholdQuestionView: under a visibility view only visible persons are subjects and every option
// names a household with a member the viewer sees.
func TestFamilyHouseholdQuestionView(t *testing.T) {
	f := newFamFix()
	full := f.dir()
	g := full.Family()
	ht := householdTemplate() // switched off in FamilyTemplates, still kept working
	tp := &ht
	rng := rand.New(rand.NewPCG(9, 10))
	for _, radius := range []int{1, 2, 3, 4} {
		view := g.NewView(f.id("bernd"), radius, nil)
		d := full.forView(view)
		labels := map[string]bool{} // surnames of the households the viewer sees
		for _, h := range g.Households() {
			for _, m := range h.Members {
				if view.Sees(m) {
					labels[h.Surname] = true
				}
			}
		}
		n := 0
		for _, s := range full.Users {
			q := genFor(d, tp, s.ID, f.users["bernd"], rng)
			if q == nil {
				continue
			}
			n++
			if !view.Sees(s.ID) {
				t.Fatalf("radius %d: invisible subject %s", radius, s.Name)
			}
			for _, o := range q.Options {
				sn, _, _ := strings.Cut(strings.TrimPrefix(o.De, "Familie "), " (")
				if !labels[sn] {
					t.Fatalf("radius %d: option %q names no visible household", radius, o.De)
				}
			}
		}
		t.Logf("radius %d: %d subjects, %d labels", radius, n, len(labels))
		if radius >= 3 && n == 0 {
			t.Errorf("radius %d: never generated", radius)
		}
	}
}
