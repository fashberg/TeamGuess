package game

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/teamguess/backend/internal/store"
)

func TestMissedPoints(t *testing.T) {
	// difficulty 2, combo 3 → base round(20 × 1.3) = 26; too fast for a speed bonus
	if n := MissedPoints(2, 3, 100*time.Millisecond, 100*time.Millisecond, 0, false); n != 26 {
		t.Fatalf("plain: %d", n)
	}
	// 2 s → ×2 time factor (base 26 + speed 26), family factor 1.5, question of the day
	if n := MissedPoints(2, 3, 2*time.Second, 2*time.Second, 1.5, true); n != 39+39+QotDBonus {
		t.Fatalf("factor + qotd: %d", n)
	}
}

func TestReportLostPoints(t *testing.T) {
	ip := func(n int) *int { return &n }
	sp := func(s string) *string { return &s }
	yes := true
	payload, _ := json.Marshal(store.StoredPayload{InstancePayload: store.InstancePayload{PointsFactor: 2}})
	for _, c := range []struct {
		name string
		l    store.ReportLoss
		want int
		est  bool
	}{
		{"recorded on the report", store.ReportLoss{LostPoints: ip(56), InstResult: sp("wrong"), InstMissed: ip(1)}, 56, false},
		{"instance gone", store.ReportLoss{}, 0, true},
		{"correct answer", store.ReportLoss{InstResult: sp("correct")}, 0, false},
		{"recorded on the instance", store.ReportLoss{InstResult: sp("wrong"), InstChosen: ip(1), InstMissed: ip(26), InstPenalty: ip(30)}, 56, false},
		{"old timeout", store.ReportLoss{InstResult: sp("wrong"), InstChosen: ip(-1), InstMissed: ip(0), InstPenalty: ip(0)}, 0, true},
		{"old wrong pick: estimate", store.ReportLoss{InstResult: sp("wrong"), InstChosen: ip(2), InstDiff: ip(3), InstQotd: &yes,
			InstMissed: ip(0), InstPenalty: ip(0), InstPayload: payload}, 60 + QotDBonus, true},
	} {
		got, est := ReportLostPoints(c.l)
		if got != c.want || est != c.est {
			t.Errorf("%s: %d %v, want %d %v", c.name, got, est, c.want, c.est)
		}
	}
}
