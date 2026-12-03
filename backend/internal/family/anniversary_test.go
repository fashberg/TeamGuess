package family

import (
	"testing"
	"time"
)

func TestIsAnniversary(t *testing.T) {
	d := func(s string) time.Time {
		v, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		date, on string
		want     bool
		years    int
	}{
		{"1990-10-27", "2026-10-27", true, 36},
		{"1990-10-26", "2026-10-27", false, 36},
		{"1990-11-27", "2026-10-27", false, 36},
		{"2026-10-27", "2026-10-27", false, 0}, // same day: no anniversary yet
		{"2000-02-29", "2026-02-28", true, 26}, // non-leap year: Feb 28
		{"2000-02-29", "2026-03-01", false, 26},
		{"2000-02-29", "2028-02-28", false, 28}, // leap year: only Feb 29
		{"2000-02-29", "2028-02-29", true, 28},
		{"2000-02-28", "2026-02-28", true, 26},
		{"1999-02-28", "2028-02-29", false, 29},
	} {
		if got := IsAnniversary(d(c.date), d(c.on)); got != c.want {
			t.Errorf("IsAnniversary(%s, %s) = %v, want %v", c.date, c.on, got, c.want)
		}
		if got := AnniversaryYears(d(c.date), d(c.on)); got != c.years {
			t.Errorf("AnniversaryYears(%s, %s) = %d, want %d", c.date, c.on, got, c.years)
		}
	}
}
