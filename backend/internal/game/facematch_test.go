package game

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/photocolor"
	"github.com/teamguess/backend/internal/store"
)

func person(given, surname string) store.DirEntry {
	g, s, k := given, surname, "photo/"+given+".jpg"
	return store.DirEntry{ID: uuid.New(), Name: given + " " + surname, GivenName: &g, Surname: &s, PhotoKey: &k}
}

// Precedence of the effective gender: override > confident photo estimate > first name > unknown.
func TestResolveGenderPrecedence(t *testing.T) {
	cases := []struct{ override, photo, name, want, src string }{
		{"f", "m", "m", "f", store.GenderSrcOverride},
		{"x", "m", "m", "x", store.GenderSrcOverride}, // explicit "unknown" also wins
		{"", "f", "m", "f", store.GenderSrcPhoto},
		{"", "", "m", "m", store.GenderSrcName},
		{"", "", "x", "x", store.GenderSrcUnknown},
		{"", "", "", "x", store.GenderSrcUnknown},
	}
	for _, c := range cases {
		g, src := store.ResolveGender(c.override, c.photo, c.name)
		if g != c.want || src != c.src {
			t.Errorf("ResolveGender(%q,%q,%q) = %q/%q, want %q/%q", c.override, c.photo, c.name, g, src, c.want, c.src)
		}
	}
	// only confident photo estimates count
	low := &store.PhotoTraits{Gender: "f", GenderConf: 0.6}
	high := &store.PhotoTraits{Gender: "f", GenderConf: 0.95}
	if low.ConfidentGender() != "" || high.ConfidentGender() != "f" || (*store.PhotoTraits)(nil).ConfidentGender() != "" {
		t.Fatal("confident gender threshold")
	}
}

// Directory: name inference, override, and a confident photo estimate (company) set the effective gender.
func TestDirectoryEffectiveGender(t *testing.T) {
	peter, kim, anna, sam := person("Peter", "A"), person("Kim", "B"), person("Anna", "C"), person("Sam", "D")
	m := "m"
	anna.GenderOverride = &m // admin corrected
	d := NewDirectory([]store.DirEntry{peter, kim, anna, sam})
	if d.Get(peter.ID).Gender != "m" || d.Get(kim.ID).Gender != "x" || d.Get(anna.ID).Gender != "m" {
		t.Fatalf("genders: %q %q %q", d.Get(peter.ID).Gender, d.Get(kim.ID).Gender, d.Get(anna.ID).Gender)
	}
	d.AttachTraits(map[uuid.UUID]store.PhotoTraits{
		kim.ID:   {Gender: "f", GenderConf: 0.9},  // photo beats the (unknown) name
		peter.ID: {Gender: "f", GenderConf: 0.9},  // photo beats the name too
		anna.ID:  {Gender: "f", GenderConf: 0.99}, // but never the override
		sam.ID:   {Gender: "f", GenderConf: 0.55}, // not confident → name (unknown)
	})
	if d.Get(kim.ID).Gender != "f" || d.Get(peter.ID).Gender != "f" || d.Get(anna.ID).Gender != "m" || d.Get(sam.ID).Gender != "x" {
		t.Fatalf("after traits: kim %q peter %q anna %q sam %q", d.Get(kim.ID).Gender, d.Get(peter.ID).Gender, d.Get(anna.ID).Gender, d.Get(sam.ID).Gender)
	}
}

