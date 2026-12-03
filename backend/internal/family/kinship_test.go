package family

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fixture struct {
	ids     map[string]uuid.UUID
	persons []Person
	rels    []Relation
}

func newFixture() *fixture { return &fixture{ids: map[string]uuid.UUID{}} }

func (f *fixture) person(name, gender string, birth int, dead bool) {
	id := uuid.New()
	f.ids[name] = id
	p := Person{ID: id, Kind: KindPerson, GivenName: name, Gender: gender}
	if birth > 0 {
		b := time.Date(birth, 6, 1, 0, 0, 0, 0, time.UTC)
		p.Birth = PDateOf(&b)
	}
	if dead {
		d := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
		p.Death = PDateOf(&d)
	}
	f.persons = append(f.persons, p)
}

func (f *fixture) pet(name, species string) {
	id := uuid.New()
	f.ids[name] = id
	f.persons = append(f.persons, Person{ID: id, Kind: KindPet, GivenName: name, Species: species, Gender: GenderNeutral})
}

func (f *fixture) rel(kind, a, b string, mod ...func(*Relation)) {
	r := Normalize(Relation{ID: uuid.New(), Kind: kind, A: f.ids[a], B: f.ids[b]})
	for _, m := range mod {
		m(&r)
	}
	f.rels = append(f.rels, Normalize(r))
}

func married(r *Relation) { r.Married = true }
func former(r *Relation)  { r.Status = StatusFormer }
func half(r *Relation)    { r.Half = true }

func (f *fixture) parents(child string, parents ...string) {
	for _, p := range parents {
		f.rel(RelParent, p, child)
	}
}

// demoSubset: the fixture of design §3.4 (subset of the demo family).
func demoSubset() *fixture {
	f := newFixture()
	f.person("Helga", "f", 1931, true)
	f.person("Werner", "m", 1928, true)
	f.person("Monika", "f", 1955, false)
	f.person("Bernd", "m", 1958, false)
	f.person("Klaus", "m", 1953, false)
	f.person("Jürgen", "m", 1952, false)
	f.person("Ute", "f", 1960, false)
	f.person("Sabine", "f", 1980, false)
	f.person("Thomas", "m", 1983, false)
	f.person("Daniel", "m", 1975, false)
	f.person("Anja", "f", 1986, false)
	f.person("Markus", "m", 1978, false)
	f.person("Julia", "f", 1985, false)
	f.person("Felix", "m", 1984, false)
	f.person("Stefan", "m", 1982, false)
	f.person("Lena", "f", 2008, false)
	f.person("Finn", "m", 2011, false)
	f.person("Mia", "f", 2014, false)
	f.person("Paul", "m", 2016, false)
	f.pet("Bello", "Hund")

	f.rel(RelPartner, "Helga", "Werner", married)
	f.parents("Monika", "Helga", "Werner")
	f.parents("Bernd", "Helga", "Werner")
	f.rel(RelPartner, "Monika", "Klaus", married)
	f.parents("Sabine", "Monika", "Klaus")
	f.parents("Thomas", "Monika", "Klaus")
	f.rel(RelPartner, "Monika", "Jürgen", married, former)
	f.parents("Daniel", "Monika", "Jürgen")
	f.rel(RelPartner, "Bernd", "Ute", married)
	f.parents("Anja", "Bernd", "Ute")
	f.rel(RelPartner, "Sabine", "Markus", married)
	f.parents("Lena", "Sabine", "Markus")
	f.parents("Finn", "Sabine", "Markus")
	f.rel(RelPartner, "Thomas", "Julia", married)
	f.parents("Mia", "Thomas", "Julia")
	f.rel(RelPartner, "Anja", "Felix", married)
	f.parents("Paul", "Anja", "Felix")
	f.rel(RelSibling, "Markus", "Stefan")
	f.rel(RelGodparent, "Ute", "Sabine")
	f.rel(RelOwner, "Finn", "Bello")
	return f
}

func (f *fixture) graph() *Graph { return New(f.persons, f.rels) }

