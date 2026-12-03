package game

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func TestKoelnerPhonetik(t *testing.T) {
	if got := koelnerPhonetik("Müller-Lüdenscheidt"); got != "65752682" {
		t.Fatalf("Müller-Lüdenscheidt = %q", got)
	}
	if got := koelnerPhonetik("Wikipedia"); got != "3412" {
		t.Fatalf("Wikipedia = %q", got)
	}
	for _, group := range [][]string{{"Meier", "Meyer", "Maier", "Mayer"}, {"Philipp", "Philip", "Filip"}, {"Schmidt", "Schmitt", "Schmid"}} {
		for _, n := range group[1:] {
			if koelnerPhonetik(n) != koelnerPhonetik(group[0]) {
				t.Errorf("%s (%s) != %s (%s)", n, koelnerPhonetik(n), group[0], koelnerPhonetik(group[0]))
			}
		}
	}
}

func TestSimilarNames(t *testing.T) {
	yes := [][2]string{{"Philipp", "Philip"}, {"Meier", "Meyer"}, {"Maier", "Meyer"}, {"Müller", "Mueller"},
		{"Stefan", "Stephan"}, {"Christina", "Kristina"}, {"Schmidt", "Schmitt"}}
	no := [][2]string{{"Philipp", "Philipp"}, {"Philipp", "philipp"}, {"Anna", "Paul"}, {"Max", "Mia"}, {"", "Max"},
		{"Lukas", "Markus"}, {"Linde", "Linke"}, {"Marek", "Marcel"}, {"Anna", "Jana"}, {"Heidi", "Ida"}, {"Leo", "Leon"}}
	for _, p := range yes {
		if !similarNames(p[0], p[1]) {
			t.Errorf("%s ~ %s expected similar", p[0], p[1])
		}
	}
	for _, p := range no {
		if similarNames(p[0], p[1]) {
			t.Errorf("%s ~ %s expected NOT similar", p[0], p[1])
		}
	}
}

func TestSpellingVariants(t *testing.T) {
	v := spellingVariants("Philipp")
	want := map[string]bool{"Philip": false, "Phillipp": false, "Philippp": false}
	for _, x := range v {
		if strings.EqualFold(x, "Philipp") {
			t.Fatal("variant equals the original")
		}
		if _, ok := want[x]; ok {
			want[x] = true
		}
		if x[0] != 'P' {
			t.Fatalf("first letter/capitalization changed: %q", x)
		}
	}
	if !want["Philip"] || !want["Phillipp"] {
		t.Fatalf("missing variants in %v", v)
	}
	if v := spellingVariants("Meier"); !contains(v, "Meyer") || !contains(v, "Maier") {
		t.Fatalf("Meier variants: %v", v)
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// nameDirectory: Philipp/Philip and Meier/Meyer/Maier among lots of dissimilar names.
func nameDirectory() ([]store.DirEntry, uuid.UUID) {
	people := [][2]string{
		{"Philipp", "Brandt"}, {"Philip", "Kowalski"}, {"Anna", "Meier"}, {"Jonas", "Meyer"}, {"Clara", "Maier"},
		{"Tobias", "Klein"}, {"Bernd", "Lang"}, {"Jana", "Otto"}, {"Rita", "Vogel"}, {"Heidi", "Wolf"}, {"Dana", "Graf"},
		{"Felix", "Noll"}, {"Paul", "Quast"}, {"Uwe", "Ebert"}, {"Olga", "Pohl"}, {"Gert", "Haas"}, {"Lea", "Bauer"},
		{"Nina", "Fuchs"}, {"Ida", "Dorn"}, {"Erik", "Thiel"}, {"Vera", "Jung"}, {"Sven", "Ries"},
	}
	dept := "Team"
	did := uuid.New()
	var out []store.DirEntry
	for i, p := range people {
		g, s := p[0], p[1]
		ph := fmt.Sprintf("t/photos/n%d.jpg", i)
		out = append(out, store.DirEntry{ID: uuid.New(), Name: g + " " + s, GivenName: &g, Surname: &s, PhotoKey: &ph,
			Department: &dept, DepartmentID: &did})
	}
	return out, out[len(out)-1].ID
}

func byName(d *Directory, name string) *store.DirEntry {
	for _, u := range d.Users {
		if u.Name == name {
			return u
		}
	}
	return nil
}

func TestSimilarNameGroupsPrecomputed(t *testing.T) {
	entries, _ := nameDirectory()
	dir := NewDirectory(entries)
	if got := dir.given.similarTo("Philip"); len(got) != 1 || got[0] != "philipp" {
		t.Fatalf("Philip ~ %v", got)
	}
	if got := dir.surnames.similarTo("Meier"); len(got) != 2 {
		t.Fatalf("Meier ~ %v", got)
	}
	if len(dir.similarPeople) != 5 || len(dir.similarGivenPeople) != 2 || len(dir.similarSurnamePeople) != 3 {
		t.Fatalf("pools: %d %d %d", len(dir.similarPeople), len(dir.similarGivenPeople), len(dir.similarSurnamePeople))
	}
}

func TestSimilarNamePhotoIncludesPartner(t *testing.T) {
	entries, player := nameDirectory()
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(4, 4))
	philip, philipp := byName(dir, "Philip Kowalski"), byName(dir, "Philipp Brandt")
	tmpl := TemplateByKey("similar_name_photo")
	for i := 0; i < 50; i++ {
		g, ok := Generate(dir, tmpl, philip, player, 2, GenOpts{Level: 4}, rng)
		if !ok {
			t.Fatal("no question")
		}
		found := false
		seen := map[string]bool{}
		for j, o := range g.Options {
			if o.De != "" || o.Image == "" || o.Ref == nil || seen[o.Image] {
				t.Fatalf("photo-only options expected: %+v", g.Options)
			}
			seen[o.Image] = true
			found = found || *o.Ref == philipp.ID
			if (j == g.Correct) != (*o.Ref == philip.ID) {
				t.Fatal("wrong correct index")
			}
		}
		if !found || !g.PhotoOnly || g.Reveal.Name != philip.Name {
			t.Fatalf("Philipp must be a distractor: %+v", g)
		}
	}
	// without a similar name: not available; below level 4: not available
	if _, ok := Generate(dir, tmpl, byName(dir, "Tobias Klein"), player, 2, GenOpts{Level: 4}, rng); ok {
		t.Fatal("no similar partner → no question")
	}
	if _, ok := Generate(dir, tmpl, philip, player, 1, GenOpts{Level: 3}, rng); ok {
		t.Fatal("MinLevel 4")
	}
}

func TestSpellingQuestions(t *testing.T) {
	entries, player := nameDirectory()
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(5, 5))
	check := func(key string, subj *store.DirEntry, correct string, mustHave ...string) {
		t.Helper()
		for i := 0; i < 30; i++ {
			g, ok := Generate(dir, TemplateByKey(key), subj, player, 2, GenOpts{Level: 4}, rng)
			if !ok {
				t.Fatalf("%s: no question", key)
			}
			if g.Options[g.Correct].De != correct || g.Image == "" {
				t.Fatalf("%s: wrong answer %+v", key, g)
			}
			seen := map[string]bool{}
			for _, o := range g.Options {
				if seen[strings.ToLower(o.De)] {
					t.Fatalf("%s: duplicate option %+v", key, g.Options)
				}
				seen[strings.ToLower(o.De)] = true
			}
			for _, m := range mustHave {
				if !seen[strings.ToLower(m)] {
					t.Fatalf("%s: real spelling %q missing in %+v", key, m, g.Options)
				}
			}
			if strings.Contains(g.TextDe, correct) {
				t.Fatalf("%s: text reveals the answer: %s", key, g.TextDe)
			}
		}
	}
	check("name_spelling", byName(dir, "Philip Kowalski"), "Philip", "Philipp")
	check("surname_spelling", byName(dir, "Anna Meier"), "Meier", "Meyer", "Maier")
	if _, ok := Generate(dir, TemplateByKey("name_spelling"), byName(dir, "Tobias Klein"), player, 2, GenOpts{Level: 4}, rng); ok {
		t.Fatal("no similar given name → no spelling question")
	}
}

