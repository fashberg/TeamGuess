package game

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/store"
)

// highlightedFact: the value of the reveal field a highlight key points at ("" = the card wouldn't show it).
func highlightedFact(rv *store.Reveal) string {
	switch rv.Highlight {
	case "name":
		return rv.Name
	case "department":
		return rv.Department
	case "title":
		return rv.Title
	case "since":
		return rv.Since
	case "code":
		return rv.Code
	case "manager":
		return rv.Manager
	case "relation":
		return rv.Relation
	case "born":
		return rv.Born
	case "age":
		if rv.Age != nil {
			return "age"
		}
	case "died":
		return rv.Died
	case "residence":
		return rv.Residence
	case "profession":
		return rv.Profession
	case "maiden":
		return rv.MaidenName
	case "middle":
		return rv.MiddleName
	case "nickname":
		return rv.Nickname
	case "givenName":
		return rv.GivenName
	case "partner":
		return rv.Partner
	case "species":
		return rv.Species
	case "generation":
		return rv.Generation
	case "household":
		return rv.Household
	}
	return ""
}

// Every question type tells the result sheet which fact it asked about, and the card really carries that fact –
// so the correct answer is always visible (count questions show the proof list instead).
func TestRevealHighlightsAskedFact(t *testing.T) {
	for _, tp := range append(append([]Template{}, Templates...), FamilyTemplates...) {
		if _, ok := templateHighlight[tp.Key]; !ok && !strings.HasPrefix(tp.Key, "fam_count_") {
			t.Errorf("%s: no highlight defined", tp.Key)
		}
	}
	f := newFamFix()
	d := f.dir()
	player := f.users["sabine"]
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range FamilyTemplates {
		tp := &FamilyTemplates[i]
		for _, s := range subjectsFor(d, tp) {
			g := genFor(d, tp, s.ID, player, rng)
			if g == nil {
				continue
			}
			if want := templateHighlight[tp.Key]; g.Reveal.Highlight != want {
				t.Fatalf("%s: highlight %q, want %q", tp.Key, g.Reveal.Highlight, want)
			}
			if g.Reveal.Highlight != "" && highlightedFact(g.Reveal) == "" {
				t.Fatalf("%s (%s): highlighted fact %q missing on the card: %+v", tp.Key, s.Name, g.Reveal.Highlight, g.Reveal)
			}
			if strings.HasPrefix(tp.Key, "fam_count_") && len(g.Reveal.People) == 0 {
				t.Fatalf("%s: count question without proof list", tp.Key)
			}
		}
	}
	entries, cplayer := testDirectory(60)
	cd := NewDirectory(entries)
	for i := range Templates {
		tp := &Templates[i]
		for _, s := range cd.Users {
			g, ok := Generate(cd, tp, s, cplayer, 5, GenOpts{Level: 20, Shortcodes: true}, rng)
			if !ok {
				continue
			}
			if g.Reveal.Highlight != templateHighlight[tp.Key] || highlightedFact(g.Reveal) == "" {
				t.Fatalf("%s: highlight %q, fact %q", tp.Key, g.Reveal.Highlight, highlightedFact(g.Reveal))
			}
			break
		}
	}
}

