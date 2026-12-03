package leaderboard

import (
	"testing"
	"time"
)

func TestPeriodStarts(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	// Sunday 2026-11-01 00:30 Berlin = Saturday 23:30 UTC: the tenant's month/week counts, not UTC's.
	now := time.Date(2026, 10, 31, 23, 30, 0, 0, time.UTC)
	if got, want := MonthStart(now, berlin), time.Date(2026, 11, 1, 0, 0, 0, 0, berlin); !got.Equal(want) {
		t.Errorf("MonthStart = %v, want %v", got, want)
	}
	if got, want := WeekStart(now, berlin), time.Date(2026, 10, 26, 0, 0, 0, 0, berlin); !got.Equal(want) {
		t.Errorf("WeekStart = %v, want %v", got, want)
	}
	if got := Since(PeriodMonth, now, berlin); !got.Equal(MonthStart(now, berlin)) {
		t.Errorf("Since(month) = %v", got)
	}
	if got := Since(PeriodWeek, now, berlin); !got.Equal(WeekStart(now, berlin)) {
		t.Errorf("Since(week) = %v", got)
	}
	if got := Since(PeriodAll, now, berlin); !got.IsZero() {
		t.Errorf("Since(all) = %v, want zero", got)
	}
	for in, want := range map[string]string{"week": PeriodWeek, "month": PeriodMonth, "all": PeriodAll, "": PeriodAll, "year": PeriodAll} {
		if got := NormalizePeriod(in); got != want {
			t.Errorf("NormalizePeriod(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMonthKey(t *testing.T) {
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if got := keyMonth([16]byte{}, start); got != "lb:00000000-0000-0000-0000-000000000000:m:2026-03" {
		t.Errorf("keyMonth = %q", got)
	}
}