func TestKinshipTable(t *testing.T) {
	f := demoSubset()
	g := f.graph()
	cases := []struct{ a, b, de, en string }{
		{"Lena", "Sabine", "Mutter", "mother"},
		{"Lena", "Monika", "Großmutter", "grandmother"},
		{"Lena", "Helga", "Urgroßmutter", "great-grandmother"},
		{"Lena", "Thomas", "Onkel", "uncle"},
		{"Lena", "Mia", "Cousine", "first cousin"},
		{"Lena", "Paul", "Cousin 2. Grades", "second cousin"},
		{"Lena", "Anja", "Tante 2. Grades (Cousine der Eltern)", "first cousin once removed"},
		{"Lena", "Daniel", "Onkel", "uncle"},
		{"Sabine", "Daniel", "Halbbruder", "half-brother"},
		{"Sabine", "Thomas", "Bruder", "brother"},
		{"Daniel", "Klaus", "Stiefvater", "stepfather"},
		{"Klaus", "Daniel", "Stiefsohn", "stepson"},
		{"Sabine", "Markus", "Ehemann", "husband"},
		{"Monika", "Jürgen", "Ex-Mann", "ex-husband"},
		{"Markus", "Monika", "Schwiegermutter", "mother-in-law"},
		{"Monika", "Markus", "Schwiegersohn", "son-in-law"},
		{"Thomas", "Markus", "Schwager", "brother-in-law"},
		{"Markus", "Thomas", "Schwager", "brother-in-law"},
		{"Stefan", "Markus", "Bruder", "brother"},
		{"Lena", "Stefan", "Onkel", "uncle"},
		{"Lena", "Finn", "Bruder", "brother"},
		{"Sabine", "Ute", "Patentante", "godmother"},
		{"Ute", "Sabine", "Patenkind", "godchild"},
		{"Finn", "Bello", "Haustier (Hund)", "pet (dog)"},
		{"Bello", "Finn", "Besitzer", "owner"},
		{"Helga", "Paul", "Urenkel", "great-grandson"},
		{"Markus", "Helga", "Großmutter (angeheiratet)", "grandmother by marriage"},
		{"Lena", "Ute", "Großtante (angeheiratet)", "great-aunt by marriage"},
	}
	for _, c := range cases {
		k, ok := g.Kinship(f.ids[c.a], f.ids[c.b])
		if !ok {
			t.Errorf("%s → %s: no relation, want %q", c.a, c.b, c.de)
			continue
		}
		b := g.Person(f.ids[c.b])
		if got := g.Label(k, "de", b); got != c.de {
			t.Errorf("%s → %s (de): got %q, want %q (%+v)", c.a, c.b, got, c.de, k)
		}
		if got := g.Label(k, "en", b); got != c.en {
			t.Errorf("%s → %s (en): got %q, want %q", c.a, c.b, got, c.en)
		}
	}
	// Sabine → Ute: godmother, also aunt by marriage
	k, _ := g.Kinship(f.ids["Sabine"], f.ids["Ute"])
	if len(k.Also) != 1 || g.Label(k.Also[0], "de", g.Person(f.ids["Ute"])) != "Tante (angeheiratet)" {
		t.Errorf("Sabine → Ute also: %+v", k.Also)
	}
	// Lena → Daniel: uncle (half), also? no. Possessive form
	if got := g.LabelYour(k, "de", g.Person(f.ids["Ute"])); got != "deine Patentante" {
		t.Errorf("LabelYour: %q", got)
	}
	for _, c := range [][2]string{{"Jürgen", "Lena"}, {"Helga", "Stefan"}, {"Lena", "Bello"}, {"Bello", "Lena"}} {
		if k, ok := g.Kinship(f.ids[c[0]], f.ids[c[1]]); ok {
			t.Errorf("%s → %s: want no relation, got %+v", c[0], c[1], k)
		}
	}
}

