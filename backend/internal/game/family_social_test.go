package game

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
)

// Social templates: the correct answer has the social edge, no distractor has it, explanations name the real role.
func TestFamilySocialTemplates(t *testing.T) {
	f := newFamFix()
	f.rel(family.RelFriend, "thomas", "stefan", nil) // Thomas has two friends now
	// an unrelated neighbour of the family: only social edges
	f.persons["nick"] = &family.Person{ID: uuid.New(), Kind: family.KindPerson, GivenName: "Nick", Surname: "Hollander", Gender: "m",
		Birth: family.PDateOf(fdate("1960-05-05")), Residence: "Lindenau", Profession: "Händler"}
	f.rel(family.RelFriend, "nick", "carola", nil)
	f.rel(family.RelBoss, "nick", "stefan", nil)
	d := f.dir()
	player := f.users["sabine"]
	rng := rand.New(rand.NewPCG(7, 8))
	cases := []struct {
		key, subject string
		correct      []string
		textDe       string
	}{
		{"fam_friend_of", "thomas", []string{"felix", "stefan"}, "Wer ist mit Thomas Hoffmann befreundet?"},
		{"fam_neighbor_of", "klaus", []string{"dieter"}, "Wer ist ein Nachbar von Klaus Hoffmann?"},
		{"fam_colleague_of", "bernd", []string{"katrin"}, "Wer ist eine Kollegin von Bernd Brandt?"},
		{"fam_boss_of", "patrick", []string{"klaus"}, "Wer ist der Chef von Patrick Krause?"},
		{"fam_employee_of", "klaus", []string{"patrick"}, "Wer arbeitet für Klaus Hoffmann?"},
	}
	for _, c := range cases {
		tp := famTemplate(t, c.key)
		if !tp.Eligible(d, d.Get(f.id(c.subject))) {
			t.Fatalf("%s: %s not eligible", c.key, c.subject)
		}
		// someone without such an edge is not eligible
		if tp.Eligible(d, d.Get(f.id("mia"))) {
			t.Fatalf("%s: mia eligible", c.key)
		}
		ok := map[uuid.UUID]bool{}
		for _, k := range c.correct {
			ok[f.id(k)] = true
		}
		for i := 0; i < 20; i++ {
			g := genFor(d, tp, f.id(c.subject), player, rng)
			if g == nil {
				t.Fatalf("%s: no question", c.key)
			}
			checkGenerated(t, d, g, d.PlayerID(player), nil)
			if g.TextDe != c.textDe {
				t.Fatalf("%s: text %q", c.key, g.TextDe)
			}
			for j, o := range g.Options {
				if (j == g.Correct) != ok[*o.Ref] {
					t.Fatalf("%s: option %s correct=%v", c.key, d.Any(*o.Ref).Name, j == g.Correct)
				}
				if *o.Ref == f.id(c.subject) {
					t.Fatalf("%s: subject among the options", c.key)
				}
			}
			if g.Reveal.Relation == "" {
				t.Fatalf("%s: reveal without relation", c.key)
			}
		}
	}
	// "Deine Wahl"
	de, en := famExplain(d, "fam_friend_of", f.id("thomas"), f.id("nick"))
	if de != "Nick Hollander ist mit Carola Weber befreundet – nicht mit Thomas Hoffmann." || !strings.Contains(en, "friends with Carola Weber") {
		t.Errorf("friend explain: %q / %q", de, en)
	}
	de, _ = famExplain(d, "fam_friend_of", f.id("thomas"), f.id("nadine")) // related: the kinship explains it
	if de != "Nadine Vogt ist Schwägerin von Thomas Hoffmann." {
		t.Errorf("friend explain (kin): %q", de)
	}
	de, _ = famExplain(d, "fam_boss_of", f.id("patrick"), f.id("nick"))
	if de != "Nick Hollander ist Chef von Stefan Weber – nicht von Patrick Krause." {
		t.Errorf("boss explain: %q", de)
	}
	de, _ = famExplain(d, "fam_boss_of", f.id("patrick"), f.id("dieter"))
	if de != "Dieter Krause ist Vater von Patrick Krause." {
		t.Errorf("boss explain (kin): %q", de)
	}
	de, _ = famExplain(d, "fam_neighbor_of", f.id("dieter"), f.id("klaus"))
	if de != "Klaus Hoffmann ist Nachbar von Dieter Krause." {
		t.Errorf("neighbor explain: %q", de)
	}
	de, _ = famExplain(d, "fam_employee_of", f.id("klaus"), f.id("lena"))
	if !strings.HasPrefix(de, "Lena Weber ist ") {
		t.Errorf("employee explain: %q", de)
	}
	de, en = famExplain(d, "fam_colleague_of", f.id("bernd"), f.id("emma"))
	if de == "" || en == "" {
		t.Errorf("colleague explain empty")
	}
	// reveal relation of a social edge, personalised kinship for the player
	if de, en := d.relation(f.id("stefan"), f.id("nick")); de != "Chef von Stefan Weber" || en != "Stefan Weber's boss" {
		t.Errorf("relation: %q / %q", de, en)
	}
}

// Social edges never create kinship in the game directory (labels, counts, generations stay family-only).
func TestFamilySocialNoKinship(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	g := d.Family()
	if k, ok := g.Kinship(f.id("sabine"), f.id("nadine")); ok && k.Direct != "" {
		t.Errorf("friend edge leaked into kinship: %+v", k)
	}
	if n := len(g.Friends(f.id("lena"))); n != 0 {
		t.Errorf("lena friends: %d", n)
	}
}