// Facts that are not on the regular family card come with the question: middle name, generation, the asked
// wedding (church date, not the civil one) and the years married; godparents are named as such.
func TestFamilyRevealCarriesAnswer(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	player := f.users["bernd"]
	rng := rand.New(rand.NewPCG(5, 6))
	gen := func(key, subject string) *Generated {
		t.Helper()
		g := genFor(d, famTemplate(t, key), f.id(subject), player, rng)
		if g == nil {
			t.Fatalf("%s: no question for %s", key, subject)
		}
		return g
	}
	correct := func(g *Generated) string { return g.Options[g.Correct].De }

	if g := gen("fam_middle_name", "klaus"); g.Reveal.MiddleName != "Peter" || correct(g) != "Peter" {
		t.Errorf("middle name: reveal %q, answer %q", g.Reveal.MiddleName, correct(g))
	}
	if g := gen("fam_generation", "klaus"); g.Reveal.Generation == "" || g.Reveal.Generation != correct(g) || g.Reveal.GenerationEn == "" {
		t.Errorf("generation: reveal %q, answer %q", g.Reveal.Generation, correct(g))
	}
	// Renate & Dieter: civil 1983, church 1984 – the church question must not show the civil year
	if g := gen("fam_wedding_year_church", "renate"); g.Reveal.Partner != "⚭ Dieter Krause, 1984" || g.Reveal.Wedding != "church" || correct(g) != "1984" {
		t.Errorf("church wedding: partner %q (%s), answer %q", g.Reveal.Partner, g.Reveal.Wedding, correct(g))
	}
	if g := gen("fam_wedding_year_civil", "renate"); g.Reveal.Partner != "⚭ Dieter Krause, 1983" || g.Reveal.Wedding != "civil" {
		t.Errorf("civil wedding: partner %q (%s)", g.Reveal.Partner, g.Reveal.Wedding)
	}
	// Monika: former marriage to Jürgen (civil 1974) – the card names the asked partner, not the current one
	for i := 0; i < 20; i++ {
		if g := gen("fam_wedding_year_civil", "monika"); strings.Contains(g.TextDe, "Jürgen") && g.Reveal.Partner != "⚭ Jürgen Vogt, 1974" {
			t.Fatalf("former marriage: partner %q", g.Reveal.Partner)
		}
	}
	if g := gen("fam_married_years", "thomas"); g.Reveal.MarriedYears == 0 || correct(g) == "" || g.Reveal.Partner != "⚭ Julia Hoffmann, 2012" {
		t.Errorf("married years: %d / %q / %q", g.Reveal.MarriedYears, correct(g), g.Reveal.Partner)
	} else if strings.TrimSpace(correct(g)) != strconv.Itoa(g.Reveal.MarriedYears) {
		t.Errorf("married years: card %d, answer %q", g.Reveal.MarriedYears, correct(g))
	}
	// Renate & Dieter: civil 1983, church 1984 → two questions, marked "(standesamtlich)" / "(kirchlich)"
	if g := gen("fam_married_years", "renate"); !strings.Contains(g.TextDe, "verheiratet (standesamtlich)?") ||
		!strings.Contains(g.TextEn, "(civil wedding)?") || g.Reveal.Partner != "⚭ Dieter Krause, 1983" {
		t.Errorf("married years civil: %q / %q / %q", g.TextDe, g.TextEn, g.Reveal.Partner)
	}
	if g := gen("fam_married_years_church", "renate"); !strings.Contains(g.TextDe, "verheiratet (kirchlich)?") ||
		g.Reveal.Partner != "⚭ Dieter Krause, 1984" || strings.TrimSpace(correct(g)) != strconv.Itoa(g.Reveal.MarriedYears) {
		t.Errorf("married years church: %q / %q / %d vs %q", g.TextDe, g.Reveal.Partner, g.Reveal.MarriedYears, correct(g))
	}
	// Thomas & Julia: one wedding year only → no suffix, no church variant
	if g := gen("fam_married_years", "thomas"); strings.Contains(g.TextDe, "(") {
		t.Errorf("married years without separate weddings: %q", g.TextDe)
	}
	if famTemplate(t, "fam_married_years_church").Eligible(d, d.Get(f.id("thomas"))) {
		t.Error("church variant for a single wedding year")
	}
	// Daniel is Lena's godfather and also related to her: the relation names the godparenthood first
	g := gen("fam_godparent_of", "lena")
	if !strings.HasPrefix(g.Reveal.Relation, "Patenonkel") || !strings.Contains(g.Reveal.RelationEn, "godfather") {
		t.Errorf("godparent relation: %q / %q", g.Reveal.Relation, g.Reveal.RelationEn)
	}
	if g := gen("fam_godchild_of", "sabine"); !strings.HasPrefix(g.Reveal.Relation, "Patentante") {
		t.Errorf("godchild relation: %q", g.Reveal.Relation)
	}
	// social edge + kinship: the asked edge comes first
	if g := gen("fam_friend_of", "sabine"); !strings.HasPrefix(g.Reveal.Relation, "Freundin") {
		t.Errorf("friend relation: %q", g.Reveal.Relation)
	}
}

