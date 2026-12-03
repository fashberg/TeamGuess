package family

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Partial dates (birth and death dates of family persons): a date may be known completely ("1952-03-10"), only by
// day and month ("--03-10", the year is unknown) or only by its year ("1952").
//
// Rules for consumers:
//   - ages, older/younger comparisons, age gaps, minors and other plausibility checks need a year: a year-only date
//     counts as January 1 of that year (Approx); a day/month date counts as an unknown age;
//   - birthdays, death anniversaries, months and other day-of-the-year features need day and month (full or
//     day/month, never year-only); the number of years ("turns 40 today", "died 10 years ago") needs a year;
//   - plausibility checks compare only what is known: Lo/Hi give the earliest and latest possible day.

// DatePrecision of a partial date.
type DatePrecision string

const (
	PrecisionFull     DatePrecision = "full"      // "YYYY-MM-DD"
	PrecisionDayMonth DatePrecision = "day_month" // "--MM-DD"
	PrecisionYear     DatePrecision = "year"      // "YYYY"
)

// PDate is a partial date. Year 0 = unknown year (day/month); Month 0 (and Day 0) = year only.
type PDate struct {
	Year  int
	Month time.Month
	Day   int
}

// ErrInvalidDate: the string is none of the three accepted forms or no real calendar day.
var ErrInvalidDate = errors.New("invalid_date")

// leapYear is used to validate day/month dates ("--02-29" is a valid birthday).
const leapYear = 2000

// MinDateYear / MaxDateYear: accepted year range of partial dates.
const (
	MinDateYear = 1
	MaxDateYear = 9999
)

// ParsePDate parses "YYYY-MM-DD" (longer ISO timestamps are cut to the date), "--MM-DD" or "YYYY". "" → nil.
func ParsePDate(s string) (*PDate, error) {
	v := strings.TrimSpace(s)
	switch {
	case v == "":
		return nil, nil
	case len(v) == 4:
		y, err := strconv.Atoi(v)
		if err != nil || y < MinDateYear || y > MaxDateYear || strings.ContainsAny(v, "+-") {
			return nil, ErrInvalidDate
		}
		return &PDate{Year: y}, nil
	case strings.HasPrefix(v, "--"):
		if len(v) != 7 || v[4] != '-' {
			return nil, ErrInvalidDate
		}
		t, err := time.Parse("2006-01-02", strconv.Itoa(leapYear)+v[1:])
		if err != nil {
			return nil, ErrInvalidDate
		}
		return &PDate{Month: t.Month(), Day: t.Day()}, nil
	default:
		if len(v) > 10 {
			v = v[:10]
		}
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return nil, ErrInvalidDate
		}
		d := FullPDate(t)
		return &d, nil
	}
}

// FullPDate: the full partial date of t.
func FullPDate(t time.Time) PDate { return PDate{Year: t.Year(), Month: t.Month(), Day: t.Day()} }

// PDateOf: the full partial date of t (nil stays nil).
func PDateOf(t *time.Time) *PDate {
	if t == nil {
		return nil
	}
	d := FullPDate(*t)
	return &d
}

// PDateFromParts builds a partial date from stored columns (nil = unknown). Invalid combinations → nil.
func PDateFromParts(full *time.Time, year, month, day *int) *PDate {
	if full != nil {
		return PDateOf(full)
	}
	switch {
	case month != nil && day != nil && year == nil:
		d := PDate{Month: time.Month(*month), Day: *day}
		if !d.valid() {
			return nil
		}
		return &d
	case year != nil && month == nil && day == nil:
		d := PDate{Year: *year}
		if !d.valid() {
			return nil
		}
		return &d
	}
	return nil
}

// Parts: the stored columns of a partial date: the full date, or year / month+day for partial ones.
func (d *PDate) Parts() (full *time.Time, year, month, day *int) {
	if d == nil {
		return nil, nil, nil, nil
	}
	switch d.Precision() {
	case PrecisionFull:
		t, _ := d.Time()
		return &t, nil, nil, nil
	case PrecisionDayMonth:
		m, dd := int(d.Month), d.Day
		return nil, nil, &m, &dd
	default:
		y := d.Year
		return nil, &y, nil, nil
	}
}