// Person questions prefer distractors of the subject's gender and fall back to everyone if too few.
func TestPickPeoplePrefersSameGender(t *testing.T) {
	var entries []store.DirEntry
	for _, n := range []string{"Peter", "Hans", "Klaus", "Jürgen", "Michael", "Thomas"} {
		entries = append(entries, person(n, "M"+n))
	}
	for _, n := range []string{"Anna", "Julia", "Sabine", "Petra", "Laura", "Maria"} {
		entries = append(entries, person(n, "F"+n))
	}
	d := NewDirectory(entries)
	for seed := uint64(0); seed < 50; seed++ {
		b := &builder{d: d, subject: d.Get(entries[0].ID), player: uuid.New(), level: 1, tier: 1, rng: rand.New(rand.NewPCG(seed, 2))}
		people := b.pickPeople(b.subject, nil, 3)
		if len(people) != 4 {
			t.Fatal("no options")
		}
		for _, p := range people {
			if p.Gender != "m" {
				t.Fatalf("seed %d: distractor %s is not male", seed, p.Name)
			}
		}
		// photo → name question for a woman
		g, ok := Generate(d, TemplateByKey("photo_who"), d.Get(entries[7].ID), uuid.New(), 1, GenOpts{Level: 1}, rand.New(rand.NewPCG(seed, 3)))
		if !ok {
			t.Fatal("photo_who")
		}
		for _, o := range g.Options {
			if d.Get(*o.Ref).Gender != "f" {
				t.Fatalf("photo_who option %s is not female", o.De)
			}
		}
	}
	// only two other men → no question (never a mixed set)
	few := []store.DirEntry{person("Peter", "A"), person("Hans", "B"), person("Klaus", "C"), person("Anna", "D"), person("Julia", "E")}
	d2 := NewDirectory(few)
	b := &builder{d: d2, subject: d2.Get(few[0].ID), player: uuid.New(), level: 1, tier: 1, rng: rand.New(rand.NewPCG(1, 1))}
	if people := b.pickPeople(b.subject, nil, 3); people != nil {
		t.Fatalf("too few men must give no question, got %d options", len(people))
	}
	// unknown gender (ambiguous first name): distractors only among other unknowns, never known men/women
	mixed := []store.DirEntry{person("Kim", "A"), person("Sascha", "B"), person("Andrea", "C"), person("Peter", "D"),
		person("Hans", "E"), person("Klaus", "F"), person("Anna", "G"), person("Julia", "H"), person("Petra", "I")}
	d3 := NewDirectory(mixed)
	b = &builder{d: d3, subject: d3.Get(mixed[0].ID), player: uuid.New(), level: 1, tier: 1, rng: rand.New(rand.NewPCG(1, 1))}
	if people := b.pickPeople(b.subject, nil, 3); people != nil {
		t.Fatalf("unknown subject with only two other unknowns must give no question, got %d options", len(people))
	}
	d4 := NewDirectory(append(mixed, person("Chris", "J")))
	for seed := uint64(0); seed < 20; seed++ {
		b = &builder{d: d4, subject: d4.Get(mixed[0].ID), player: uuid.New(), level: 1, tier: 1, rng: rand.New(rand.NewPCG(seed, 1))}
		people := b.pickPeople(b.subject, nil, 3)
		if len(people) != 4 {
			t.Fatal("unknown subject with three other unknowns: no options")
		}
		for _, p := range people {
			if knownGender(p) != "" {
				t.Fatalf("seed %d: %s (%s) among unknown-gender options", seed, p.Name, p.Gender)
			}
		}
	}
}

// Photo traits: people in the same/adjacent age bracket rank in the similar pool, others don't.
func TestSamePeoplePoolUsesTraits(t *testing.T) {
	subject, sameAge, nextAge, old := person("Peter", "Aaa"), person("Hans", "Bbb"), person("Klaus", "Ccc"), person("Otto", "Ddd")
	d := NewDirectory([]store.DirEntry{subject, sameAge, nextAge, old})
	d.AttachTraits(map[uuid.UUID]store.PhotoTraits{
		subject.ID: {AgeBracket: "30-39"}, sameAge.ID: {AgeBracket: "30-39"}, nextAge.ID: {AgeBracket: "40-49"}, old.ID: {AgeBracket: "70+"},
	})
	b := &builder{d: d, subject: d.Get(subject.ID), level: 12, tier: Tier(12), rng: rand.New(rand.NewPCG(1, 1))}
	pool := b.samePeoplePool(b.subject)
	in := map[uuid.UUID]int{}
	for i, e := range pool {
		in[e.ID] = i + 1
	}
	// adjacent bracket alone (0.3) stays below the pool threshold, combined with other closeness it counts
	if in[sameAge.ID] != 1 || in[nextAge.ID] != 0 || in[old.ID] != 0 {
		t.Fatalf("pool order: %v", in)
	}
	if traitSimilarity(d.Get(subject.ID), d.Get(old.ID)) != 0 || traitSimilarity(d.Get(subject.ID), d.Get(nextAge.ID)) != 0.5 {
		t.Fatal("trait similarity")
	}
}

