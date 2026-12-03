package family

import (
	"testing"
	"time"
)

func TestParsePDate(t *testing.T) {
	for _, c := range []struct {
		in, out string
		prec    DatePrecision
	}{
		{"1952-03-10", "1952-03-10", PrecisionFull},
		{" 1952-03-10T00:00:00Z ", "1952-03-10", PrecisionFull},
		{"--03-10", "--03-10", PrecisionDayMonth},
		{"--02-29", "--02-29", PrecisionDayMonth},
		{"1952", "1952", PrecisionYear},
		{"0815", "0815", PrecisionYear},
	} {
		d, err := ParsePDate(c.in)
		if err != nil || d == nil || d.String() != c.out || d.Precision() != c.prec {
			t.Errorf("ParsePDate(%q) = %v, %v; want %s (%s)", c.in, d, err, c.out, c.prec)
		}
	}
	if d, err := ParsePDate("  "); d != nil || err != nil {
		t.Errorf("empty: %v %v", d, err)
	}
	for _, bad := range []string{"1952-02-30", "--02-30", "--13-01", "--3-10", "52", "195", "19520", "-952", "+952",
		"0000", "1952-3-1", "abcd", "--03-10x", "14.03.1952"} {
		if _, err := ParsePDate(bad); err == nil {
			t.Errorf("ParsePDate(%q) accepted", bad)
		}
	}
}

func TestPDatePartsRoundTrip(t *testing.T) {
	for _, s := range []string{"1952-03-10", "--03-10", "1952"} {
		d, _ := ParsePDate(s)
		full, y, m, dd := d.Parts()
		back := PDateFromParts(full, y, m, dd)
		if back == nil || *back != *d {
			t.Errorf("%s: round trip %v", s, back)
		}
		switch d.Precision() {
		case PrecisionFull:
			if full == nil || y != nil || m != nil {
				t.Errorf("%s: full date stored partially", s)
			}
		case PrecisionDayMonth:
			if full != nil || y != nil || m == nil || dd == nil {
				t.Errorf("%s: day/month parts", s)
			}
		case PrecisionYear:
			if full != nil || y == nil || m != nil || dd != nil {
				t.Errorf("%s: year parts", s)
			}
		}
	}
	var none *PDate
	if f, y, m, d := none.Parts(); f != nil || y != nil || m != nil || d != nil {
		t.Error("nil parts")
	}
	// a full date wins over stale partial columns; invalid combinations → nil
	full := time.Date(1950, 1, 2, 0, 0, 0, 0, time.UTC)
	y, m, d := 1949, 2, 30
	if got := PDateFromParts(&full, &y, nil, nil); got == nil || got.String() != "1950-01-02" {
		t.Errorf("full wins: %v", got)
	}
	if got := PDateFromParts(nil, nil, &m, &d); got != nil {
		t.Errorf("Feb 30 accepted: %v", got)
	}
}

// Ages: year-only dates count from January 1, day/month dates have no age.
func TestPartialAges(t *testing.T) {
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	p := Person{Birth: &PDate{Year: 2008}}
	if age, ok := p.AgeToday(at); !ok || age != 18 {
		t.Errorf("year-only age %d %v, want 18 (from January 1)", age, ok)
	}
	p = Person{Kind: KindPerson, Birth: &PDate{Year: 2010}} // MinorAge 16
	if p.IsMinor(at) {
		t.Error("year-only 2010 counts as 16 from January 1, 2026")
	}
	p = Person{Kind: KindPerson, Birth: &PDate{Year: 2011}}
	if !p.IsMinor(at) {
		t.Error("year-only 2011 is a minor in 2026")
	}
	p = Person{Birth: &PDate{Month: 3, Day: 14}}
	if _, ok := p.AgeToday(at); ok || p.IsMinor(at) || p.BirthAt() != nil {
		t.Error("day/month date must not give an age")
	}
	if !p.BirthdayKnown() || (&Person{Birth: &PDate{Year: 1990}}).BirthdayKnown() {
		t.Error("BirthdayKnown")
	}
	// age at death with a year-only death date (January 1 of the death year)
	p = Person{Birth: &PDate{Year: 1930, Month: 6, Day: 1}, Death: &PDate{Year: 2000}}
	if age, ok := p.Age(at); !ok || age != 69 {
		t.Errorf("age at year-only death %d %v, want 69", age, ok)
	}
}

