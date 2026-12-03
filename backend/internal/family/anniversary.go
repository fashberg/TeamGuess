package family

import "time"

// IsAnniversary reports whether date d recurs on the calendar day of `on` (month and day; the year of d must lie
// before on's year). Feb 29 dates count on Feb 28 in non-leap years.
func IsAnniversary(d, on time.Time) bool {
	if d.Year() >= on.Year() {
		return false
	}
	m, day := d.Month(), d.Day()
	if m == time.February && day == 29 && !isLeap(on.Year()) {
		day = 28
	}
	return on.Month() == m && on.Day() == day
}

// AnniversaryYears: how many years have passed between d and its anniversary in on's year.
func AnniversaryYears(d, on time.Time) int { return on.Year() - d.Year() }

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// PDateAnniversary reports whether the partial date d recurs on the calendar day of `on`: it needs day and month
// (full or day/month; year-only dates never recur on a day). years: the years passed (ok=false without a year).
func PDateAnniversary(d *PDate, on time.Time) (match bool, years int, yearsOK bool) {
	if d == nil || !d.HasDayMonth() {
		return false, 0, false
	}
	if d.HasYear() && d.Year >= on.Year() {
		return false, 0, false
	}
	m, day := d.Month, d.Day
	if m == time.February && day == 29 && !isLeap(on.Year()) {
		day = 28
	}
	if on.Month() != m || on.Day() != day {
		return false, 0, false
	}
	if !d.HasYear() {
		return true, 0, false
	}
	return true, on.Year() - d.Year, true
}
