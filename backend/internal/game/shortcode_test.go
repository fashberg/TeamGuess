package game

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func TestShortCode(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		in   *string
		want string
	}{
		{nil, ""},
		{s("ms@firma.de"), "MS"},
		{s("MaS@firma.de"), "MAS"},
		{s("abcdef@firma.de"), "ABCDEF"},
		{s("ab12@firma.de"), "AB12"},
		{s("m@firma.de"), ""},          // too short
		{s("abcdefg@firma.de"), ""},    // too long
		{s("max.muster@firma.de"), ""}, // dot, too long
		{s("m.s@firma.de"), ""},        // special characters
		{s("12@firma.de"), ""},         // no letters
		{s("  jö@firma.de "), "JÖ"},    // umlaut is a letter
		{s("xy"), "XY"},                // without domain
	}
	for _, c := range cases {
		if got := ShortCode(c.in); got != c.want {
			t.Errorf("ShortCode(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// codeDirectory: people with very similar short codes (M/S) and clearly different ones, spread over 4 departments.
func codeDirectory() ([]store.DirEntry, uuid.UUID) {
	people := []struct{ given, surname, code string }{
		{"Michaela", "Schwarz", "ms"}, {"Martin", "Sauer", "mas"}, {"Markus", "Sander", "msa"},
		{"Sabine", "Martens", "sma"}, {"Mia", "Schulz", "msc"}, {"Mike", "Simon", "mis"}, {"Moritz", "Kessler", "mks"},
		{"Tobias", "Klein", "tk"}, {"Bernd", "Lang", "bl"}, {"Jana", "Otto", "jo"}, {"Rita", "Vogel", "rv"},
		{"Heidi", "Wolf", "hw"}, {"Dana", "Graf", "dg"}, {"Felix", "Noll", "fn"}, {"Paul", "Quast", "pq"},
		{"Uwe", "Ebert", "ue"}, {"Carl", "Ihle", "ci"}, {"Olga", "Pohl", "op"}, {"Kai", "Reh", "kr"},
		{"Gert", "Haas", "gh"}, {"Lea", "Bauer", "lb"}, {"Nina", "Fuchs", "nf"}, {"Ida", "Dorn", "id"},
		{"Erik", "Thiel", "et"}, {"Vera", "Jung", "vj"}, {"Wolf", "Ries", "wr"},
	}
	depts := []string{"Vertrieb", "Marketing", "IT", "Finanzen"}
	ids := make([]uuid.UUID, len(depts))
	for i := range ids {
		ids[i] = uuid.New()
	}
	var out []store.DirEntry
	for i, p := range people {
		g, sn, dn := p.given, p.surname, depts[i%len(depts)]
		upn := p.code + "@firma.de"
		ph := fmt.Sprintf("t/photos/c%d.jpg", i)
		out = append(out, store.DirEntry{ID: uuid.New(), Name: g + " " + sn, GivenName: &g, Surname: &sn, UPN: &upn,
			PhotoKey: &ph, DepartmentID: &ids[i%len(ids)], Department: &dn})
	}
	// player without short code
	g, sn := "Sven", "Spieler"
	player := store.DirEntry{ID: uuid.New(), Name: "Sven Spieler", GivenName: &g, Surname: &sn}
	out = append(out, player)
	return out, player.ID
}

func TestCodeTemplatesOnlyWhenEnabledAndFromLevel5(t *testing.T) {
	entries, player := codeDirectory()
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(7, 7))
	isCode := func(k string) bool { return k == "photo_code" || k == "dept_code" || k == "code_photo" }
	count := func(o GenOpts) int {
		n := 0
		for i := 0; i < 400; i++ {
			if g := GenerateRandom(dir, player, o, rng, nil, nil); g != nil && isCode(g.Template) {
				n++
			}
		}
		return n
	}
	if n := count(GenOpts{Level: 13}); n != 0 {
		t.Fatalf("code questions without tenant switch: %d", n)
	}
	if n := count(GenOpts{Level: 4, Shortcodes: true}); n != 0 {
		t.Fatalf("code questions below level 5: %d", n)
	}
	if n := count(GenOpts{Level: 5, Shortcodes: true}); n == 0 {
		t.Fatal("expected code questions from level 5")
	}
	// Generate itself also checks switch and level
	subj := dir.Users[0]
	if _, ok := Generate(dir, TemplateByKey("photo_code"), subj, player, 2, GenOpts{Level: 5}, rng); ok {
		t.Fatal("Generate must respect the shortcode switch")
	}
	if _, ok := Generate(dir, TemplateByKey("photo_code"), subj, player, 2, GenOpts{Level: 4, Shortcodes: true}, rng); ok {
		t.Fatal("Generate must respect MinLevel")
	}
	// people without short code are never the subject
	if _, ok := Generate(dir, TemplateByKey("photo_code"), dir.Get(player), uuid.Nil, 2, GenOpts{Level: 5, Shortcodes: true}, rng); ok {
		t.Fatal("person without code must not be asked")
	}
}

func TestCodeTemplatesProduceCorrectAnswers(t *testing.T) {
	entries, player := codeDirectory()
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(8, 8))
	o := GenOpts{Level: 6, Shortcodes: true}
	for _, key := range []string{"photo_code", "dept_code", "code_photo"} {
		tmpl := TemplateByKey(key)
		for _, subj := range dir.Users {
			g, ok := Generate(dir, tmpl, subj, player, 2, o, rng)
			if subj.Code == "" {
				if ok {
					t.Fatalf("%s: subject without code", key)
				}
				continue
			}
			if !ok {
				if key == "code_photo" && len(b0(dir).genderClass(subj, dir.coded)) <= 3 {
					continue // photos as answers: needs three others of the same gender with a code
				}
				t.Fatalf("%s: nothing generated for %s", key, subj.Name)
			}
			if len(g.Options) != 4 || g.Reveal == nil || g.Reveal.Code != subj.Code {
				t.Fatalf("%s: bad question/reveal %+v", key, g)
			}
			seen := map[string]bool{}
			for i, op := range g.Options {
				k := op.De
				if key == "code_photo" {
					if !g.PhotoOnly || op.De != "" || op.Image == "" || op.Ref == nil {
						t.Fatalf("code_photo: options must be photo-only: %+v", op)
					}
					k = op.Image
					if (i == g.Correct) != (*op.Ref == subj.ID) {
						t.Fatal("code_photo: wrong correct index")
					}
				} else if (i == g.Correct) != (op.De == subj.Code) {
					t.Fatalf("%s: wrong correct index", key)
				}
				if seen[k] {
					t.Fatalf("%s: duplicate option %q", key, k)
				}
				seen[k] = true
			}
			if key == "code_photo" && !strings.Contains(g.TextDe, subj.Code) {
				t.Fatal("code_photo: text must contain the code")
			}
			if strings.Contains(g.TextDe, subj.Name) {
				t.Fatalf("%s: text must not reveal the name", key)
			}
			if key == "dept_code" {
				for i, op := range g.Options {
					if i == g.Correct {
						continue
					}
					for _, u := range dir.Users {
						if u.Code == op.De && *u.DepartmentID == *subj.DepartmentID {
							t.Fatal("dept_code: distractor from the same department")
						}
					}
				}
			}
		}
	}
}

func TestComplexCodeDistractorsAreSimilar(t *testing.T) {
	entries, player := codeDirectory()
	dir := NewDirectory(entries)
	var ms *store.DirEntry
	for _, u := range dir.Users {
		if u.Code == "MS" {
			ms = u
		}
	}
	hasMS := func(c string) bool { return strings.ContainsRune(c, 'M') && strings.ContainsRune(c, 'S') }
	rng := rand.New(rand.NewPCG(9, 9))
	// level 9, full tier: only short codes with M and S (MAS, MSA, SMA, MSC, MIS, MKS)
	for i := 0; i < 200; i++ {
		g, ok := Generate(dir, TemplateByKey("photo_code"), ms, player, Tier(9), GenOpts{Level: 9, Shortcodes: true}, rng)
		if !ok {
			t.Fatal("no question")
		}
		for _, op := range g.Options {
			if !hasMS(op.De) {
				t.Fatalf("level 9: dissimilar distractor %q (options %+v)", op.De, g.Options)
			}
		}
	}
	// below level 8: random distractors – dissimilar ones appear
	dissimilar := 0
	for i := 0; i < 200; i++ {
		g, _ := Generate(dir, TemplateByKey("photo_code"), ms, player, Tier(6), GenOpts{Level: 6, Shortcodes: true}, rng)
		for _, op := range g.Options {
			if !hasMS(op.De) {
				dissimilar++
			}
		}
	}
	if dissimilar == 0 {
		t.Fatal("level 6 should use random distractors")
	}
	// scoring: Martin Sauer (MAS, same initials) is more similar than Tobias Klein (TK)
	var mas, tk *store.DirEntry
	for _, u := range dir.Users {
		switch u.Code {
		case "MAS":
			mas = u
		case "TK":
			tk = u
		}
	}
	if codeSimilarity(ms, mas) <= codeSimilarity(ms, tk) {
		t.Fatalf("similarity MS~MAS %.2f <= MS~TK %.2f", codeSimilarity(ms, mas), codeSimilarity(ms, tk))
	}
}

func TestDuplicateCodesAreNotAsked(t *testing.T) {
	entries, player := codeDirectory()
	dup := "MS@other.de"
	entries[1].UPN = &dup // Martin Sauer now also has "MS"
	dir := NewDirectory(entries)
	for _, u := range dir.coded {
		if u.Code == "MS" {
			t.Fatal("ambiguous code must not be in the question pool")
		}
	}
	if _, ok := Generate(dir, TemplateByKey("photo_code"), dir.Users[0], player, 2, GenOpts{Level: 5, Shortcodes: true},
		rand.New(rand.NewPCG(1, 1))); ok {
		t.Fatal("ambiguous code asked")
	}
}

func TestRevealCodeRespectsTenantSwitch(t *testing.T) {
	e := &Engine{}
	rv := &store.Reveal{Name: "Michaela Schwarz", Code: "MS"}
	off := e.revealCode(context.Background(), nil, store.Tenant{}, rv)
	if off.Code != "" || rv.Code != "MS" {
		t.Fatalf("disabled: code must be removed (copy): %+v", off)
	}
	on := e.revealCode(context.Background(), nil, store.Tenant{Settings: store.TenantSettings{Shortcodes: true}}, rv)
	if on.Code != "MS" {
		t.Fatalf("enabled: code expected: %+v", on)
	}
}

// b0: a bare builder for helper calls in tests.
func b0(d *Directory) *builder { return &builder{d: d} }