func (d PDate) valid() bool {
	switch {
	case d.Year != 0 && (d.Year < MinDateYear || d.Year > MaxDateYear):
		return false
	case d.Month == 0:
		return d.Day == 0 && d.Year != 0
	case d.Month < 1 || d.Month > 12 || d.Day < 1:
		return false
	}
	y := d.Year
	if y == 0 {
		y = leapYear
	}
	t := time.Date(y, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
	return t.Month() == d.Month && t.Day() == d.Day
}

// Precision of the date.
func (d PDate) Precision() DatePrecision {
	switch {
	case d.Year == 0:
		return PrecisionDayMonth
	case d.Month == 0:
		return PrecisionYear
	}
	return PrecisionFull
}

// String: "YYYY-MM-DD", "--MM-DD" or "YYYY".
func (d PDate) String() string {
	switch d.Precision() {
	case PrecisionDayMonth:
		return fmt.Sprintf("--%02d-%02d", int(d.Month), d.Day)
	case PrecisionYear:
		return fmt.Sprintf("%04d", d.Year)
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// HasYear: the year is known (full or year-only).
func (d PDate) HasYear() bool { return d.Year != 0 }

// HasDayMonth: day and month are known (full or day/month).
func (d PDate) HasDayMonth() bool { return d.Month != 0 }

// IsFull: day, month and year are known.
func (d PDate) IsFull() bool { return d.HasYear() && d.HasDayMonth() }

// Time: the date (full precision only).
func (d PDate) Time() (time.Time, bool) {
	if !d.IsFull() {
		return time.Time{}, false
	}
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), true
}

// Approx: the date used for ages and age comparisons: the full date, January 1 for a year-only date; ok=false for a
// day/month date (unknown age).
func (d PDate) Approx() (time.Time, bool) {
	if !d.HasYear() {
		return time.Time{}, false
	}
	if !d.HasDayMonth() {
		return time.Date(d.Year, time.January, 1, 0, 0, 0, 0, time.UTC), true
	}
	return d.Time()
}

// Lo / Hi: the earliest and latest possible day (year-only: January 1 / December 31; ok=false without a year).
func (d PDate) Lo() (time.Time, bool) { return d.Approx() }

func (d PDate) Hi() (time.Time, bool) {
	if !d.HasYear() {
		return time.Time{}, false
	}
	if !d.HasDayMonth() {
		return time.Date(d.Year, time.December, 31, 0, 0, 0, 0, time.UTC), true
	}
	return d.Time()
}

// PDateString: the API form of a partial date (nil → nil).
func PDateString(d *PDate) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

// PDatePrecision: the API precision of a partial date (nil → nil).
func PDatePrecision(d *PDate) *string {
	if d == nil {
		return nil
	}
	s := string(d.Precision())
	return &s
}

// PDateYear: the year of a partial date (nil without a year).
func PDateYear(d *PDate) *int {
	if d == nil || !d.HasYear() {
		return nil
	}
	y := d.Year
	return &y
}

// ptrTime: helper for optional times.
func ptrTime(t time.Time, ok bool) *time.Time {
	if !ok {
		return nil
	}
	return &t
}

// approxOf / loOf / hiOf: optional variants for nil-able dates.
func approxOf(d *PDate) *time.Time {
	if d == nil {
		return nil
	}
	return ptrTime(d.Approx())
}

func hiOf(d *PDate) *time.Time {
	if d == nil {
		return nil
	}
	return ptrTime(d.Hi())
}

// DateOrderUnknown: the order of two dates cannot be decided from what is known – at least one of them
// is year-only and both fall into the same year (also used for death dates).
func DateOrderUnknown(a, b *PDate) bool {
	if a == nil || b == nil || !a.HasYear() || !b.HasYear() {
		return true
	}
	return a.Year == b.Year && (!a.IsFull() || !b.IsFull())
}