func TestNeutralLabels(t *testing.T) {
	f := newFixture()
	f.person("P", "x", 1950, false)
	f.person("C", "x", 1980, false)
	f.person("C2", "x", 1982, false)
	f.person("G", "x", 2010, false)
	f.parents("C", "P")
	f.parents("C2", "P")
	f.parents("G", "C")
	g := f.graph()
	want := map[[2]string]string{
		{"C", "P"}: "Elternteil", {"P", "C"}: "Kind", {"P", "G"}: "Enkelkind", {"C", "C2"}: "Geschwister",
		{"G", "C2"}: "Onkel oder Tante", {"C2", "G"}: "Neffe oder Nichte", {"G", "P"}: "Großelternteil",
	}
	for pair, w := range want {
		if got := g.LabelOf(f.ids[pair[0]], f.ids[pair[1]], "de"); got != w {
			t.Errorf("%v: got %q want %q", pair, got, w)
		}
	}
	if got := g.LabelOf(f.ids["G"], f.ids["C2"], "en"); got != "aunt or uncle" {
		t.Errorf("en neutral: %q", got)
	}
}

func TestLongLabels(t *testing.T) {
	for _, c := range []struct {
		u, d int
		g    string
		de   string
		en   string
	}{
		{4, 0, "m", "Ur-Urgroßvater", "great-great-grandfather"},
		{5, 0, "f", "Ur-Ur-Urgroßmutter", "great-great-great-grandmother"},
		{0, 3, "f", "Urenkelin", "great-granddaughter"},
		{0, 4, "m", "Ur-Urenkel", "great-great-grandson"},
		{3, 1, "f", "Großtante", "great-aunt"},
		{1, 3, "m", "Großneffe", "great-nephew"},
		{4, 1, "m", "Urgroßonkel", "great-great-uncle"},
		{3, 3, "f", "Cousine 2. Grades", "second cousin"},
		{4, 2, "m", "Cousin 1. Grades, 2× entfernt", "first cousin twice removed"},
	} {
		if got := BloodLabel(c.u, c.d, false, "de", c.g); got != c.de {
			t.Errorf("(%d,%d) de: %q want %q", c.u, c.d, got, c.de)
		}
		if got := BloodLabel(c.u, c.d, false, "en", c.g); got != c.en {
			t.Errorf("(%d,%d) en: %q want %q", c.u, c.d, got, c.en)
		}
	}
}

func TestStepSiblingAndUnmarried(t *testing.T) {
	f := newFixture()
	f.person("Mom", "f", 1960, false)
	f.person("Dad", "m", 1958, false)
	f.person("NewP", "m", 1959, false)
	f.person("Kid", "f", 1990, false)
	f.person("OtherKid", "m", 1992, false)
	f.person("Gf", "m", 1991, false)
	f.parents("Kid", "Mom", "Dad")
	f.parents("OtherKid", "NewP")
	f.rel(RelPartner, "Mom", "NewP", married)
	f.rel(RelPartner, "Kid", "Gf") // unmarried
	g := f.graph()
	check := func(a, b, want string) {
		t.Helper()
		if got := g.LabelOf(f.ids[a], f.ids[b], "de"); got != want {
			t.Errorf("%s → %s: %q want %q", a, b, got, want)
		}
	}
	check("Kid", "OtherKid", "Stiefbruder")
	check("Kid", "NewP", "Stiefvater")
	check("Kid", "Gf", "Partner")
	check("Mom", "Gf", "Partner der Tochter")
	check("Gf", "Mom", "Mutter der Partnerin")
	if got := g.LabelOf(f.ids["Mom"], f.ids["Gf"], "en"); got != "daughter's partner" {
		t.Errorf("en unmarried: %q", got)
	}
}

func TestNoRedundantStepLabels(t *testing.T) {
	f := demoSubset()
	g := f.graph()
	for _, c := range [][2]string{{"Sabine", "Klaus"}, {"Klaus", "Sabine"}, {"Sabine", "Thomas"}, {"Lena", "Markus"}} {
		k, _ := g.Kinship(f.ids[c[0]], f.ids[c[1]])
		if len(k.Also) != 0 {
			t.Errorf("%s → %s: unexpected also %+v", c[0], c[1], k.Also)
		}
	}
}

