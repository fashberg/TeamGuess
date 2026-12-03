package game

import (
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// ---- Demo-family fixture (design §7, in memory; same structure as seed.GenerateDemoFamily) ----

type famFix struct {
	persons map[string]*family.Person
	rels    []family.Relation
	users   map[string]uuid.UUID // name → linked user id
	// noMarks: no completeness marks (by default every person's children are confirmed complete, so the count
	// questions are eligible)
	noMarks bool
	marked  []string // with noMarks: only these persons' children are confirmed complete
}

func fdate(s string) *time.Time {
	if s == "" {
		return nil
	}
	if len(s) == 4 {
		s += "-06-15"
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func newFamFix() *famFix {
	f := &famFix{persons: map[string]*family.Person{}, users: map[string]uuid.UUID{}}
	// key, given, surname, maiden, gender, birth, death, residence, profession
	rows := [][9]string{
		{"helga", "Helga", "Brandt", "Krüger", "f", "1931-02-03", "2015-04-01", "Kassel", "Hausfrau"},
		{"werner", "Werner", "Brandt", "", "m", "1928-07-09", "2009-11-20", "Kassel", "Schlosser"},
		{"irmgard", "Irmgard", "Weber", "Lange", "f", "1935-03-04", "2021-01-10", "Eschwege", ""},
		{"otto", "Otto", "Weber", "", "m", "1933-05-06", "1998-08-08", "Eschwege", "Landwirt"},
		{"monika", "Monika", "Hoffmann", "Brandt", "f", "1955-04-12", "", "Kassel", "Buchhalterin"},
		{"klaus", "Klaus", "Hoffmann", "", "m", "1953-09-01", "", "Kassel", "Elektromeister"},
		{"juergen", "Jürgen", "Vogt", "", "m", "1952-01-21", "", "Fulda", "Lkw-Fahrer"},
		{"bernd", "Bernd", "Brandt", "", "m", "1958-10-10", "", "Göttingen", "Lehrer"},
		{"ute", "Ute", "Brandt", "Sommer", "f", "1960-12-01", "", "Göttingen", "Apothekerin"},
		{"renate", "Renate", "Krause", "Brandt", "f", "1961-03-03", "", "Kassel", "Krankenschwester"},
		{"dieter", "Dieter", "Krause", "", "m", "1959-08-08", "", "Kassel", "Polizist"},
		{"heinz", "Heinz", "Weber", "", "m", "1957-02-02", "", "Eschwege", "Landwirt"},
		{"gisela", "Gisela", "Weber", "Roth", "f", "1959-05-05", "", "Eschwege", "Floristin"},
		{"daniel", "Daniel", "Vogt", "", "m", "1975-06-06", "", "Hamburg", "Koch"},
		{"nadine", "Nadine", "Vogt", "Berg", "f", "1979-07-07", "", "Hamburg", "Erzieherin"},
		{"sabine", "Sabine", "Weber", "Hoffmann", "f", "1980-01-15", "", "Kassel", "Architektin"},
		{"markus", "Markus", "Weber", "", "m", "1978-11-11", "", "Kassel", "Softwareentwickler"},
		{"thomas", "Thomas", "Hoffmann", "", "m", "1983-04-04", "", "Frankfurt", "Physiotherapeut"},
		{"julia", "Julia", "Hoffmann", "Peters", "f", "1985-09-09", "", "Frankfurt", "Grafikerin"},
		{"anja", "Anja", "Brandt", "", "f", "1986-02-20", "", "Göttingen", "Ärztin"},
		{"felix", "Felix", "Neumann", "", "m", "1984-12-12", "", "Göttingen", "Journalist"},
		{"katrin", "Katrin", "Krause", "", "f", "1988-08-18", "", "Marburg", "Lehrerin"},
		{"patrick", "Patrick", "Krause", "", "m", "1991-01-01", "", "Kassel", "Mechatroniker"},
		{"stefan", "Stefan", "Weber", "", "m", "1982-03-30", "", "Eschwege", "Zimmermann"},
		{"carola", "Carola", "Weber", "", "f", "1984-10-01", "", "Eschwege", "Tierärztin"},
		{"lena", "Lena", "Weber", "", "f", "2008-03-14", "", "Kassel", "Schülerin"},
		{"finn", "Finn", "Weber", "", "m", "2011-05-05", "", "Kassel", ""},
		{"mia", "Mia", "Hoffmann", "", "f", "2014-07-07", "", "Frankfurt", ""},
		{"paul", "Paul", "Brandt", "", "m", "2016-09-09", "", "Göttingen", ""},
		{"emma", "Emma", "Vogt", "", "f", "2005-02-02", "", "Hamburg", "Studentin"},
		{"jonas", "Jonas", "Vogt", "", "m", "2009-04-04", "", "Hamburg", ""},
		{"leonie", "Leonie", "Krause", "", "f", "2019-11-11", "", "Marburg", ""},
	}
	for i, r := range rows {
		p := &family.Person{ID: uuid.New(), Kind: family.KindPerson, GivenName: r[1], Surname: r[2], MaidenName: r[3],
			Gender: r[4], Birth: family.PDateOf(fdate(r[5])), Death: family.PDateOf(fdate(r[6])), Residence: r[7], Profession: r[8],
			PhotoKey: "photos/" + r[0] + ".jpg"}
		if i%7 == 6 {
			p.PhotoKey = "" // some without photo
		}
		f.persons[r[0]] = p
	}
	// middle names (not shown by default: display names stay "Given Surname")
	for k, m := range map[string]string{"helga": "Luise", "monika": "Elisabeth", "julia": "Sophie", "anja": "Christine",
		"katrin": "Marie", "klaus": "Peter", "thomas": "Johannes", "markus": "Andreas", "daniel": "Michael"} {
		f.persons[k].MiddleName = m
	}
	// nicknames (not shown by default); Otto's is shown in his display name ("Ottl Weber")
	for k, n := range map[string]string{"bernd": "Benny", "dieter": "Didi", "heinz": "Heinzi", "juergen": "Jogi",
		"markus": "Mac", "monika": "Moni", "gisela": "Gisi", "otto": "Ottl"} {
		f.persons[k].Nickname = n
	}
	f.persons["otto"].ShowNickname = true
	// pets: key, name, species, photo
	for _, r := range [][3]string{{"bello", "Bello", "Hund"}, {"minka", "Minka", "Katze"}, {"rocky", "Rocky", "Hund"}, {"hansi", "Hansi", "Wellensittich"}} {
		f.persons[r[0]] = &family.Person{ID: uuid.New(), Kind: family.KindPet, GivenName: r[1], Species: r[2], Gender: "x",
			PhotoKey: "photos/" + r[0] + ".jpg", Birth: family.PDateOf(fdate("2018-03-03"))}
	}
	parent := func(p string, kids ...string) {
		for _, k := range kids {
			f.rel(family.RelParent, p, k, nil)
		}
	}
	parent("helga", "monika", "bernd", "renate")
	parent("werner", "monika", "bernd", "renate")
	parent("irmgard", "heinz")
	parent("otto", "heinz")
	parent("monika", "daniel", "sabine", "thomas")
	parent("juergen", "daniel")
	parent("klaus", "sabine", "thomas")
	parent("bernd", "anja")
	parent("ute", "anja")
	parent("renate", "katrin", "patrick")
	parent("dieter", "katrin", "patrick")
	parent("heinz", "markus", "stefan", "carola")
	parent("gisela", "markus", "stefan", "carola")
	parent("sabine", "lena", "finn")
	parent("markus", "lena", "finn")
	parent("thomas", "mia")
	parent("julia", "mia")
	parent("anja", "paul")
	parent("felix", "paul")
	parent("daniel", "emma", "jonas")
	parent("nadine", "emma", "jonas")
	parent("katrin", "leonie")
	married := func(a, b, civil, church string) {
		f.rel(family.RelPartner, a, b, func(r *family.Relation) {
			r.Married, r.Status, r.CivilDate, r.ChurchDate = true, family.StatusCurrent, fdate(civil), fdate(church)
		})
	}
	married("helga", "werner", "1952-05-05", "")
	married("irmgard", "otto", "1955-05-05", "")
	married("monika", "klaus", "1978-05-12", "1978-05-20")
	married("bernd", "ute", "1984-09-01", "")
	married("renate", "dieter", "1983", "1984")
	married("heinz", "gisela", "1980", "")
	married("daniel", "nadine", "2003", "")
	married("sabine", "markus", "2006-06-10", "2006-06-17")
	married("thomas", "julia", "2012", "")
	f.rel(family.RelPartner, "monika", "juergen", func(r *family.Relation) {
		r.Married, r.Status, r.CivilDate = true, family.StatusFormer, fdate("1974")
	})
	f.rel(family.RelPartner, "anja", "felix", func(r *family.Relation) { r.Status = family.StatusCurrent })
	for _, gp := range [][2]string{{"ute", "sabine"}, {"renate", "thomas"}, {"sabine", "mia"}, {"stefan", "finn"}, {"daniel", "lena"}} {
		f.rel(family.RelGodparent, gp[0], gp[1], nil)
	}
	for _, o := range [][2]string{{"finn", "bello"}, {"monika", "minka"}, {"klaus", "minka"}, {"stefan", "rocky"}, {"leonie", "hansi"}} {
		f.rel(family.RelOwner, o[0], o[1], nil)
	}
	// social edges (no kinship): friends, neighbours, colleagues, a boss
	for _, r := range [][3]string{{family.RelFriend, "thomas", "felix"}, {family.RelFriend, "sabine", "nadine"},
		{family.RelNeighbor, "klaus", "dieter"}, {family.RelColleague, "katrin", "bernd"}, {family.RelBoss, "klaus", "patrick"}} {
		f.rel(r[0], r[1], r[2], nil)
	}
	f.link("sabine")
	f.link("thomas")
	f.link("bernd")
	return f
}

func (f *famFix) rel(kind, a, b string, mod func(*family.Relation)) {
	r := family.Relation{ID: uuid.New(), Kind: kind, A: f.persons[a].ID, B: f.persons[b].ID, Status: family.StatusCurrent}
	if mod != nil {
		mod(&r)
	}
	f.rels = append(f.rels, r)
}

func (f *famFix) link(name string) {
	u := uuid.New()
	f.persons[name].UserID = &u
	f.users[name] = u
}

func (f *famFix) id(name string) uuid.UUID { return f.persons[name].ID }

func (f *famFix) dir() *Directory {
	var ps []family.Person
	for _, p := range f.persons {
		ps = append(ps, *p)
	}
	var marks []family.Mark
	g := family.New(ps, f.rels)
	mark := func(id uuid.UUID) {
		marks = append(marks, family.Mark{PersonID: id, Aspect: family.AspectChildren, ChildIDs: g.Children(id)})
	}
	if !f.noMarks {
		for _, p := range ps {
			mark(p.ID)
		}
	}
	for _, k := range f.marked {
		mark(f.id(k))
	}
	return NewFamilyDirectory(family.NewWithMarks(ps, f.rels, marks))
}

func famTemplate(t *testing.T, key string) *Template {
	t.Helper()
	tp := TemplateByKey(key)
	if tp == nil {
		t.Fatalf("template %s missing", key)
	}
	return tp
}

// genFor tries to generate a template for a subject (several attempts – distractors are random).
func genFor(d *Directory, t *Template, subject, player uuid.UUID, rng *rand.Rand) *Generated {
	e := d.Get(subject)
	for i := 0; i < 30; i++ {
		if g, ok := Generate(d, t, e, player, Tier(hardLevel), GenOpts{Level: hardLevel}, rng); ok {
			return g
		}
	}
	return nil
}

// checkGenerated: common invariants of every family question.
func checkGenerated(t *testing.T, d *Directory, g *Generated, player uuid.UUID, forbidden map[uuid.UUID]bool) {
	t.Helper()
	if g.TextDe == "" || g.TextEn == "" || len(g.Options) != 4 || g.Correct < 0 || g.Correct > 3 {
		t.Fatalf("%s: malformed question %+v", g.Template, g)
	}
	if g.SubjectID == player {
		t.Fatalf("%s: player's own person as subject", g.Template)
	}
	seen := map[string]bool{}
	for _, o := range g.Options {
		key := strings.ToLower(o.De) + "|" + o.Image
		if seen[key] {
			t.Fatalf("%s: duplicate option %q", g.Template, key)
		}
		seen[key] = true
		if o.Ref == nil {
			if o.De == "" || o.En == "" {
				t.Fatalf("%s: empty text option", g.Template)
			}
			continue
		}
		if *o.Ref == player {
			t.Fatalf("%s: player as answer option", g.Template)
		}
		if forbidden[*o.Ref] {
			t.Fatalf("%s: forbidden person %s in options", g.Template, d.Any(*o.Ref).Name)
		}
		isPet := d.fp(*o.Ref).p.IsPet()
		petTemplate := strings.HasPrefix(g.Template, "fam_pet_photo")
		if isPet != petTemplate {
			t.Fatalf("%s: pet/person mix in options (%s)", g.Template, d.Any(*o.Ref).Name)
		}
	}
	if g.Reveal == nil || g.Reveal.PersonID == nil {
		t.Fatalf("%s: family reveal missing", g.Template)
	}
	for _, p := range g.Reveal.People {
		if forbidden[p.ID] {
			t.Fatalf("%s: forbidden person in proof list", g.Template)
		}
	}
}

func subjectsFor(d *Directory, t *Template) []*store.DirEntry {
	if t.Pool != nil {
		return t.Pool(d)
	}
	return d.Users
}

func TestFamilyEveryTemplateGeneratesOnDemoFamily(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	player := f.users["sabine"]
	rng := rand.New(rand.NewPCG(1, 2))
	if len(FamilyTemplates) < 31 {
		t.Fatalf("expected at least 31 family templates, got %d", len(FamilyTemplates))
	}
	for i := range FamilyTemplates {
		tp := &FamilyTemplates[i]
		if !strings.HasPrefix(tp.Key, familyPrefix) {
			t.Fatalf("family template without prefix: %s", tp.Key)
		}
		n := 0
		for _, s := range subjectsFor(d, tp) {
			if g := genFor(d, tp, s.ID, player, rng); g != nil {
				checkGenerated(t, d, g, d.PlayerID(player), nil)
				n++
			}
		}
		if n == 0 {
			t.Errorf("template %s never generates on the demo family", tp.Key)
		}
	}
}

func TestFamilyCompanyTemplatesNotUsed(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(3, 4))
	for i := 0; i < 300; i++ {
		g := GenerateRandom(d, f.users["thomas"], GenOpts{Level: hardLevel}, rng, nil, nil)
		if g == nil {
			t.Fatal("no question generated")
		}
		if !strings.HasPrefix(g.Template, familyPrefix) {
			t.Fatalf("company template %s in family tenant", g.Template)
		}
		if g.SubjectID == f.id("thomas") {
			t.Fatal("player's own person as subject")
		}
	}
	if g, ok := Generate(d, TemplateByKey("photo_who"), d.Get(f.id("monika")), uuid.Nil, 1, GenOpts{Level: 1}, rng); ok || g != nil {
		t.Fatal("company template generated on a family directory")
	}
	if GenerateRandom(d, uuid.Nil, GenOpts{Level: 5, Edition: EditionCompany}, rng, nil, nil) != nil {
		t.Fatal("edition mismatch must generate nothing")
	}
}

func TestFamilyParentQuestion(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(5, 6))
	tp := famTemplate(t, "fam_mother_of")
	g := genFor(d, tp, f.id("lena"), uuid.Nil, rng)
	if g == nil {
		t.Fatal("no mother question for Lena")
	}
	if *g.Options[g.Correct].Ref != f.id("sabine") || g.TextDe != "Wer ist die Mutter von Lena Weber?" {
		t.Fatalf("wrong answer/text: %s %v", g.TextDe, g.Options[g.Correct])
	}
	if g.Reveal.Relation != "Mutter von Lena Weber" || g.Reveal.RelationEn != "Lena Weber's mother" {
		t.Fatalf("reveal relation %q / %q", g.Reveal.Relation, g.Reveal.RelationEn)
	}
	for _, o := range g.Options {
		if p := d.fp(*o.Ref).p; p.Gender != family.GenderFemale {
			t.Fatalf("male distractor %s for a mother question", p.GivenName)
		}
	}
	// the player is the mother → no question (answer would be the player)
	if genFor(d, tp, f.id("lena"), f.users["sabine"], rng) != nil {
		t.Fatal("mother question whose answer is the player")
	}
	// Daniel: father Jürgen; Klaus (stepfather) must never be a distractor
	ft := famTemplate(t, "fam_father_of")
	for i := 0; i < 40; i++ {
		g := genFor(d, ft, f.id("daniel"), uuid.Nil, rng)
		if g == nil {
			t.Fatal("no father question for Daniel")
		}
		for _, o := range g.Options {
			if *o.Ref == f.id("klaus") {
				t.Fatal("stepfather as distractor")
			}
		}
	}
}

func TestFamilyCountWithProofList(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(7, 8))
	g := genFor(d, famTemplate(t, "fam_count_children"), f.id("monika"), uuid.Nil, rng)
	if g == nil || g.Options[g.Correct].De != "3" || len(g.Reveal.People) != 3 {
		t.Fatalf("count children Monika: %+v", g)
	}
	labels := map[string]bool{}
	for _, p := range g.Reveal.People {
		labels[p.Kinship] = true
		if p.KinshipEn == "" {
			t.Fatal("english proof label missing")
		}
	}
	if !labels["Sohn"] || !labels["Tochter"] {
		t.Fatalf("proof labels %v", labels)
	}
	g = genFor(d, famTemplate(t, "fam_count_grandchildren"), f.id("helga"), uuid.Nil, rng)
	if g == nil || !strings.Contains(g.TextDe, "Wie viele Enkelkinder hat ") || !strings.Contains(g.TextDe, "(†)") || g.Options[g.Correct].De != "6" {
		t.Fatalf("deceased grandchildren count: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_count_siblings"), f.id("sabine"), uuid.Nil, rng)
	if g == nil || g.Options[g.Correct].De != "2" { // Thomas + half-brother Daniel
		t.Fatalf("siblings incl. half-siblings: %+v", g)
	}
}

