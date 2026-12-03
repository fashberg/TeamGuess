package seed

import (
	"math/rand/v2"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/game"
)

// toonGraph: the Pickleton fixture as an in-memory graph (the same rules as the seeding).
func toonGraph(t *testing.T) (*family.Graph, map[string]uuid.UUID) {
	t.Helper()
	ids := map[string]uuid.UUID{}
	var ps []family.Person
	for _, p := range toonPersons {
		id := uuid.New()
		ids[p.key] = id
		kind, gender := family.KindPerson, p.gender
		if p.species != "" {
			kind, gender = family.KindPet, family.GenderNeutral
		}
		ps = append(ps, family.Person{ID: id, Kind: kind, GivenName: p.given, MiddleName: p.middle, ShowMiddle: p.showMiddle,
			Surname: p.surname, MaidenName: p.maiden, Nickname: p.nickname, ShowNickname: p.showNickname, Gender: gender,
			Residence: p.residence, Profession: p.profession,
			Species: p.species, Birth: demoPDate(p.birth), Death: demoPDate(p.death), Deceased: p.deceased,
			PhotoKey: map[bool]string{true: "photos/" + p.key + ".jpg", false: ""}[p.look != nil]})
	}
	var rs []family.Relation
	for _, r := range toonRelations {
		n := family.Normalize(family.Relation{ID: uuid.New(), Kind: r.kind, A: ids[r.a], B: ids[r.b], Married: r.married, CivilDate: demoDate(r.civil)})
		if r.former {
			n.Status = family.StatusFormer
		}
		if _, err := family.New(ps, rs).Validate(n, family.ValidateOpts{}); err != nil {
			t.Fatalf("relation %s %s-%s: %v", r.kind, r.a, r.b, err)
		}
		rs = append(rs, n)
	}
	// like GenerateToonDemo: every person's children are confirmed complete (count questions)
	g := family.New(ps, rs)
	var marks []family.Mark
	for _, p := range ps {
		if !p.IsPet() {
			marks = append(marks, family.Mark{PersonID: p.ID, Aspect: family.AspectChildren, ChildIDs: g.Children(p.ID)})
		}
	}
	return family.NewWithMarks(ps, rs, marks), ids
}

// Puddington: kinship works across the families, social edges stay direct, and the social question templates
// generate ("Wer ist der Chef von Rupert Pickleton?").
func TestToonKinshipAndQuestions(t *testing.T) {
	g, ids := toonGraph(t)
	label := func(a, b string) string { return g.LabelOf(ids[a], ids[b], "de") }
	for _, c := range [][3]string{{"wilbur", "barnaby", "Großvater"}, {"wilbur", "daphne", "Tante"}, {"clementine", "barnaby", "Schwiegervater"},
		{"rupert", "daphne", "Schwägerin"}, {"wilbur", "juniper", "Cousine"}, {"olive", "archie", "Cousin"}, {"olive", "pip", "Schwester"}} {
		if got := label(c[0], c[1]); got != c[2] {
			t.Errorf("%s → %s: %q want %q", c[0], c[1], got, c[2])
		}
	}
	if label("rupert", "bertram") != "" || label("olive", "cedric") != "" {
		t.Error("social edges must not create kinship")
	}
	if got := g.SocialLabelOf(ids["rupert"], ids["bertram"], "de"); got != "Chef" {
		t.Errorf("Rupert → Bertram: %q", got)
	}
	d := game.NewFamilyDirectory(g)
	rng := rand.New(rand.NewPCG(11, 12))
	want := map[string]string{
		"fam_boss_of":      "rupert",
		"fam_friend_of":    "clementine",
		"fam_neighbor_of":  "rupert",
		"fam_colleague_of": "sammy",
		"fam_employee_of":  "bertram",
	}
	for key, subj := range want {
		tp := game.TemplateByKey(key)
		var gen *game.Generated
		for i := 0; i < 30 && gen == nil; i++ {
			gen, _ = game.Generate(d, tp, d.Get(ids[subj]), uuid.Nil, game.Tier(13), game.GenOpts{Level: 13}, rng)
		}
		if gen == nil {
			t.Errorf("%s: no question for %s", key, subj)
			continue
		}
		t.Logf("%s: %s / %s", key, gen.TextDe, gen.TextEn)
	}
	// every family template that can work on Puddington generates at least once
	n := 0
	for i := range game.FamilyTemplates {
		tp := &game.FamilyTemplates[i]
		pool := d.Users
		if tp.Pool != nil {
			pool = tp.Pool(d)
		}
		for _, s := range pool {
			if gen, ok := game.Generate(d, tp, s, uuid.Nil, game.Tier(13), game.GenOpts{Level: 13}, rng); ok && gen != nil {
				n++
				break
			}
		}
	}
	if n < len(game.FamilyTemplates)-6 {
		t.Errorf("only %d of %d family templates generate on Puddington", n, len(game.FamilyTemplates))
	}
}
