package family

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// socialFixture: two families connected only by social edges (friend, colleague, neighbour, boss).
func socialFixture() *fixture {
	f := newFixture()
	f.person("Holger", "m", 1956, false)
	f.person("Margit", "f", 1956, false)
	f.person("Bruno", "m", 1980, false)
	f.person("Lutz", "m", 1955, false)
	f.person("Conrad", "m", 1955, false)
	f.person("Nils", "m", 1950, false)
	f.person("Bodo", "m", 1890, false)
	f.person("Mareike", "f", 1955, true)
	f.pet("Dog", "Hund")
	f.rel(RelPartner, "Holger", "Margit", married)
	f.parents("Bruno", "Holger", "Margit")
	f.rel(RelPartner, "Nils", "Mareike", married)
	f.rel(RelFriend, "Holger", "Lutz")
	f.rel(RelFriend, "Lutz", "Conrad")
	f.rel(RelColleague, "Holger", "Conrad")
	f.rel(RelNeighbor, "Nils", "Holger")
	f.rel(RelBoss, "Bodo", "Holger")
	f.rel(RelBoss, "Bodo", "Lutz")
	return f
}

func TestSocialEdgesNoKinship(t *testing.T) {
	f := socialFixture()
	g := New(f.persons, f.rels)
	id := f.ids
	// direct social edges are never kinship, and nothing is inferred through them
	for _, pair := range [][2]string{{"Holger", "Lutz"}, {"Holger", "Conrad"}, {"Holger", "Nils"}, {"Holger", "Bodo"},
		{"Bruno", "Lutz"}, {"Margit", "Bodo"}, {"Bruno", "Mareike"}, {"Lutz", "Bodo"}} {
		if k, ok := g.Kinship(id[pair[0]], id[pair[1]]); ok {
			t.Errorf("%s–%s: unexpected kinship %+v", pair[0], pair[1], k)
		}
		if _, ok := g.Dist(id[pair[0]], id[pair[1]]); ok {
			t.Errorf("%s–%s: unexpected distance", pair[0], pair[1])
		}
	}
	if _, ok := g.Generation(id["Lutz"]); ok {
		t.Error("Lutz has only social edges – no generation expected")
	}
	if gh, _ := g.Generation(id["Holger"]); gh != 0 {
		t.Errorf("Holger generation %d", gh)
	}
	if n := len(g.KinshipAll(id["Holger"])); n != 2 { // Margit + Bruno
		t.Errorf("Holger KinshipAll: %d", n)
	}
	// accessors
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v want %v", name, got, want)
			}
		}
	}
	names := func(xs []uuid.UUID) []string {
		var out []string
		for _, x := range xs {
			out = append(out, g.Person(x).GivenName)
		}
		return out
	}
	eq("friends Holger", names(g.Friends(id["Holger"])), "Lutz")
	eq("bosses Holger", names(g.Bosses(id["Holger"])), "Bodo")
	eq("employees Holger", names(g.Employees(id["Holger"])))
	eq("neighbors Holger", names(g.Neighbors(id["Holger"])), "Nils")
	eq("colleagues Conrad", names(g.Colleagues(id["Conrad"])), "Holger")
	if n := len(g.Employees(id["Bodo"])); n != 2 {
		t.Errorf("Bodo employees: %d", n)
	}
	if n := len(g.Friends(id["Bruno"])); n != 0 {
		t.Errorf("friendship must not be inherited: %d", n)
	}
}