func TestDateOrderUnknown(t *testing.T) {
	y53, y58 := &PDate{Year: 1953}, &PDate{Year: 1958}
	full53 := &PDate{Year: 1953, Month: 12, Day: 31}
	full53b := &PDate{Year: 1953, Month: 1, Day: 1}
	dm := &PDate{Month: 1, Day: 1}
	for _, c := range []struct {
		a, b *PDate
		want bool
	}{{y53, y58, false}, {y53, y53, true}, {y53, full53, true}, {full53, full53b, false}, {dm, y53, true}, {nil, y53, true}} {
		if got := DateOrderUnknown(c.a, c.b); got != c.want {
			t.Errorf("DateOrderUnknown(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

func TestPDateAnniversary(t *testing.T) {
	on := time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC)
	if ok, _, yok := PDateAnniversary(&PDate{Month: 3, Day: 14}, on); !ok || yok {
		t.Error("day/month birthday: match without years")
	}
	if ok, years, yok := PDateAnniversary(&PDate{Year: 1986, Month: 3, Day: 14}, on); !ok || !yok || years != 40 {
		t.Error("full birthday: 40 years")
	}
	if ok, _, _ := PDateAnniversary(&PDate{Year: 1986}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("year-only date must never be an anniversary (not even on January 1)")
	}
	if ok, _, _ := PDateAnniversary(&PDate{Month: 2, Day: 29}, time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)); !ok {
		t.Error("--02-29 on Feb 28 in a non-leap year")
	}
}

// Plausibility checks compare only what is known: a year-only date covers the whole year.
func TestValidatePersonPartialDates(t *testing.T) {
	today := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	base := Person{GivenName: "A", Kind: KindPerson, Gender: GenderFemale}
	has := func(errs []string, code string) bool {
		for _, e := range errs {
			if e == code {
				return true
			}
		}
		return false
	}
	p := base
	p.Birth, p.Death = &PDate{Year: 1950, Month: 6, Day: 1}, &PDate{Year: 1950} // could be later in 1950
	if has(ValidatePerson(p, today), "death_before_birth") {
		t.Error("same-year year-only death rejected")
	}
	p.Death = &PDate{Year: 1949}
	if !has(ValidatePerson(p, today), "death_before_birth") {
		t.Error("death year before the birth not rejected")
	}
	p.Birth, p.Death = &PDate{Month: 6, Day: 1}, &PDate{Month: 1, Day: 1}
	if has(ValidatePerson(p, today), "death_before_birth") {
		t.Error("day/month dates compared")
	}
	p.Birth, p.Death = &PDate{Year: 2026}, nil
	if has(ValidatePerson(p, today), "birth_in_future") {
		t.Error("this year as year-only birth rejected")
	}
	p.Birth = &PDate{Year: 2027}
	if !has(ValidatePerson(p, today), "birth_in_future") {
		t.Error("next year as birth accepted")
	}
	// parent rule: a year-only parent 1980 and a child born 1992 are fine (12 years possible), 1985 is not
	mom, kid := base, base
	mom.Birth, kid.Birth = &PDate{Year: 1980}, &PDate{Year: 1985, Month: 12, Day: 31}
	if parentAgeConflict(&mom, &kid, GenderFemale) == "" {
		t.Error("5-year-old mother accepted")
	}
	kid.Birth = &PDate{Year: 1996}
	if code := parentAgeConflict(&mom, &kid, GenderFemale); code != "" {
		t.Errorf("plausible year-only parent rejected: %s", code)
	}
	kid.Birth = &PDate{Month: 1, Day: 1}
	if code := parentAgeConflict(&mom, &kid, GenderFemale); code != "" {
		t.Errorf("day/month child compared: %s", code)
	}
}