// "Wer hat am 9. September Geburtstag?": Paul shares Julia's birthday (2016-09-09) and must never be a
// distractor; deceased persons and private birth dates neither.
func TestFamilyBirthdayWho(t *testing.T) {
	f := newFamFix()
	f.persons["klaus"].PrivateFields = []string{family.FieldBirthDate}
	d := f.dir()
	rng := rand.New(rand.NewPCG(21, 22))
	tp := famTemplate(t, "fam_birthday_who")
	if tp.Eligible(d, d.Get(f.id("helga"))) {
		t.Fatal("birthday question about a deceased person")
	}
	if tp.Eligible(d, d.Get(f.id("klaus"))) {
		t.Fatal("birthday question despite a private birth date")
	}
	julia := f.id("julia")
	near := 0
	for i := 0; i < 100; i++ {
		g := genFor(d, tp, julia, f.users["sabine"], rng)
		if g == nil {
			t.Fatal("no birthday question for Julia")
		}
		checkGenerated(t, d, g, d.PlayerID(f.users["sabine"]), map[uuid.UUID]bool{f.id("paul"): true, f.id("klaus"): true})
		if g.TextDe != "Wer hat am 9. September Geburtstag?" || g.TextEn != "Whose birthday is on September 9?" {
			t.Fatalf("wording: %q / %q", g.TextDe, g.TextEn)
		}
		if *g.Options[g.Correct].Ref != julia {
			t.Fatalf("wrong correct answer %s", g.Options[g.Correct].De)
		}
		for _, o := range g.Options {
			fx := d.fp(*o.Ref)
			if fx.deceased() || fx.birth == nil {
				t.Fatalf("deceased or unknown birthday as option: %s", o.De)
			}
			if *o.Ref != julia && birthdayDistance(*fx.birth, time.Date(2000, 9, 9, 0, 0, 0, 0, time.UTC)) <= 61 {
				near++
			}
		}
	}
	if near == 0 {
		t.Fatal("never a distractor with a nearby birthday")
	}
	if de, en := famExplain(d, "fam_birthday_who", julia, f.id("klaus")); de != "" || en != "" {
		t.Fatalf("explanation reveals a private birthday: %q", de)
	}
	if de, _ := famExplain(d, "fam_birthday_who", julia, f.id("thomas")); de != "Thomas Hoffmann hat am 4. April Geburtstag." {
		t.Fatalf("explanation: %q", de)
	}
	for _, c := range []struct {
		a, b string
		want int
	}{{"2000-12-31", "1990-01-01", 1}, {"1985-09-09", "2016-09-09", 0}, {"1980-03-01", "1981-02-28", 2}, {"1980-01-01", "1980-07-02", 183}} {
		if got := birthdayDistance(*fdate(c.a), *fdate(c.b)); got != c.want {
			t.Fatalf("birthdayDistance(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// "Wie groß ist der Altersunterschied zwischen X und Y?" (years and months): siblings first (Monika: Bernd 3, Renate 5 years), else
// first cousins (Anja), else other same-generation relatives (Helga); never the player as partner.
func TestFamilyAgeGap(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(31, 32))
	tp := famTemplate(t, "fam_age_gap")
	monika, renate := f.id("monika"), f.id("renate")
	other := func(g *Generated) uuid.UUID {
		t.Helper()
		// proof: both persons with their birth dates, older first
		if g == nil || g.Reveal == nil || g.Reveal.PersonID == nil || len(g.Reveal.People) != 2 {
			t.Fatalf("age gap question without both persons in the proof: %+v", g)
		}
		ps := g.Reveal.People
		if ps[0].BirthDate == "" || ps[1].BirthDate == "" || ps[0].BirthDate > ps[1].BirthDate {
			t.Fatalf("proof birth dates: %+v", ps)
		}
		if ps[0].ID == *g.Reveal.PersonID {
			return ps[1].ID
		}
		return ps[0].ID
	}
	// the correct option is the exact gap in years and months
	gapOf := func(a, b uuid.UUID) string {
		x, y := *d.fp(a).birth, *d.fp(b).birth
		if y.Before(x) {
			x, y = y, x
		}
		return ageGapText(family.MonthsBetween(x, y), "de")
	}
	seen := map[string]bool{}
	for i := 0; i < 40; i++ {
		g := genFor(d, tp, monika, uuid.Nil, rng)
		checkGenerated(t, d, g, uuid.Nil, nil)
		o := other(g)
		if o != f.id("bernd") && o != renate || g.Options[g.Correct].De != gapOf(monika, o) {
			t.Fatalf("sibling gap: %s → %s", g.TextDe, g.Options[g.Correct].De)
		}
		if !strings.HasPrefix(g.TextDe, "Wie groß ist der Altersunterschied zwischen Monika Hoffmann und ") ||
			!strings.HasPrefix(g.TextEn, "How big is the age gap between Monika Hoffmann and ") {
			t.Fatalf("wording: %q / %q", g.TextDe, g.TextEn)
		}
		if !strings.HasPrefix(g.Options[g.Correct].De, map[uuid.UUID]string{f.id("bernd"): "3 Jahre", renate: "5 Jahre"}[o]) {
			t.Fatalf("sibling gap years: %s", g.Options[g.Correct].De)
		}
		seen[o.String()] = true
	}
	if len(seen) != 2 {
		t.Fatalf("not both siblings asked: %v", seen)
	}
	// player Bernd is never the partner
	for i := 0; i < 20; i++ {
		if g := genFor(d, tp, monika, f.users["bernd"], rng); other(g) != renate {
			t.Fatal("player as age gap partner")
		}
	}
	// Anja has no siblings: first cousins (Daniel 10, Sabine 6, Thomas 2, Katrin 2, Patrick 4)
	cousins := map[uuid.UUID]bool{f.id("daniel"): true, f.id("sabine"): true, f.id("thomas"): true, f.id("katrin"): true, f.id("patrick"): true}
	for i := 0; i < 20; i++ {
		g := genFor(d, tp, f.id("anja"), uuid.Nil, rng)
		if o := other(g); !cousins[o] || g.Options[g.Correct].De != gapOf(f.id("anja"), o) {
			t.Fatalf("cousin gap: %s → %s", g.TextDe, g.Options[g.Correct].De)
		}
		for _, o := range g.Options {
			if o.De == "gleich alt" {
				t.Fatal("same age as option although no twins")
			}
		}
	}
	// Helga: neither siblings nor cousins → a same-generation relative
	helga := d.fp(f.id("helga"))
	g := genFor(d, tp, helga.p.ID, uuid.Nil, rng)
	if o := d.fp(other(g)); !o.genOK || o.gen != helga.gen || d.label(helga.p.ID, o.p.ID, "de") == "" {
		t.Fatalf("fallback partner %s not a same-generation relative", o.entry.Name)
	}
	if !strings.Contains(g.TextDe, "Wie groß war") || !strings.Contains(g.TextEn, "was the age gap") {
		t.Fatalf("deceased wording: %q / %q", g.TextDe, g.TextEn)
	}
	// private birth date: neither subject nor partner
	f.persons["bernd"].PrivateFields = []string{family.FieldBirthDate}
	d = f.dir()
	if tp.Eligible(d, d.Get(f.id("bernd"))) {
		t.Fatal("age gap despite a private birth date")
	}
	for i := 0; i < 20; i++ {
		if g := genFor(d, tp, monika, uuid.Nil, rng); other(g) != renate {
			t.Fatal("partner with a private birth date")
		}
	}
}

func TestAgeGapText(t *testing.T) {
	for months, want := range map[int][2]string{
		0: {"gleich alt", "same age"}, 1: {"1 Monat", "1 month"}, 5: {"5 Monate", "5 months"}, 12: {"1 Jahr", "1 year"},
		16: {"1 Jahr und 4 Monate", "1 year and 4 months"}, 25: {"2 Jahre und 1 Monat", "2 years and 1 month"}, 36: {"3 Jahre", "3 years"},
	} {
		if de, en := ageGapText(months, "de"), ageGapText(months, "en"); de != want[0] || en != want[1] {
			t.Errorf("%d months: %q / %q", months, de, en)
		}
	}
	// Mike/Ursula: 1960-06-30 → 1961-01-01 is 6 months, not "0 years"
	if m := family.MonthsBetween(time.Date(1960, 6, 30, 0, 0, 0, 0, time.UTC), time.Date(1961, 1, 1, 0, 0, 0, 0, time.UTC)); m != 6 {
		t.Errorf("months between: %d", m)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, months := range []int{0, 1, 6, 70} {
		opts := ageGapOptions(months, rng)
		seen := map[string]bool{}
		for _, o := range opts {
			seen[o.De] = true
		}
		if len(opts) != 4 || len(seen) != 4 || opts[0].De != ageGapText(months, "de") {
			t.Errorf("%d months: options %v", months, opts)
		}
	}
}

func TestFamilyDeceasedRules(t *testing.T) {
	f := newFamFix()
	f.persons["irmgard"].Death = family.PDateOf(fdate(time.Now().AddDate(-2, 0, 0).Format("2006-01-02")))
	d := f.dir()
	rng := rand.New(rand.NewPCG(9, 10))
	helga := d.Get(f.id("helga"))
	for _, key := range []string{"fam_profession", "fam_birthday_month"} {
		if famTemplate(t, key).Eligible(d, helga) {
			t.Fatalf("%s eligible for a deceased person", key)
		}
	}
	g := genFor(d, famTemplate(t, "fam_age"), helga.ID, uuid.Nil, rng)
	if g == nil || !strings.Contains(g.TextDe, "Wie alt wäre") || !strings.Contains(g.TextEn, "would") {
		t.Fatalf("conditional age wording: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_residence"), helga.ID, uuid.Nil, rng)
	if g == nil || !strings.Contains(g.TextDe, "zuletzt gewohnt") {
		t.Fatalf("past residence wording: %+v", g)
	}
	// death < 5 years ago: no death-year question
	if famTemplate(t, "fam_deceased_year").Eligible(d, d.Get(f.id("irmgard"))) {
		t.Fatal("death year asked < 5 years after the death")
	}
	if !famTemplate(t, "fam_deceased_year").Eligible(d, helga) {
		t.Fatal("death year not asked ≥ 5 years after the death")
	}
	g = genFor(d, famTemplate(t, "fam_partner_of"), helga.ID, uuid.Nil, rng)
	if g == nil || g.TextDe != "Mit wem war Helga Brandt verheiratet?" {
		t.Fatalf("deceased partner wording: %+v", g)
	}
}

// Deceased without a known date of death (flag set by staff): same rules as deceased, but no death-year question.
func TestFamilyDeceasedWithoutDate(t *testing.T) {
	f := newFamFix()
	f.persons["juergen"].Deceased = true
	d := f.dir()
	rng := rand.New(rand.NewPCG(11, 12))
	j := d.Get(f.id("juergen"))
	if famTemplate(t, "fam_profession").Eligible(d, j) {
		t.Fatal("profession asked for a deceased person without date")
	}
	if famTemplate(t, "fam_deceased_year").Eligible(d, j) {
		t.Fatal("death year asked without a date of death")
	}
	g := genFor(d, famTemplate(t, "fam_age"), j.ID, uuid.Nil, rng)
	if g == nil || !strings.Contains(g.TextDe, "Wie alt wäre") {
		t.Fatalf("conditional age wording: %+v", g)
	}
	if r := famReveal(d, j.ID); r == nil || r.Died != "†" {
		t.Fatalf("reveal without year: %+v", r)
	}
	// age on the card: the would-be age for the age question, none on the plain card of a deceased person
	if g.Reveal == nil || g.Reveal.Age == nil || g.Reveal.Born == "" {
		t.Fatalf("age question reveal without age: %+v", g.Reveal)
	}
	if r := famReveal(d, j.ID); r.Age != nil {
		t.Fatalf("deceased person with current age: %+v", r)
	}
}

func TestFamilyPrivateAndMinorRules(t *testing.T) {
	f := newFamFix()
	f.persons["klaus"].PrivateFields = []string{family.FieldBirthDate, family.FieldResidence, family.FieldProfession, family.FieldPhoto}
	f.persons["juergen"].Residence = "Geheimstadt"
	f.persons["juergen"].PrivateFields = []string{family.FieldResidence}
	d := f.dir()
	klaus := d.Get(f.id("klaus"))
	for _, key := range []string{"fam_birth_year", "fam_age", "fam_older", "fam_birthday_month", "fam_residence", "fam_profession", "fam_photo_who", "fam_name_photo"} {
		if famTemplate(t, key).Eligible(d, klaus) {
			t.Fatalf("%s eligible despite private field", key)
		}
	}
	for _, r := range d.fam.residences {
		if r == "Geheimstadt" {
			t.Fatal("private residence used as option value")
		}
	}
	// minors: never residence (Finn, 15)
	if famTemplate(t, "fam_residence").Eligible(d, d.Get(f.id("finn"))) {
		t.Fatal("residence question about a minor")
	}
	rv := famReveal(d, f.id("finn"))
	if rv.Residence != "" {
		t.Fatal("minor's residence on the reveal")
	}
	if rv.Born != "" && (rv.Age == nil || *rv.Age < 0) {
		t.Fatalf("living person without age: %+v", rv)
	}
	rv = famReveal(d, f.id("klaus"))
	if rv.Born != "" || rv.Residence != "" || rv.Profession != "" || rv.Image != "" {
		t.Fatalf("private fields on the reveal: %+v", rv)
	}
	// private photo never as photo option
	rng := rand.New(rand.NewPCG(11, 12))
	for i := 0; i < 200; i++ {
		g := GenerateRandom(d, uuid.Nil, GenOpts{Level: hardLevel}, rng, nil, nil)
		if g == nil {
			continue
		}
		for _, o := range g.Options {
			if o.Image == "photos/klaus.jpg" {
				t.Fatal("private photo in options")
			}
		}
		if g.Image == "photos/klaus.jpg" {
			t.Fatal("private photo as question image")
		}
	}
}

func TestFamilyExcludedNeverAppears(t *testing.T) {
	f := newFamFix()
	f.persons["leonie"].Excluded = true
	f.persons["thomas"].Excluded = true
	d := f.dir()
	forbidden := map[uuid.UUID]bool{f.id("leonie"): true, f.id("thomas"): true}
	if famTemplate(t, "fam_count_children").Eligible(d, d.Get(f.id("katrin"))) {
		t.Fatal("count with an excluded person in the proof list")
	}
	rng := rand.New(rand.NewPCG(13, 14))
	player := f.users["sabine"]
	for i := 0; i < 1500; i++ {
		g := GenerateRandom(d, player, GenOpts{Level: hardLevel}, rng, nil, nil)
		if g == nil {
			continue
		}
		checkGenerated(t, d, g, d.PlayerID(player), forbidden)
		if forbidden[g.SubjectID] || forbidden[*g.Reveal.PersonID] {
			t.Fatalf("%s: excluded person as subject/reveal", g.Template)
		}
		all := g.TextDe + g.TextEn
		for _, o := range g.Options {
			all += o.De
		}
		if strings.Contains(all, "Leonie") || strings.Contains(all, "Thomas Hoffmann") {
			t.Fatalf("%s: excluded name in the question: %s", g.Template, all)
		}
	}
}

func TestFamilyPetRules(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(15, 16))
	pets := map[uuid.UUID]bool{f.id("bello"): true, f.id("minka"): true, f.id("rocky"): true, f.id("hansi"): true}
	for _, u := range d.Users {
		if pets[u.ID] {
			t.Fatal("pet among the people of the directory")
		}
	}
	if len(d.Users) != 32 {
		t.Fatalf("people count %d, want 32 (pets excluded)", len(d.Users))
	}
	// pets only as subjects of pet templates (the ones with a pet pool)
	for i := range FamilyTemplates {
		tp := &FamilyTemplates[i]
		if tp.Pool == nil && tp.Eligible(d, d.Get(f.id("bello"))) {
			t.Fatalf("%s eligible for a pet", tp.Key)
		}
	}
	g := genFor(d, famTemplate(t, "fam_pet_name"), f.id("finn"), uuid.Nil, rng)
	if g == nil || g.Options[g.Correct].De != "Bello" || g.TextDe != "Wie heißt Finn Webers Hund?" {
		t.Fatalf("pet name: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_pet_owner"), f.id("minka"), uuid.Nil, rng)
	if g == nil {
		t.Fatal("no pet owner question")
	}
	for i, o := range g.Options {
		if i != g.Correct && (*o.Ref == f.id("monika") || *o.Ref == f.id("klaus")) {
			t.Fatal("second owner as distractor")
		}
	}
}

func TestFamilyPetPhotoQuestions(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(17, 18))
	// mixed species → neutral wording
	g := genFor(d, famTemplate(t, "fam_pet_photo_owner"), f.id("finn"), uuid.Nil, rng)
	if g == nil || g.TextDe != "Welches ist das Tier von Finn Weber?" || g.TextEn != "Which one is Finn Weber's pet?" {
		t.Fatalf("neutral pet photo wording: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_pet_photo_name"), f.id("minka"), uuid.Nil, rng)
	if g == nil || g.TextDe != "Wer ist Minka?" || !g.PhotoOnly {
		t.Fatalf("pet name photo question: %+v", g)
	}
	// all four photos dogs → species wording allowed
	for _, k := range []string{"minka", "hansi"} {
		f.persons[k].Species = "Hund"
	}
	d = f.dir()
	g = genFor(d, famTemplate(t, "fam_pet_photo_owner"), f.id("finn"), uuid.Nil, rng)
	if g == nil || g.TextDe != "Welcher Hund gehört Finn Weber?" {
		t.Fatalf("species wording with 4 dogs: %+v", g)
	}
	// < 4 pets with photos → no pet photo question
	f.persons["hansi"].PhotoKey = ""
	d = f.dir()
	for _, key := range []string{"fam_pet_photo_owner", "fam_pet_photo_name"} {
		tp := famTemplate(t, key)
		for _, s := range subjectsFor(d, tp) {
			if genFor(d, tp, s.ID, uuid.Nil, rng) != nil {
				t.Fatalf("%s with fewer than 4 pet photos", key)
			}
		}
		if tp.Key == "fam_pet_photo_owner" && tp.Eligible(d, d.Get(f.id("finn"))) {
			t.Fatal("pet photo owner question eligible with < 4 pet photos")
		}
	}
}

// A nephew's wife is "Nichte (angeheiratet)" but also his partner: "Partnerin des Neffen" must not single out an
// unmarried partner while a wife is among the options.
func TestLabelSetSpouseIsPartner(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	g := d.fam.g
	nadine := f.id("nadine")
	set := labelSet(g, g.KinshipAll(f.id("bernd"))[nadine], g.Person(nadine))
	if !containsStr(set, "Nichte (angeheiratet)") || !containsStr(set, "Partnerin des Neffen") {
		t.Fatalf("label set of the nephew's wife: %v", set)
	}
}

func TestFamilyKinshipQuestions(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(19, 20))
	n := 0
	for i := 0; i < 200; i++ {
		g := genFor(d, famTemplate(t, "fam_kinship_person"), f.id("lena"), uuid.Nil, rng)
		if g == nil {
			continue
		}
		n++
		// the label must be unique: no distractor has the same relationship to Lena
		correct := *g.Options[g.Correct].Ref
		lab := d.label(f.id("lena"), correct, "de")
		all := d.fam.g.KinshipAll(f.id("lena"))
		neutral := labelSet(d.fam.g, all[correct], nil)
		for i, o := range g.Options {
			if i != g.Correct && d.label(f.id("lena"), *o.Ref, "de") == lab {
				t.Fatalf("two persons with label %s", lab)
			}
			// nor the same relationship in another gender ("der Enkel" with the granddaughter as distractor)
			if k, ok := all[*o.Ref]; i != g.Correct && ok {
				for _, l := range labelSet(d.fam.g, k, nil) {
					if l != "" && containsStr(neutral, l) {
						t.Fatalf("distractor %v shares the relationship %q", *o.Ref, l)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no kinship person question for Lena")
	}
	g := genFor(d, famTemplate(t, "fam_kinship_label"), f.id("mia"), uuid.Nil, rng)
	if g == nil {
		t.Fatal("no kinship label question")
	}
	labels := map[string]bool{}
	for _, o := range g.Options {
		if labels[o.De] {
			t.Fatal("duplicate label")
		}
		labels[o.De] = true
	}
}

func TestFamilyGenerationQuestions(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(21, 22))
	g := genFor(d, famTemplate(t, "fam_generation"), f.id("lena"), uuid.Nil, rng)
	if g == nil || g.Options[g.Correct].De != "Generation der Kinder" {
		t.Fatalf("generation of Lena: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_generation"), f.id("helga"), uuid.Nil, rng)
	if g == nil || g.Options[g.Correct].De != "Generation der Urgroßeltern" {
		t.Fatalf("generation of Helga: %+v", g)
	}
	g = genFor(d, famTemplate(t, "fam_same_generation"), f.id("sabine"), uuid.Nil, rng)
	if g == nil {
		t.Fatal("no same-generation question")
	}
	_, gs, _, _ := d.genInfo(f.id("sabine"))
	for i, o := range g.Options {
		_, gx, _, _ := d.genInfo(*o.Ref)
		if (i == g.Correct) != (gx == gs) {
			t.Fatalf("generation mismatch for option %d", i)
		}
	}
	g = genFor(d, famTemplate(t, "fam_older"), f.id("daniel"), uuid.Nil, rng)
	if g == nil {
		t.Fatal("no older question for Daniel (oldest of generation 3)")
	}
	for i, o := range g.Options {
		if i != g.Correct && !d.fp(*o.Ref).birth.After(*d.fp(f.id("daniel")).birth) {
			t.Fatal("distractor older than the answer")
		}
	}
}

func TestFamilyPlayerMappingRevealAndChosen(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	sabineUser := f.users["sabine"]
	if d.PlayerID(sabineUser) != f.id("sabine") || d.Get(sabineUser).ID != f.id("sabine") {
		t.Fatal("user → person mapping")
	}
	rv := personalizeReveal(d, famReveal(d, f.id("monika")), sabineUser)
	if rv.Kinship != "deine Mutter" || rv.KinshipEn != "your mother" {
		t.Fatalf("kinship to player: %q / %q", rv.Kinship, rv.KinshipEn)
	}
	if rv.Born != "1955" || rv.MaidenName != "Brandt" || !strings.HasPrefix(rv.Partner, "⚭ Klaus Hoffmann, 1978") || len(rv.Parents) != 2 {
		t.Fatalf("family reveal: %+v", rv)
	}
	if rv := famReveal(d, f.id("helga")); rv.Died != "† 2015" {
		t.Fatalf("died: %q", rv.Died)
	}
	de, en := famExplain(d, "fam_mother_of", f.id("lena"), f.id("thomas"))
	if de != "Thomas Hoffmann ist Onkel von Lena Weber." || en != "Thomas Hoffmann is Lena Weber's uncle." {
		t.Fatalf("explain: %q / %q", de, en)
	}
	de, _ = famExplain(d, "fam_maiden_who", f.id("monika"), f.id("ute"))
	if de != "Ute Brandt wurde als „Sommer“ geboren." {
		t.Fatalf("explain maiden: %q", de)
	}
	de, _ = famExplain(d, "fam_pet_owner", f.id("minka"), f.id("finn"))
	if de != "Bello gehört zu Finn Weber." {
		t.Fatalf("explain pet owner: %q", de)
	}
	de, _ = famExplain(d, "fam_pet_photo_owner", f.id("finn"), f.id("minka"))
	if !strings.HasPrefix(de, "Das ist Minka (Katze), Minka gehört ") {
		t.Fatalf("explain pet photo: %q", de)
	}
}

func TestFamilyDistances(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	ds := d.ComputeDistances(f.users["sabine"])
	if ds == nil {
		t.Fatal("no distances for the player")
	}
	for name, want := range map[string]float64{"monika": 1, "lena": 1, "markus": 1, "helga": 2, "mia": 3} {
		if got, ok := ds.Of(f.id(name)); !ok || got != want {
			t.Fatalf("distance Sabine → %s = %v, want %v", name, got, want)
		}
	}
	if got, _ := d.ComputeDistances(f.id("lena")).Of(f.id("juergen")); got != distMaxHops {
		t.Fatalf("unrelated person distance %v, want the cap", got)
	}
	f.rel(family.RelGodparent, "bernd", "lena", nil)
	if f.dir().Fingerprint() == d.Fingerprint() {
		t.Fatal("fingerprint unchanged after a new relation")
	}
}

func TestFamilyQotD(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(23, 24))
	for i := 0; i < 20; i++ {
		g := hardAutogen(d, GenOpts{Level: hardLevel}, rng, func(string) bool { return false }, uuid.Nil)
		if g == nil || !strings.HasPrefix(g.Template, familyPrefix) {
			t.Fatalf("family QotD: %+v", g)
		}
		checkGenerated(t, d, g, uuid.Nil, nil)
	}
	for _, group := range familyHardTemplates {
		for _, k := range group {
			if TemplateByKey(k) == nil {
				t.Fatalf("unknown hard template %s", k)
			}
		}
	}
}

func TestFamilyTrainerFacets(t *testing.T) {
	for _, tp := range FamilyTemplates {
		if FacetOf(tp.Key) == FacetNone {
			t.Errorf("family template %s without facet", tp.Key)
		}
	}
	seen := map[string]bool{}
	for _, fc := range Facets {
		if seen[fc.String()] || ParseFacet(fc.String()) != fc {
			t.Fatalf("facet name %q not unique/parsable", fc.String())
		}
		seen[fc.String()] = true
	}
	f := newFamFix()
	d := f.dir()
	p := (*Knowledge)(nil).Progress(d, f.users["sabine"], false)
	for _, name := range []string{"face", "parents", "partner", "kinship", "dates", "place", "profession", "pets", "name"} {
		if p[name].Total == 0 {
			t.Errorf("family facet %s without askable people: %+v", name, p)
		}
	}
	for _, name := range []string{"department", "title", "manager", "tenure", "code", "spelling"} {
		if _, ok := p[name]; ok {
			t.Errorf("company facet %s in a family tenant", name)
		}
	}
	// knowledge view with the player's user id works on person ids
	v := NewKnowledge(nil).View(d, f.users["sabine"], time.Now())
	if v.TemplateFactor(FacetParents) != 1 {
		t.Fatal("unseen facet factor")
	}
	if BasicsFactor(FacetPartner, 1, v) != 1.5 || BasicsFactor(FacetPets, 1, v) >= 1 {
		t.Fatal("family basics factor")
	}
}

// "Wer ist das?": distractors of the same gender and about the same age whenever the family has enough of them.
func TestFamilyPhotoWhoSimilarAge(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(7, 8))
	tp := famTemplate(t, "fam_photo_who")
	years := func(a, b *famPerson) float64 { return math.Abs(a.birth.Sub(*b.birth).Hours() / 24 / 365.25) }
	checked := 0
	for _, e := range d.Users {
		ref := d.fp(e.ID)
		if ref == nil || ref.birth == nil || ref.entry.PhotoKey == nil || ref.p.IsPet() {
			continue
		}
		near := 0
		for _, x := range d.Users {
			if fx := d.fp(x.ID); x.ID != e.ID && fx != nil && !fx.p.IsPet() && fx.birth != nil && fx.p.Gender == ref.p.Gender && years(fx, ref) <= 5 {
				near++
			}
		}
		if near < 3 {
			continue
		}
		for range 10 {
			g := genFor(d, tp, e.ID, uuid.Nil, rng)
			if g == nil {
				t.Fatalf("no photo question for %s", e.Name)
			}
			for i, o := range g.Options {
				if fx := d.fp(*o.Ref); i != g.Correct && (fx.birth == nil || years(fx, ref) > 5 || fx.p.Gender != ref.p.Gender) {
					t.Fatalf("%s: distractor %s not of similar age/gender", e.Name, fx.entry.Name)
				}
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("fixture has no person with three peers")
	}
}

// Count questions with the same answer (siblings, co-parents) count as seen together.
func TestFamilySeenEquivalents(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	sabine := f.id("sabine")
	sibs := d.siblings(sabine)
	if len(sibs) == 0 {
		t.Fatal("fixture: Sabine without siblings")
	}
	seen := map[string]bool{"fam_count_siblings|" + sabine.String(): true}
	var coParent uuid.UUID
	for _, e := range d.Users {
		if kids := d.fam.g.Children(e.ID); len(kids) > 0 {
			for _, p := range d.fam.g.Parents(kids[0]) {
				if p != e.ID {
					seen["fam_count_children|"+e.ID.String()] = true
					coParent = p
				}
			}
		}
		if coParent != uuid.Nil {
			break
		}
	}
	d.SeenEquivalents(seen)
	for _, s := range sibs {
		if !seen["fam_count_siblings|"+s.String()] {
			t.Fatalf("sibling %s not marked as seen", s)
		}
	}
	if coParent == uuid.Nil || !seen["fam_count_children|"+coParent.String()] {
		t.Fatal("co-parent not marked as seen")
	}
}

// Birth year question: up to BirthYearAgeHintMaxLevel each option carries the age today ("1984 (41)"), later only the year.
func TestFamilyBirthYearAgeHint(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	rng := rand.New(rand.NewPCG(5, 6))
	var subject *store.DirEntry
	for _, e := range d.all {
		if fp := d.fp(e.ID); fp != nil && fp.birth != nil && famTemplate(t, "fam_birth_year").Eligible(d, e) {
			subject = e
			break
		}
	}
	if subject == nil {
		t.Fatal("no subject with birth date")
	}
	birth := *d.fp(subject.ID).birth
	for _, c := range []struct {
		level int
		hint  bool
	}{{1, true}, {BirthYearAgeHintMaxLevel, true}, {BirthYearAgeHintMaxLevel + 1, false}} {
		var g *Generated
		for i := 0; i < 30 && g == nil; i++ {
			if x, ok := Generate(d, famTemplate(t, "fam_birth_year"), subject, uuid.Nil, Tier(c.level), GenOpts{Level: c.level}, rng); ok {
				g = x
			}
		}
		if g == nil {
			t.Fatalf("level %d: no question", c.level)
		}
		want := strconv.Itoa(birth.Year())
		if c.hint {
			want += " (" + strconv.Itoa(family.YearsBetween(birth, time.Now())) + ")"
		}
		if got := g.Options[g.Correct].De; got != want {
			t.Fatalf("level %d: correct option %q, want %q", c.level, got, want)
		}
	}
}

// TestFamilyCountNeedsAllVisible: count questions only when the viewer may see every counted person (the reveal
// lists them all) – one hidden child of Monika → no "Wie viele Kinder hat Monika?" for that viewer.
func TestFamilyCountNeedsAllVisible(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	tmpl := famTemplate(t, "fam_count_children")
	monika := f.id("monika")
	if !tmpl.Eligible(d, d.Get(monika)) {
		t.Fatal("Monika's children all visible: count question expected")
	}
	hidden := d.fam.g.Children(monika)[0]
	vd := newFamilyDirectoryAt(d.fam.g, d.fam.now, func(id uuid.UUID) bool { return id == hidden })
	if tmpl.Eligible(vd, vd.Get(monika)) {
		t.Fatal("count question although one child is hidden from the viewer")
	}
}

// Own questions about the living ("Who drives a Mazda?"): random wrong answers never offer deceased persons;
// for a deceased answer person they may.
func TestPersonalDistractorSkipsDeceased(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	ref := d.byID[f.id("monika")]
	dead := map[uuid.UUID]bool{f.id("helga"): true, f.id("werner"): true, f.id("irmgard"): true, f.id("otto"): true}
	for i := 0; i < 300; i++ {
		used := map[uuid.UUID]bool{ref.ID: true}
		for j := 0; j < 3; j++ {
			p := personalDistractor(d, used, nil, nil, ref)
			if p == nil {
				t.Fatal("no distractor")
			}
			if dead[p.ID] {
				t.Fatalf("deceased %s offered for a living answer person", p.Name)
			}
			used[p.ID] = true
		}
	}
	// deceased answer person: deceased candidates stay possible
	seen := false
	dref := d.byID[f.id("helga")]
	for i := 0; i < 300 && !seen; i++ {
		if p := personalDistractor(d, map[uuid.UUID]bool{dref.ID: true}, nil, nil, dref); p != nil && dead[p.ID] {
			seen = true
		}
	}
	if !seen {
		t.Error("deceased answer person: no deceased distractor in 300 draws")
	}
}
