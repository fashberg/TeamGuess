package game

import (
	"testing"
	"time"

	"github.com/teamguess/backend/internal/store"
)

func TestCapByPlan(t *testing.T) {
	cases := []struct {
		plan string
		in   LimitPolicy
		want LimitPolicy
	}{
		{"free", LimitPolicy{Limit: 200}, LimitPolicy{Limit: 50}},                         // platform default capped
		{"free", LimitPolicy{Limit: 20}, LimitPolicy{Limit: 20}},                          // stricter tenant setting wins
		{"free", LimitPolicy{Limit: 0}, LimitPolicy{Limit: 50}},                           // "off" → plan cap per calendar day
		{"basic", LimitPolicy{Limit: 400, Hours: 12}, LimitPolicy{Limit: 250, Hours: 12}}, // rolling window kept, count capped
		{"pro", LimitPolicy{Limit: 0}, LimitPolicy{Limit: 0}},                             // no cap
		{"unlimited", LimitPolicy{Limit: 999, Hours: 3}, LimitPolicy{Limit: 999, Hours: 3}},
	}
	for _, c := range cases {
		if got := capByPlan(c.in, store.Tenant{Plan: c.plan}); got != c.want {
			t.Errorf("%s %+v: %+v, want %+v", c.plan, c.in, got, c.want)
		}
	}
}

func TestAIMonthHelpers(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC) // already January 1st in Berlin
	if k := AIMonthKey([16]byte{}, now, loc); k[len(k)-6:] != "202701" {
		t.Errorf("key %s", k)
	}
	if r := NextAIMonth(now, loc); !r.Equal(time.Date(2027, 2, 1, 0, 0, 0, 0, loc)) {
		t.Errorf("reset %s", r)
	}
}