// Look-alike score: 67 % age bracket, 33 % colour grid; colours alone (Gesichts-Match off) still count.
func TestLookSimilarityColors(t *testing.T) {
	a, b, c := person("Peter", "A"), person("Hans", "B"), person("Klaus", "C")
	d := NewDirectory([]store.DirEntry{a, b, c})
	grey, blue := make([]byte, photocolor.Size), make([]byte, photocolor.Size)
	for i := range grey {
		grey[i], blue[i] = 128, 128
		if i%3 == 2 {
			blue[i] = 20 // strongly blue-ish b* channel
		}
	}
	d.AttachColors(map[uuid.UUID][]byte{a.ID: grey, b.ID: grey, c.ID: blue})
	ea, eb, ec := d.Get(a.ID), d.Get(b.ID), d.Get(c.ID)
	if s := lookSimilarity(ea, eb); s < colorShare-0.001 || s > colorShare+0.001 {
		t.Fatalf("same colours without traits: %.3f", s)
	}
	if s := lookSimilarity(ea, ec); s >= lookSimilarity(ea, eb) {
		t.Fatalf("different colours not lower: %.3f", s)
	}
	d.AttachTraits(map[uuid.UUID]store.PhotoTraits{a.ID: {AgeBracket: "30-39"}, b.ID: {AgeBracket: "30-39"}})
	if s := lookSimilarity(d.Get(a.ID), d.Get(b.ID)); s < 0.999 {
		t.Fatalf("same age + colours: %.3f", s)
	}
}

// Family: famSimilarPool adds the age-bracket similarity; famPick narrows by photo age without public birth dates.
func TestFamilyPickUsesTraits(t *testing.T) {
	mk := func(given string, g string) *family.Person {
		return &family.Person{ID: uuid.New(), Kind: family.KindPerson, GivenName: given, Surname: "X" + given, Gender: g, PhotoKey: "p/" + given}
	}
	subj, a, b2, c, d0, e0 := mk("Subj", "m"), mk("Aa", "m"), mk("Bb", "m"), mk("Cc", "m"), mk("Dd", "m"), mk("Ee", "m")
	g := family.New([]family.Person{*subj, *a, *b2, *c, *d0, *e0}, nil)
	dir := NewFamilyDirectory(g)
	dir.AttachTraits(map[uuid.UUID]store.PhotoTraits{
		subj.ID: {AgeBracket: "20-29"}, a.ID: {AgeBracket: "20-29"}, b2.ID: {AgeBracket: "30-39"}, c.ID: {AgeBracket: "0-19"},
		d0.ID: {AgeBracket: "70+"}, e0.ID: {AgeBracket: "60-69"},
	})
	young := map[uuid.UUID]bool{a.ID: true, b2.ID: true, c.ID: true}
	for seed := uint64(0); seed < 30; seed++ {
		bl := &builder{d: dir, subject: dir.Get(subj.ID), player: uuid.New(), level: 1, tier: 1, rng: rand.New(rand.NewPCG(seed, 9))}
		people := bl.famPick(dir.Get(subj.ID), 3, false, nil)
		if len(people) != 4 {
			t.Fatal("famPick")
		}
		for _, p := range people[1:] {
			if !young[p.ID] {
				t.Fatalf("seed %d: %s outside the age band", seed, p.Name)
			}
		}
	}
}

