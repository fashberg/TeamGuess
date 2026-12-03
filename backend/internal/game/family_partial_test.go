package game

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
)

func mustPDate(t *testing.T, s string) *family.PDate {
	t.Helper()
	d, err := family.ParsePDate(s)
	if err != nil || d == nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return d
}

// Partial birth dates: which templates may use which precision.
//   - year-only: birth year, age ("turns … this year"), older; never birthday month/date, age gap, pet age
//   - day/month: birthday month/date; never birth year, age, older, age gap
func TestFamilyPartialBirthDateTemplates(t *testing.T) {
	f := newFamFix()
	f.persons["juergen"].Birth = mustPDate(t, "1952")  // year only
	f.persons["felix"].Birth = mustPDate(t, "--12-12") // day and month only
	f.persons["hansi"].Birth = mustPDate(t, "2018")    // pet, year only
	d := f.dir()
	rng := rand.New(rand.NewPCG(5, 6))
	juergen, felix := d.Get(f.id("juergen")), d.Get(f.id("felix"))
	elig := func(key string, id uuid.UUID) bool { return famTemplate(t, key).Eligible(d, d.Get(id)) }
	for key, want := range map[string]bool{"fam_birth_year": true, "fam_age": true, "fam_older": true,
		"fam_birthday_month": false, "fam_birthday_who": false, "fam_age_gap": false} {
		if got := elig(key, juergen.ID); got != want {
			t.Errorf("year-only: %s eligible=%v, want %v", key, got, want)
		}
	}
	for key, want := range map[string]bool{"fam_birth_year": false, "fam_age": false, "fam_older": false,
		"fam_birthday_month": true, "fam_birthday_who": true, "fam_age_gap": false} {
		if got := elig(key, felix.ID); got != want {
			t.Errorf("day/month: %s eligible=%v, want %v", key, got, want)
		}
	}
	if famTemplate(t, "fam_pet_age").Eligible(d, d.Get(f.id("hansi"))) {
		t.Error("pet age with a year-only birth date")
	}

	// year-only age: "turns … this year", the answer is this year minus the birth year
	g := genFor(d, famTemplate(t, "fam_age"), juergen.ID, uuid.Nil, rng)
	if g == nil || !strings.Contains(g.TextDe, "in diesem Jahr") || !strings.Contains(g.TextEn, "this year") {
		t.Fatalf("year-only age wording: %+v", g)
	}
	if want := strconv.Itoa(time.Now().Year() - 1952); g.Options[g.Correct].De != want {
		t.Fatalf("year-only age answer %q, want %s", g.Options[g.Correct].De, want)
	}
	if g.Reveal.Age != nil || g.Reveal.BirthDate != "1952" || g.Reveal.BirthPrecision != "year" || g.Reveal.Born != "1952" {
		t.Fatalf("year-only reveal: %+v", g.Reveal)
	}
	// day/month: the birthday question uses the day, the reveal has no year and no age
	g = genFor(d, famTemplate(t, "fam_birthday_who"), felix.ID, uuid.Nil, rng)
	if g == nil || g.TextDe != "Wer hat am 12. Dezember Geburtstag?" {
		t.Fatalf("day/month birthday question: %+v", g)
	}
	if g.Reveal.Born != "" || g.Reveal.Age != nil || g.Reveal.BirthDate != "--12-12" || g.Reveal.BirthPrecision != "day_month" {
		t.Fatalf("day/month reveal: %+v", g.Reveal)
	}
	if de, _ := famExplain(d, "fam_birthday_who", f.id("julia"), felix.ID); de != "Felix Neumann hat am 12. Dezember Geburtstag." {
		t.Fatalf("day/month explanation: %q", de)
	}
	// a year-only birthday is never a distractor of "whose birthday is on …" (it could be the asked day)
	for i := 0; i < 60; i++ {
		g := genFor(d, famTemplate(t, "fam_birthday_who"), f.id("julia"), uuid.Nil, rng)
		if g == nil {
			t.Fatal("no birthday question for Julia")
		}
		for _, o := range g.Options {
			if *o.Ref == juergen.ID {
				t.Fatal("year-only birthday as a distractor")
			}
		}
	}
	// day/month persons get no birth year in person options; year-only ones do
	if o := d.personOption(felix, uuid.Nil); o.BirthYear != 0 {
		t.Fatalf("day/month birth year %d", o.BirthYear)
	}
	if o := d.personOption(juergen, uuid.Nil); o.BirthYear != 1952 {
		t.Fatalf("year-only birth year %d", o.BirthYear)
	}
}

// "Who was born first": a year-only option in the subject's birth year is undecidable and never offered.
func TestFamilyOlderExcludesUndecidable(t *testing.T) {
	f := newFamFix()
	// Klaus 1953-09-01 is the subject; Jürgen (1952-01-21) stays older; Bernd and Dieter get year-only dates in
	// 1953 (undecidable) and 1958 (certainly younger)
	f.persons["bernd"].Birth = mustPDate(t, "1953")
	f.persons["dieter"].Birth = mustPDate(t, "1958")
	d := f.dir()
	rng := rand.New(rand.NewPCG(7, 8))
	klaus := f.id("klaus")
	sawDieter := false
	for i := 0; i < 80; i++ {
		g := genFor(d, famTemplate(t, "fam_older"), klaus, uuid.Nil, rng)
		if g == nil {
			t.Fatal("no older question for Klaus")
		}
		if *g.Options[g.Correct].Ref != klaus {
			t.Fatalf("wrong correct answer %s", g.Options[g.Correct].De)
		}
		for _, o := range g.Options {
			switch *o.Ref {
			case f.id("bernd"):
				t.Fatal("same-year year-only person as an option")
			case f.id("dieter"):
				sawDieter = true
			}
		}
	}
	if !sawDieter {
		t.Fatal("a certainly younger year-only person never offered")
	}
	// fam_older with a year-only subject: options must be born in a later year
	f.persons["klaus"].Birth = mustPDate(t, "1953")
	f.persons["bernd"].Birth = mustPDate(t, "1958-10-10")
	f.persons["monika"].Birth = mustPDate(t, "1953-12-31") // same year → undecidable
	d = f.dir()
	for i := 0; i < 80; i++ {
		g := genFor(d, famTemplate(t, "fam_older"), klaus, uuid.Nil, rng)
		if g == nil {
			continue
		}
		for _, o := range g.Options {
			if *o.Ref == f.id("monika") {
				t.Fatal("full date in the year-only subject's year as an option")
			}
		}
	}
}

// Death dates: the death-year question needs a year; day/month-only death dates are skipped.
func TestFamilyPartialDeathDate(t *testing.T) {
	f := newFamFix()
	f.persons["helga"].Death = mustPDate(t, "2015")
	f.persons["werner"].Death = mustPDate(t, "--11-20")
	d := f.dir()
	tp := famTemplate(t, "fam_deceased_year")
	if !tp.Eligible(d, d.Get(f.id("helga"))) {
		t.Fatal("death year not asked for a year-only death date")
	}
	if tp.Eligible(d, d.Get(f.id("werner"))) {
		t.Fatal("death year asked for a day/month death date")
	}
	r := famReveal(d, f.id("werner"))
	if r.Died != "†" {
		t.Fatalf("day/month death reveal %q", r.Died)
	}
	if r := famReveal(d, f.id("helga")); r.Died != "† 2015" {
		t.Fatalf("year-only death reveal %q", r.Died)
	}
	if !d.fp(f.id("werner")).deceased() {
		t.Fatal("a day/month death date must mean deceased")
	}
}
