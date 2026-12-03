package game

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/family"
)

func TestFamilyDisplayNameNickname(t *testing.T) {
	p := family.Person{Kind: family.KindPerson, GivenName: "Wilhelm", Nickname: "Willi", Surname: "Habelt"}
	if n := p.DisplayName(); n != "Wilhelm Habelt" {
		t.Fatalf("default (nickname not shown): %q", n)
	}
	p.ShowNickname = true
	if n := p.DisplayName(); n != "Willi Habelt" || p.ShownGivenName() != "Willi" {
		t.Fatalf("show nickname: %q", n)
	}
	p.Nickname = ""
	if n := p.DisplayName(); n != "Wilhelm Habelt" {
		t.Fatalf("flag without nickname: %q", n)
	}
	pet := family.Person{Kind: family.KindPet, GivenName: "Bello", Nickname: "Bel", ShowNickname: true}
	if pet.DisplayName() != "Bello" {
		t.Fatal("pets have no nickname")
	}
}

func TestFamilyNicknameQuestions(t *testing.T) {
	f := newFamFix() // nicknames: Benny, Didi, …; Otto's ("Ottl") is shown in his display name
	d := f.dir()
	player := f.users["sabine"]
	rng := rand.New(rand.NewPCG(11, 12))
	who, of, real := famTemplate(t, "fam_nickname_who"), famTemplate(t, "fam_nickname_of"), famTemplate(t, "fam_real_name")
	if d.Any(f.id("otto")).Name != "Ottl Weber" {
		t.Fatalf("display name with shown nickname: %q", d.Any(f.id("otto")).Name)
	}
	for key, p := range f.persons {
		gw, go_, gr := genFor(d, who, p.ID, player, rng), genFor(d, of, p.ID, player, rng), genFor(d, real, p.ID, player, rng)
		asked := p.Nickname != "" && !p.IsPet()
		if !asked || p.ShowNickname {
			if gw != nil || go_ != nil {
				t.Fatalf("%s: nickname question without (hidden) nickname", key)
			}
		}
		if !p.ShowNickname && gr != nil {
			t.Fatalf("%s: real name question without shown nickname", key)
		}
		if !asked {
			continue
		}
		if p.ShowNickname {
			if gr == nil {
				t.Fatalf("%s: no real name question", key)
			}
			checkGenerated(t, d, gr, d.PlayerID(player), nil)
			if gr.Options[gr.Correct].De != p.GivenName || gr.TextDe != "Wie lautet der richtige Name von Ottl Weber?" ||
				gr.TextEn != "What is Ottl Weber's real name?" || gr.Reveal.GivenName != p.GivenName {
				t.Fatalf("%s: real name question %q %+v", key, gr.TextDe, gr.Options)
			}
			for i, o := range gr.Options {
				if i == gr.Correct {
					continue
				}
				if o.Ref == nil || d.fp(*o.Ref).p.Gender != p.Gender || strings.EqualFold(o.De, p.Nickname) {
					t.Fatalf("%s: real name distractor %+v", key, o)
				}
				if de, _ := famExplain(d, "fam_real_name", p.ID, *o.Ref); !strings.Contains(de, o.De) {
					t.Fatalf("%s: explanation %q", key, de)
				}
			}
			continue
		}
		if gw == nil || go_ == nil {
			t.Fatalf("%s: missing nickname question (who %v, of %v)", key, gw != nil, go_ != nil)
		}
		checkGenerated(t, d, gw, d.PlayerID(player), nil)
		checkGenerated(t, d, go_, d.PlayerID(player), nil)
		if gw.TextDe != "Wer wird „"+p.Nickname+"“ genannt?" || *gw.Options[gw.Correct].Ref != p.ID || gw.Reveal.Nickname != p.Nickname {
			t.Fatalf("%s: who question %q", key, gw.TextDe)
		}
		for i, o := range gw.Options {
			if i != gw.Correct && strings.EqualFold(d.fp(*o.Ref).p.Nickname, p.Nickname) {
				t.Fatalf("%s: distractor with the same nickname", key)
			}
		}
		if go_.Options[go_.Correct].De != p.Nickname || !strings.Contains(go_.TextDe, p.DisplayName()) {
			t.Fatalf("%s: nickname-of question %q %+v", key, go_.TextDe, go_.Options)
		}
		seen := map[string]bool{}
		for i, o := range go_.Options {
			l := strings.ToLower(o.De)
			if seen[l] || o.Ref == nil {
				t.Fatalf("%s: duplicate/unreferenced option %+v", key, o)
			}
			seen[l] = true
			if i != go_.Correct {
				if de, _ := famExplain(d, "fam_nickname_of", p.ID, *o.Ref); de != d.fp(*o.Ref).entry.Name+" wird „"+o.De+"“ genannt." {
					t.Fatalf("%s: explanation %q", key, de)
				}
			}
		}
	}
}

func TestFamilyNicknameOfNeedsFourNicknames(t *testing.T) {
	f := newFamFix()
	for _, p := range f.persons {
		p.Nickname, p.ShowNickname = "", false
	}
	for k, n := range map[string]string{"bernd": "Benny", "dieter": "Didi", "heinz": "benny"} {
		f.persons[k].Nickname = n
	}
	d := f.dir()
	rng := rand.New(rand.NewPCG(13, 14))
	if g := genFor(d, famTemplate(t, "fam_nickname_of"), f.id("bernd"), f.users["sabine"], rng); g != nil {
		t.Fatalf("nickname-of question with only 2 distinct nicknames: %+v", g.Options)
	}
	if g := genFor(d, famTemplate(t, "fam_nickname_who"), f.id("bernd"), f.users["sabine"], rng); g == nil {
		t.Fatal("who question needs no other nicknames")
	} else {
		for i, o := range g.Options {
			if i != g.Correct && *o.Ref == f.id("heinz") {
				t.Fatal("person with the same nickname (case-insensitive) as distractor")
			}
		}
	}
}