// Civil and church wedding in different years (Renate & Dieter: 1983 / 1984): from level 12 a question asks for
// both years; the answer names them in that order, distractors are other pairs (e.g. swapped), never below level 12.
func TestFamilyWeddingYearsBoth(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	player := f.users["bernd"]
	tp := famTemplate(t, "fam_wedding_years_both")
	g := genFor(d, tp, f.id("renate"), player, rand.New(rand.NewPCG(7, 8)))
	if g == nil {
		t.Fatal("no question for renate")
	}
	if got := g.Options[g.Correct].De; got != "1983 / 1984" {
		t.Errorf("answer %q, want 1983 / 1984", got)
	}
	if g.Reveal.Partner != "⚭ Dieter Krause, 1983 / 1984" || g.Reveal.Wedding != "both" {
		t.Errorf("reveal partner %q (%s)", g.Reveal.Partner, g.Reveal.Wedding)
	}
	seen := map[string]bool{}
	for _, o := range g.Options {
		if seen[o.De] {
			t.Errorf("duplicate option %q", o.De)
		}
		seen[o.De] = true
	}
	if len(g.Options) != 4 {
		t.Errorf("%d options", len(g.Options))
	}
	if _, ok := Generate(d, tp, d.Get(f.id("renate")), player, Tier(11), GenOpts{Level: 11}, rand.New(rand.NewPCG(1, 2))); ok {
		t.Error("generated below level 12")
	}
	// no question for couples whose weddings fall in the same year (or with only one date)
	if g := genFor(d, tp, f.id("klaus"), player, rand.New(rand.NewPCG(3, 4))); g != nil {
		t.Errorf("unexpected question for klaus: %s", g.TextDe)
	}
}

// From level 12 the church-year question offers the civil year as a trap (and vice versa); below it does not have to.
func TestFamilyWeddingTrap(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	player := f.users["bernd"]
	has := func(g *Generated, s string) bool {
		for i, o := range g.Options {
			if i != g.Correct && o.De == s {
				return true
			}
		}
		return false
	}
	for i := 0; i < 20; i++ {
		rng := rand.New(rand.NewPCG(uint64(i), 9))
		gen := func(key string) *Generated {
			g, ok := Generate(d, famTemplate(t, key), d.Get(f.id("renate")), player, Tier(WeddingTrapLevel), GenOpts{Level: WeddingTrapLevel}, rng)
			if !ok {
				t.Fatalf("%s: no question", key)
			}
			return g
		}
		if g := gen("fam_wedding_year_church"); g.Options[g.Correct].De != "1984" || !has(g, "1983") {
			t.Fatalf("church question without civil trap: %+v", g.Options)
		}
		if g := gen("fam_wedding_year_civil"); g.Options[g.Correct].De != "1983" || !has(g, "1984") {
			t.Fatalf("civil question without church trap: %+v", g.Options)
		}
	}
}

// "Who is X's manager?": the card shows X (the person asked about), the manager is the highlighted answer.
func TestManagerRevealShowsSubject(t *testing.T) {
	entries, player := testDirectory(60)
	d := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(5, 6))
	var tp *Template
	for i := range Templates {
		if Templates[i].Key == "manager_of" {
			tp = &Templates[i]
		}
	}
	n := 0
	for _, s := range d.Users {
		if !tp.Eligible(d, s) {
			continue
		}
		g, ok := Generate(d, tp, s, player, 5, GenOpts{Level: 20}, rng)
		if !ok {
			continue
		}
		mgr := d.byID[*s.ManagerID]
		rv := g.Reveal
		if rv.UserID == nil || *rv.UserID != s.ID || rv.Name != s.Name {
			t.Fatalf("card shows %q, want the subject %q", rv.Name, s.Name)
		}
		if rv.Manager != mgr.Name || rv.ManagerID == nil || *rv.ManagerID != mgr.ID || rv.ManagerImage != photo(mgr) {
			t.Fatalf("manager on the card: %q/%v, want %q", rv.Manager, rv.ManagerID, mgr.Name)
		}
		if g.Options[g.Correct].De != mgr.Name {
			t.Fatalf("correct option %q, want %q", g.Options[g.Correct].De, mgr.Name)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no manager question generated")
	}
}