func TestSpellingSkipsAmbiguousFullNames(t *testing.T) {
	entries, player := nameDirectory()
	s := "Kowalski"
	entries[0].Surname = &s // Philipp Kowalski and Philip Kowalski → photo decides, spelling would be "correct" twice
	entries[0].Name = "Philipp Kowalski"
	dir := NewDirectory(entries)
	if _, ok := Generate(dir, TemplateByKey("name_spelling"), byName(dir, "Philip Kowalski"), player, 2, GenOpts{Level: 4},
		rand.New(rand.NewPCG(1, 1))); ok {
		t.Fatal("ambiguous spelling question generated")
	}
}

func TestNameTemplatesInRandomMixFromLevel4(t *testing.T) {
	entries, player := nameDirectory()
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(6, 6))
	isName := func(k string) bool {
		return k == "similar_name_photo" || k == "name_spelling" || k == "surname_spelling"
	}
	low, high := 0, 0
	for i := 0; i < 300; i++ {
		if g := GenerateRandom(dir, player, GenOpts{Level: 3}, rng, nil, nil); g != nil && isName(g.Template) {
			low++
		}
		if g := GenerateRandom(dir, player, GenOpts{Level: 4}, rng, nil, nil); g != nil && isName(g.Template) {
			high++
		}
	}
	if low != 0 || high == 0 {
		t.Fatalf("level 3: %d, level 4: %d", low, high)
	}
}

func TestGenderVariantsNotSimilar(t *testing.T) {
	for _, p := range [][2]string{{"Michael", "Michaela"}, {"Daniel", "Daniela"}, {"Alexander", "Alexandra"}, {"Jan", "Jana"},
		{"Simon", "Simone"}, {"Christian", "Christiane"}, {"Paul", "Paula"}, {"Mario", "Maria"}, {"Julius", "Julia"}} {
		if similarNames(p[0], p[1]) {
			t.Errorf("%s/%s must not count as similar", p[0], p[1])
		}
	}
	for _, p := range [][2]string{{"Philipp", "Philip"}, {"Stefan", "Stephan"}, {"Matthias", "Mathias"}, {"Schmidt", "Schmid"}} {
		if !similarNames(p[0], p[1]) {
			t.Errorf("%s/%s should be similar", p[0], p[1])
		}
	}
}
