package jobs

import (
	"testing"
	"time"
)

func TestSyncSlot(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	for in, want := range map[string]string{
		"2026-10-24 07:29": "20261023-1930",
		"2026-10-24 07:30": "20261024-0730",
		"2026-10-24 12:00": "20261024-0730",
		"2026-10-24 19:30": "20261024-1930",
		"2026-10-24 23:59": "20261024-1930",
		"2026-10-25 00:10": "20261024-1930",
	} {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", in, loc)
		if got := SyncSlot(tm); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestBotDetectSlot(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	for in, want := range map[string]string{
		"2026-10-24 03:29": "",
		"2026-10-24 03:30": "20261024",
		"2026-10-24 23:59": "20261024",
		"2026-10-25 00:10": "",
	} {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", in, loc)
		got, ok := BotDetectSlot(tm)
		if got != want || ok != (want != "") {
			t.Errorf("%s: got %q/%v want %q", in, got, ok, want)
		}
	}
}

// TestDemoResetSlot: the demo reset runs once per local day inside DemoResetHours only (no reset when the API
// starts later in the day).
func TestDemoResetSlot(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	for _, c := range []struct {
		h, m int
		ok   bool
	}{{3, 59, false}, {4, 0, true}, {5, 59, true}, {6, 0, false}, {14, 0, false}} {
		slot, ok := DemoResetSlot(time.Date(2026, 10, 31, c.h, c.m, 0, 0, loc))
		if ok != c.ok || (ok && slot != "20261031") {
			t.Errorf("%02d:%02d: %q %v", c.h, c.m, slot, ok)
		}
	}
}