// Model limits: young estimates collapse to one bracket with a stricter gender threshold; a known birth date drops
// the photo age and marks minors.
func TestAdjustTraitsModelLimits(t *testing.T) {
	now := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	young := adjustTraits(store.PhotoTraits{AgeBracket: "10-19", Gender: "f", GenderConf: 0.85}, nil, now)
	if young.AgeBracket != store.AgeYoung || young.ConfidentGender() != "" {
		t.Fatalf("young: %+v", young)
	}
	if adult := adjustTraits(store.PhotoTraits{AgeBracket: "30-39", Gender: "f", GenderConf: 0.85}, nil, now); adult.ConfidentGender() != "f" {
		t.Fatalf("adult: %+v", adult)
	}
	kid := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	minor := adjustTraits(store.PhotoTraits{AgeBracket: "30-39", Gender: "m", GenderConf: 0.85}, &kid, now)
	if minor.AgeBracket != "" || !minor.Minor || minor.ConfidentGender() != "" {
		t.Fatalf("minor: %+v", minor)
	}
	minor.GenderConf = 0.95
	if minor.ConfidentGender() != "m" {
		t.Fatal("minor at high confidence")
	}
	grown := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	if a := adjustTraits(store.PhotoTraits{AgeBracket: "70+", Gender: "m", GenderConf: 0.85}, &grown, now); a.AgeBracket != "" || a.Minor || a.ConfidentGender() != "m" {
		t.Fatalf("adult with birth date: %+v", a)
	}
}

// A manual age group replaces the photo estimate, also for people without photo traits.
func TestAgeOverrideInTraits(t *testing.T) {
	a, b := person("Peter", "A"), person("Kim", "B")
	old, young := "60-69", "20-29"
	a.AgeOverride, b.AgeOverride = &old, &young
	d := NewDirectory([]store.DirEntry{a, b})
	d.AttachTraits(map[uuid.UUID]store.PhotoTraits{a.ID: {AgeBracket: "30-39", Gender: "m", GenderConf: 0.9}})
	if tr := d.Get(a.ID).Traits; tr == nil || tr.AgeBracket != "60-69" || tr.Gender != "m" {
		t.Fatalf("peter: %+v", tr)
	}
	if tr := d.Get(b.ID).Traits; tr == nil || tr.AgeBracket != "20-29" {
		t.Fatalf("kim without photo traits: %+v", tr)
	}
}

// Similar names and short codes pick their distractors without pickPeople – they must keep the gender too
// (regression: "Who is Marc Schmid?" showed Claire Schmidt among the photos).
func TestSimilarNameAndCodePhotoKeepGender(t *testing.T) {
	var entries []store.DirEntry
	add := func(given, surname, upn string) {
		e := person(given, surname)
		e.UPN = &upn
		entries = append(entries, e)
	}
	add("Marc", "Schmid", "mas@corp.test")
	add("Claire", "Schmidt", "cls@corp.test")
	add("Marco", "Schmitt", "mcs@corp.test")
	for i, n := range []string{"Peter", "Hans", "Klaus", "Jürgen", "Michael", "Thomas"} {
		add(n, "Mann"+string(rune('a'+i)), "m"+string(rune('a'+i))+"x@corp.test")
	}
	for i, n := range []string{"Anna", "Julia", "Sabine", "Petra", "Laura", "Maria"} {
		add(n, "Frau"+string(rune('a'+i)), "f"+string(rune('a'+i))+"x@corp.test")
	}
	d := NewDirectory(entries)
	subject := d.Get(entries[0].ID)
	for _, key := range []string{"similar_name_photo", "code_photo"} {
		built := 0
		for seed := uint64(0); seed < 40; seed++ {
			for _, lvl := range []int{5, 13} {
				g, ok := Generate(d, TemplateByKey(key), subject, uuid.New(), 3, GenOpts{Level: lvl, Shortcodes: true}, rand.New(rand.NewPCG(seed, 7)))
				if !ok {
					continue
				}
				built++
				for _, o := range g.Options {
					if p := d.Get(*o.Ref); p.Gender != "m" {
						t.Fatalf("%s (level %d): %s (%s) among the answers for Marc Schmid", key, lvl, p.Name, p.Gender)
					}
				}
			}
		}
		if built == 0 {
			t.Errorf("%s: never built", key)
		}
	}
}