func TestSocialLabels(t *testing.T) {
	f := socialFixture()
	f.person("Petra", "f", 1950, false)
	f.person("Sam", "x", 1960, false)
	f.rel(RelFriend, "Holger", "Petra")
	f.rel(RelNeighbor, "Sam", "Holger")
	f.rel(RelBoss, "Petra", "Sam")
	g := New(f.persons, f.rels)
	id := f.ids
	cases := []struct {
		a, b, de, en string
	}{
		{"Holger", "Lutz", "Freund", "friend"},
		{"Holger", "Petra", "Freundin", "friend"},
		{"Holger", "Conrad", "Kollege", "colleague"},
		{"Holger", "Nils", "Nachbar", "neighbor"},
		{"Holger", "Sam", "Nachbar:in", "neighbor"},
		{"Holger", "Bodo", "Chef", "boss"},
		{"Bodo", "Holger", "Mitarbeiter", "employee"},
		{"Sam", "Petra", "Chefin", "boss"},
		{"Petra", "Sam", "Mitarbeiter:in", "employee"},
	}
	for _, c := range cases {
		if got := g.SocialLabelOf(id[c.a], id[c.b], "de"); got != c.de {
			t.Errorf("%s→%s de: %q want %q", c.a, c.b, got, c.de)
		}
		if got := g.SocialLabelOf(id[c.a], id[c.b], "en"); got != c.en {
			t.Errorf("%s→%s en: %q want %q", c.a, c.b, got, c.en)
		}
	}
	if got := g.LabelYour(Kinship{Direct: DirectFriend}, "de", g.Person(id["Petra"])); got != "deine Freundin" {
		t.Errorf("LabelYour: %q", got)
	}
	if got := g.LabelYour(Kinship{Direct: DirectColleague}, "de", g.Person(id["Sam"])); got != "dein:e Kolleg:in" {
		t.Errorf("LabelYour neutral: %q", got)
	}
	if got := g.SocialLabelOf(id["Holger"], id["Margit"], "de"); got != "" {
		t.Errorf("partner is not social: %q", got)
	}
}

func TestSocialValidate(t *testing.T) {
	f := socialFixture()
	g := New(f.persons, f.rels)
	id := f.ids
	code := func(err error) string {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return ve.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	cases := []struct {
		name string
		r    Relation
		want string
	}{
		{"self", Relation{Kind: RelFriend, A: id["Holger"], B: id["Holger"]}, ErrInvalidKind},
		{"pet", Relation{Kind: RelFriend, A: id["Holger"], B: id["Dog"]}, ErrPetRelation},
		{"dup", Relation{Kind: RelFriend, A: id["Holger"], B: id["Lutz"]}, ErrRelationExists},
		{"dup reversed", Relation{Kind: RelFriend, A: id["Lutz"], B: id["Holger"]}, ErrRelationExists},
		{"dup neighbor", Relation{Kind: RelNeighbor, A: id["Holger"], B: id["Nils"]}, ErrRelationExists},
		{"boss dup", Relation{Kind: RelBoss, A: id["Bodo"], B: id["Holger"]}, ErrRelationExists},
		{"boss reverse", Relation{Kind: RelBoss, A: id["Holger"], B: id["Bodo"]}, ErrCycle},
		{"other kind ok", Relation{Kind: RelColleague, A: id["Holger"], B: id["Lutz"]}, ""},
		{"boss ok", Relation{Kind: RelBoss, A: id["Bodo"], B: id["Conrad"]}, ""},
		{"friend in family ok", Relation{Kind: RelFriend, A: id["Bruno"], B: id["Holger"]}, ""},
		{"neighbor ok", Relation{Kind: RelNeighbor, A: id["Mareike"], B: id["Margit"]}, ""},
	}
	for _, c := range cases {
		_, err := g.Validate(Normalize(c.r), ValidateOpts{})
		if got := code(err); got != c.want {
			t.Errorf("%s: %q want %q", c.name, got, c.want)
		}
	}
	// normalisation: symmetric kinds sorted, boss keeps its direction
	n := Normalize(Relation{Kind: RelFriend, A: id["Lutz"], B: id["Holger"]})
	if lessID(n.B, n.A) {
		t.Error("friend not normalized")
	}
	b := Normalize(Relation{Kind: RelBoss, A: id["Bodo"], B: id["Holger"]})
	if b.A != id["Bodo"] {
		t.Error("boss direction changed")
	}
	if !Symmetric(RelNeighbor) || Symmetric(RelBoss) || !IsSocial(RelBoss) || IsSocial(RelParent) {
		t.Error("kind helpers")
	}
}
