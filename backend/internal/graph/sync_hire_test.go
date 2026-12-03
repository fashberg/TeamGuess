package graph

import (
	"testing"
	"time"
)

func TestStartFromAccountCreation(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	for in, want := range map[string]string{
		"2026-10-20T09:00:00Z": "2026-11-01",
		"2026-10-01T09:00:00Z": "2026-11-01",
		"2026-12-17T09:00:00Z": "2027-01-01", // year change
		"2026-10-31T23:30:00Z": "2026-12-01", // already 1 Nov in Berlin
		"2026-01-31T12:00:00Z": "2026-02-01", // no month overflow
	} {
		c, _ := time.Parse(time.RFC3339, in)
		if got := StartFromAccountCreation(c, berlin).Format("2006-01-02"); got != want {
			t.Errorf("StartFromAccountCreation(%s) = %s, want %s", in, got, want)
		}
	}
}
