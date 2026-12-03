package jobs

import (
	"testing"
	"time"
)

func TestChatMailSlot(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	for h, want := range map[int]bool{0: false, 7: false, 8: true, 14: true, 20: true, 21: false, 23: false} {
		slot, ok := ChatMailSlot(time.Date(2026, 10, 31, h, 15, 0, 0, loc))
		if ok != want {
			t.Errorf("%d:15 → %v, want %v", h, ok, want)
		}
		if ok && slot != time.Date(2026, 10, 31, h, 0, 0, 0, loc).Format("2006010215") {
			t.Errorf("slot %q", slot)
		}
	}
}
