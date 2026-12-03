package game

import (
	"testing"
	"time"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

func TestKidsEligible(t *testing.T) {
	today := time.Date(2026, 10, 30, 15, 0, 0, 0, time.UTC)
	full := func(y, m, d int) *family.PDate { return &family.PDate{Year: y, Month: time.Month(m), Day: d} }
	for _, c := range []struct {
		name  string
		birth *family.PDate
		want  bool
		r14   bool
	}{
		{"10 years", full(2016, 5, 1), true, false},
		{"14 tomorrow", full(2012, 10, 31), true, false},
		{"14 today", full(2012, 10, 30), false, true},
		{"14 yesterday", full(2012, 10, 29), false, true},
		{"year only, 14 on 31 Dec", &family.PDate{Year: 2012}, true, false},
		{"year only, 14 last year", &family.PDate{Year: 2011}, false, true},
		{"day/month only", &family.PDate{Month: 3, Day: 4}, false, false},
		{"unknown", nil, false, false},
	} {
		if got := KidsEligible(c.birth, today); got != c.want {
			t.Errorf("%s: eligible %v, want %v", c.name, got, c.want)
		}
		if got := KidsReached14(c.birth, today); got != c.r14 {
			t.Errorf("%s: reached 14 %v, want %v", c.name, got, c.r14)
		}
	}
}

// Kids mode scoring: the time factor never drops below ×1 (fast bonus stays), normal play unchanged.
func TestKidsScoring(t *testing.T) {
	for el := time.Duration(0); el <= KidsAnswerTTL+5*time.Second; el += 500 * time.Millisecond {
		f := SpeedFactor(el, answerTTL, true)
		if f < 1 || f != max(1, TimeFactor(el)) {
			t.Fatalf("kids factor at %v: %v", el, f)
		}
		if b, sp := PointsDetailFor(3, 2, el, true); sp < 0 || b != 36 {
			t.Fatalf("kids points at %v: base %d speed %d", el, b, sp)
		}
	}
	if SpeedFactor(time.Second, answerTTL, true) != 2 || SpeedFactor(119*time.Second, answerTTL, true) != 1 {
		t.Fatal("kids curve ends")
	}
	if b, sp := PointsDetailFor(3, 0, 50*time.Second, false); sp >= 0 || b != 30 {
		t.Fatalf("normal slow answer must lose points: %d %d", b, sp)
	}
	if _, sp := FairPointsDetailFor(2, 0, 90*time.Second, 90*time.Second, true); sp != 0 {
		t.Fatalf("fair kids slow: %d", sp)
	}
	if n := MissedPointsFor(2, 0, 90*time.Second, 90*time.Second, 0, false, true); n != 20 {
		t.Fatalf("missed kids: %d", n)
	}
	// duel: 60 s clock – the adult curve stretched (×0.1 at 60 s), the kid never below ×1
	if f := SpeedFactor(KidsDuelQuestionTime, KidsDuelQuestionTime, false); f != slowMinFactor {
		t.Fatalf("adult at 60 s: %v", f)
	}
	if f := SpeedFactor(35*time.Second, KidsDuelQuestionTime, false); f < 0.54 || f > 0.56 { // 1 − 0.9·25/50
		t.Fatalf("adult at 35 s on the 60 s clock: %v", f)
	}
	if DuelPointsFor(2, 1, 40*time.Second, KidsDuelQuestionTime, true) != 20 || DuelPointsFor(2, 1, time.Second, KidsDuelQuestionTime, true) != 40 {
		t.Fatal("kid duel points")
	}
	if a, k := DuelPointsFor(2, 1, 40*time.Second, KidsDuelQuestionTime, false), DuelPointsFor(2, 1, 40*time.Second, KidsDuelQuestionTime, true); a >= k {
		t.Fatalf("adult %d ≥ kid %d", a, k)
	}
	if DuelPoints(2, 1, 20*time.Second) != DuelPointsFor(2, 1, 20*time.Second, DuelQuestionTime, false) {
		t.Fatal("normal duel points changed")
	}
	if duelQuestionTime(store.Duel{}) != DuelQuestionTime {
		t.Fatal("default duel clock")
	}
}

func TestInstanceTTL(t *testing.T) {
	if instanceTTL(store.Instance{}) != answerTTL || instanceKids(store.Instance{}) {
		t.Fatal("default ttl")
	}
	k := store.Instance{AnswerTTLMs: kidsTTLMs(true)}
	if instanceTTL(k) != KidsAnswerTTL || !instanceKids(k) || kidsTTLMs(false) != nil {
		t.Fatalf("kids ttl: %v", instanceTTL(k))
	}
}

func TestKidsOlderThan(t *testing.T) {
	today := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	full := func(y int, m time.Month, d int) *family.PDate {
		p := family.PDate{Year: y, Month: m, Day: d}
		return &p
	}
	for _, c := range []struct {
		birth *family.PDate
		want  bool
	}{
		{nil, false},
		{full(2011, 11, 1), false},         // 14, turns 15 tomorrow
		{full(2010, 11, 1), false},         // 15
		{full(2010, 10, 31), true},         // 16 today
		{&family.PDate{Year: 2010}, false}, // year only: may still be 15 (31 Dec)
		{&family.PDate{Year: 2009}, true},
	} {
		if got := kidsOlderThan(c.birth, today, KidsHideAge); got != c.want {
			t.Errorf("%+v: %v, want %v", c.birth, got, c.want)
		}
	}
}