func TestValidate(t *testing.T) {
	f := demoSubset()
	f.person("Solo", "m", 1990, false)
	f.person("Solo2", "f", 1992, false)
	g := f.graph()
	id := f.ids
	vcode := func(r Relation, opts ValidateOpts) string {
		_, err := g.Validate(Normalize(r), opts)
		var ve *ValidationError
		if errors.As(err, &ve) {
			return ve.Code
		}
		return ""
	}
	cases := []struct {
		name string
		r    Relation
		want string
	}{
		{"third parent", Relation{Kind: RelParent, A: id["Stefan"], B: id["Lena"]}, ErrTooManyParents},
		{"cycle", Relation{Kind: RelParent, A: id["Lena"], B: id["Helga"]}, ErrCycle},
		{"cycle grandchild", Relation{Kind: RelParent, A: id["Paul"], B: id["Felix"]}, ErrCycle},
		{"exists", Relation{Kind: RelParent, A: id["Sabine"], B: id["Lena"]}, ErrRelationExists},
		{"partner exists other status", Relation{Kind: RelPartner, A: id["Jürgen"], B: id["Monika"], Married: true}, ErrRelationExists},
		{"use parents", Relation{Kind: RelSibling, A: id["Lena"], B: id["Solo"]}, ErrUseParents},
		{"pet partner", Relation{Kind: RelPartner, A: id["Solo"], B: id["Bello"]}, ErrPetRelation},
		{"pet parent", Relation{Kind: RelParent, A: id["Bello"], B: id["Solo"]}, ErrPetRelation},
		{"owner of person", Relation{Kind: RelOwner, A: id["Solo"], B: id["Solo2"]}, ErrInvalidKind},
		{"parent younger than child", Relation{Kind: RelParent, A: id["Solo2"], B: id["Solo"]}, ErrParentTooYoung},
		{"sibling ok", Relation{Kind: RelSibling, A: id["Solo"], B: id["Solo2"]}, ""},
		{"owner ok", Relation{Kind: RelOwner, A: id["Lena"], B: id["Bello"]}, ""},
	}
	for _, c := range cases {
		if got := vcode(c.r, ValidateOpts{}); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	if got := vcode(Relation{Kind: RelParent, A: id["Solo2"], B: id["Solo"]}, ValidateOpts{Force: true}); got != ErrParentTooYoung {
		t.Errorf("force must not override the hard age rule: %q", got)
	}
	// Klaus is married (current): no second marriage, also not forced; a former marriage or an unmarried partner is fine
	if got := vcode(Relation{Kind: RelPartner, A: id["Klaus"], B: id["Solo2"], Married: true}, ValidateOpts{Force: true}); got != ErrAlreadyMarried {
		t.Errorf("already married: %q", got)
	}
	if got := vcode(Relation{Kind: RelPartner, A: id["Klaus"], B: id["Solo2"], Married: true, Status: StatusFormer}, ValidateOpts{}); got != "" {
		t.Errorf("former marriage: %q", got)
	}
}

func TestGraphIgnoresPetKinship(t *testing.T) {
	f := newFixture()
	f.person("A", "f", 1980, false)
	f.pet("Rex", "Hund")
	f.rel(RelParent, "A", "Rex") // invalid: must be ignored
	g := f.graph()
	if len(g.Children(f.ids["A"])) != 0 {
		t.Fatal("pet parent edge must be ignored")
	}
	if _, ok := g.Generation(f.ids["Rex"]); ok {
		t.Error("pets have no generation")
	}
	if _, ok := g.DistAll(f.ids["A"])[f.ids["Rex"]]; ok {
		t.Error("DistAll must skip pets")
	}
}

func TestGenerationsDistAndAccessors(t *testing.T) {
	f := demoSubset()
	g := f.graph()
	gen := func(n string) int {
		v, ok := g.Generation(f.ids[n])
		if !ok {
			t.Fatalf("no generation for %s", n)
		}
		return v
	}
	if gen("Helga") != 0 || gen("Monika") != 1 || gen("Klaus") != 1 || gen("Jürgen") != 1 || gen("Sabine") != 2 ||
		gen("Markus") != 2 || gen("Stefan") != 2 || gen("Lena") != 3 || gen("Paul") != 3 {
		t.Errorf("generations wrong: Helga %d Monika %d Sabine %d Stefan %d Lena %d", gen("Helga"), gen("Monika"), gen("Sabine"), gen("Stefan"), gen("Lena"))
	}
	d := g.DistAll(f.ids["Lena"])
	want := map[string]int{"Lena": 0, "Sabine": 1, "Finn": 2, "Monika": 2, "Thomas": 3, "Stefan": 3, "Mia": 4, "Paul": 6}
	for n, w := range want {
		if d[f.ids[n]] != w {
			t.Errorf("Dist Lena→%s = %d, want %d", n, d[f.ids[n]], w)
		}
	}
	if _, ok := d[f.ids["Jürgen"]]; ok {
		t.Error("Jürgen must be unrelated to Lena")
	}
	sibs := g.Siblings(f.ids["Sabine"])
	if len(sibs) != 2 {
		t.Fatalf("Sabine siblings: %+v", sibs)
	}
	for _, s := range sibs {
		if (s.ID == f.ids["Daniel"]) != s.Half {
			t.Errorf("half flag wrong for %v", s)
		}
	}
	if n := len(g.Grandchildren(f.ids["Monika"])); n != 3 {
		t.Errorf("Monika grandchildren: %d", n)
	}
	if c := g.Cousins(f.ids["Lena"], 1); len(c) != 1 || c[0] != f.ids["Mia"] {
		t.Errorf("Lena cousins: %v", c)
	}
	if c := g.Cousins(f.ids["Lena"], 2); len(c) != 1 || c[0] != f.ids["Paul"] {
		t.Errorf("Lena second cousins: %v", c)
	}
}

func TestVersionChangesWithEdges(t *testing.T) {
	f := demoSubset()
	g1 := f.graph()
	f.rel(RelGodparent, "Stefan", "Finn")
	g2 := f.graph()
	if g1.Version() == g2.Version() {
		t.Error("version must change on a new edge")
	}
	if _, ok := g1.Kinship(f.ids["Finn"], f.ids["Stefan"]); !ok {
		t.Fatal("Finn → Stefan (uncle) expected")
	}
	k, _ := g2.Kinship(f.ids["Finn"], f.ids["Stefan"])
	if len(k.Also) != 1 || k.Also[0].Direct != DirectGodparent {
		t.Errorf("new graph must see the godparent edge: %+v", k)
	}
}

func TestValidatePerson(t *testing.T) {
	today := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	future := today.AddDate(0, 0, 2)
	p := Person{GivenName: "A", Kind: KindPerson, Gender: "m", Death: PDateOf(&future)}
	if errs := ValidatePerson(p, today); len(errs) != 1 || errs[0] != "death_in_future" {
		t.Errorf("death in future: %v", errs)
	}
	if errs := ValidatePerson(Person{Kind: KindPerson, Gender: "q"}, today); len(errs) != 2 {
		t.Errorf("missing name + gender: %v", errs)
	}
}

// "your …" with a genitive phrase puts the possessive inside ("Vater deiner Partnerin", not "dein Vater der
// Partnerin"); unmarried partners don't become in-laws.
func TestLabelYourGenitive(t *testing.T) {
	f := newFixture()
	f.person("jonas", GenderMale, 1980, false)
	f.person("mia", GenderFemale, 1987, false)
	f.person("bernd", GenderMale, 1951, false)
	f.person("lukas", GenderMale, 1985, false)
	f.person("greta", GenderFemale, 1986, false)
	f.rel(RelPartner, "jonas", "mia")
	f.parents("mia", "bernd")
	f.parents("lukas", "bernd")
	f.rel(RelPartner, "lukas", "greta")
	g := New(f.persons, f.rels)
	label := func(a, b string) string {
		k, ok := g.Kinship(f.ids[a], f.ids[b])
		if !ok {
			return ""
		}
		return g.LabelYour(k, "de", g.Person(f.ids[b]))
	}
	if got := label("jonas", "bernd"); got != "Vater deiner Partnerin" {
		t.Errorf("father of partner: %q", got)
	}
	if got := label("mia", "greta"); got != "Partnerin deines Bruders" {
		t.Errorf("brother's partner: %q", got)
	}
	if got := label("jonas", "mia"); got != "deine Partnerin" {
		t.Errorf("partner: %q", got)
	}
}

// TestCoSiblingInLaw: "Schwippschwager" – the husband of my wife's sister, the brother of my sister's husband
// (two current marriages apart); not for former marriages or unmarried couples.
func TestCoSiblingInLaw(t *testing.T) {
	f := newFixture()
	for _, p := range []struct{ n, g string }{{"Mama", "f"}, {"Papa", "m"}, {"Anna", "f"}, {"Berta", "f"}, {"Max", "m"},
		{"Udo", "m"}, {"Oma", "f"}, {"Opa", "m"}, {"Tom", "m"}, {"Tim", "m"}, {"Ex", "m"}} {
		f.person(p.n, p.g, 0, false)
	}
	f.parents("Anna", "Mama", "Papa")
	f.parents("Berta", "Mama", "Papa")
	f.rel(RelPartner, "Max", "Anna", married)  // Max ⚭ Anna
	f.rel(RelPartner, "Udo", "Berta", married) // Udo ⚭ Berta → Udo is Max's Schwippschwager
	f.parents("Tom", "Oma", "Opa")
	f.parents("Tim", "Oma", "Opa")
	f.rel(RelPartner, "Tom", "Anna", married, former) // former marriage: no Schwippschwager via Tom
	g := f.graph()
	label := func(a, b, lang string) string {
		k, ok := g.Kinship(f.ids[a], f.ids[b])
		if !ok {
			return ""
		}
		return g.Label(k, lang, g.Persons[f.ids[b]])
	}
	cases := []struct{ a, b, de, en string }{
		{"Max", "Udo", "Schwippschwager", "sister-in-law's husband"},
		{"Udo", "Max", "Schwippschwager", "sister-in-law's husband"},
		{"Berta", "Max", "Schwager", "brother-in-law"}, // the sister's husband stays a Schwager
		{"Max", "Tim", "", ""},                         // brother of a former husband: nothing
	}
	for _, c := range cases {
		if got := label(c.a, c.b, "de"); got != c.de {
			t.Errorf("%s → %s: de %q, want %q", c.a, c.b, got, c.de)
		}
		if got := label(c.a, c.b, "en"); got != c.en {
			t.Errorf("%s → %s: en %q, want %q", c.a, c.b, got, c.en)
		}
	}
	// the explanation: the chain of persons, step by step
	name := func(id uuid.UUID) string { return g.Persons[id].GivenName }
	all := func(uuid.UUID) bool { return true }
	if got := g.PathText(g.Path(f.ids["Max"], f.ids["Udo"], MaxSteps, all), "de", name); got != "Max → Ehefrau Anna → Schwester Berta → Ehemann Udo" {
		t.Errorf("path de: %q", got)
	}
	if got := g.PathText(g.Path(f.ids["Max"], f.ids["Udo"], MaxSteps, all), "en", name); got != "Max → wife Anna → sister Berta → husband Udo" {
		t.Errorf("path en: %q", got)
	}
	if p := g.Path(f.ids["Max"], f.ids["Udo"], MaxSteps, func(id uuid.UUID) bool { return id != f.ids["Berta"] }); p != nil {
		t.Errorf("path through an invisible person: %v", p)
	}
	// the other path: brother of my sister's husband
	f2 := newFixture()
	for _, p := range []struct{ n, g string }{{"Mama", "f"}, {"Papa", "m"}, {"Lisa", "f"}, {"Jana", "f"}, {"Oma", "f"}, {"Opa", "m"}, {"Kai", "m"}, {"Leo", "m"}} {
		f2.person(p.n, p.g, 0, false)
	}
	f2.parents("Lisa", "Mama", "Papa")
	f2.parents("Jana", "Mama", "Papa")
	f2.parents("Kai", "Oma", "Opa")
	f2.parents("Leo", "Oma", "Opa")
	f2.rel(RelPartner, "Kai", "Jana", married) // Jana ⚭ Kai → Kai's brother Leo is Lisa's Schwippschwager
	g2 := f2.graph()
	k, ok := g2.Kinship(f2.ids["Lisa"], f2.ids["Leo"])
	if !ok || k.Affinal != AffCoSiblingInLaw {
		t.Fatalf("Lisa → Leo: %+v %v", k, ok)
	}
	leo := g2.Persons[f2.ids["Leo"]]
	if de, en := g2.Label(k, "de", leo), g2.Label(k, "en", leo); de != "Schwippschwager" || en != "brother-in-law's brother" {
		t.Errorf("Lisa → Leo: %q / %q", de, en)
	}
}
