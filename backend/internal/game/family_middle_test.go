package game

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
)

func TestFamilyDisplayNameMiddleName(t *testing.T) {
	p := family.Person{Kind: family.KindPerson, GivenName: "Monika", MiddleName: "Elisabeth", Surname: "Hoffmann"}
	if n := p.DisplayName(); n != "Monika Hoffmann" {
		t.Fatalf("default (middle name hidden): %q", n)
	}
	p.ShowMiddle = true
	if n := p.DisplayName(); n != "Monika Elisabeth Hoffmann" {
		t.Fatalf("show middle name: %q", n)
	}
	p.PrivateFields = []string{family.FieldMiddleName}
	if n := p.DisplayName(); n != "Monika Hoffmann" || p.PublicMiddleName() != "" {
		t.Fatalf("private middle name must not be shown/asked: %q", n)
	}
	pet := family.Person{Kind: family.KindPet, GivenName: "Bello", MiddleName: "X", ShowMiddle: true}
	if pet.DisplayName() != "Bello" || pet.PublicMiddleName() != "" {
		t.Fatal("pets have no middle name")
	}
}

func TestFamilyMiddleNameQuestion(t *testing.T) {
	f := newFamFix()
	f.persons["thomas"].ShowMiddle = true // shown middle name must not leak into the question text
	d := f.dir()
	player := f.users["sabine"]
	tp := famTemplate(t, "fam_middle_name")
	rng := rand.New(rand.NewPCG(7, 8))
	for key, p := range f.persons {
		g := genFor(d, tp, p.ID, player, rng)
		if p.MiddleName == "" || p.IsPet() || p.UserID != nil && *p.UserID == player {
			if g != nil {
				t.Fatalf("%s without middle name (or player) got a middle name question", key)
			}
			continue
		}
		if g == nil {
			t.Fatalf("no middle name question for %s", key)
		}
		checkGenerated(t, d, g, d.PlayerID(player), nil)
		if g.Options[g.Correct].De != p.MiddleName || *g.Options[g.Correct].Ref != p.ID {
			t.Fatalf("%s: wrong correct option %+v", key, g.Options[g.Correct])
		}
		if strings.Contains(g.TextDe, p.MiddleName) || !strings.Contains(g.TextDe, p.GivenName+" "+p.Surname) {
			t.Fatalf("%s: question text %q", key, g.TextDe)
		}
		seen := map[string]bool{}
		for i, o := range g.Options {
			l := strings.ToLower(o.De)
			if seen[l] {
				t.Fatalf("%s: duplicate option %q", key, o.De)
			}
			seen[l] = true
			if o.Ref == nil {
				t.Fatalf("%s: option without person", key)
			}
			if i == g.Correct {
				continue
			}
			if l == strings.ToLower(p.GivenName) {
				t.Fatalf("%s: own given name as distractor", key)
			}
			if gx := d.fp(*o.Ref).p.Gender; gx != p.Gender {
				t.Fatalf("%s: distractor %q of the other gender", key, o.De)
			}
			de, en := famExplain(d, "fam_middle_name", p.ID, *o.Ref)
			if !strings.Contains(de, o.De) || !strings.Contains(en, o.De) {
				t.Fatalf("%s: explanation %q / %q does not mention %q", key, de, en, o.De)
			}
		}
	}
	// the display name follows the flag
	if d.Any(f.id("thomas")).Name != "Thomas Johannes Hoffmann" || d.Any(f.id("monika")).Name != "Monika Hoffmann" {
		t.Fatalf("display names: %q / %q", d.Any(f.id("thomas")).Name, d.Any(f.id("monika")).Name)
	}
	de, _ := famExplain(d, "fam_middle_name", f.id("thomas"), f.id("monika"))
	if de != "Monika Hoffmann heißt mit zweitem Vornamen Elisabeth." {
		t.Fatalf("explanation: %q", de)
	}
}

func TestFamilyMiddleNamePrivate(t *testing.T) {
	f := newFamFix()
	f.persons["monika"].PrivateFields = []string{family.FieldMiddleName}
	d := f.dir()
	tp := famTemplate(t, "fam_middle_name")
	rng := rand.New(rand.NewPCG(9, 10))
	if g := genFor(d, tp, f.id("monika"), uuid.Nil, rng); g != nil {
		t.Fatalf("private middle name asked: %+v", g)
	}
	for _, s := range d.Users {
		for i := 0; i < 5; i++ {
			g := genFor(d, tp, s.ID, uuid.Nil, rng)
			if g == nil {
				break
			}
			for _, o := range g.Options {
				if o.De == "Elisabeth" {
					t.Fatal("private middle name used as distractor")
				}
			}
		}
	}
}
