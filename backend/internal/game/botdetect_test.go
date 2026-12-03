package game

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/teamguess/backend/internal/store"
)

// samples generates n answered questions from start; gap/elapsed/correct freely selectable per index.
func samples(n int, gap func(i int) time.Duration, elapsed func(i int) int, correct func(i int) bool, difficulty int) []store.AnswerSample {
	out := make([]store.AnswerSample, n)
	at := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	for i := range out {
		at = at.Add(gap(i))
		out[i] = store.AnswerSample{IssuedAt: at, ElapsedMs: elapsed(i), Correct: correct(i), Difficulty: difficulty}
	}
	return out
}

func rules(hits []FlagHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Rule)
	}
	slices.Sort(out)
	return out
}

func TestEvaluatePlayerHuman(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	// Human: 2–9 s answer time, irregular gaps, ~75 % correct, occasional pauses
	list := samples(120,
		func(i int) time.Duration {
			if i%25 == 0 {
				return 10 * time.Minute
			}
			return time.Duration(3000+r.IntN(9000)) * time.Millisecond
		},
		func(int) int { return 2000 + r.IntN(7000) },
		func(int) bool { return r.Float64() < 0.75 }, 3)
	if hits := EvaluatePlayer(list); len(hits) != 0 {
		t.Fatalf("Mensch markiert: %+v", hits)
	}
	// Fast, very good human: 1–2.5 s, 95 % correct, irregular → at most no flag
	fast := samples(200, func(int) time.Duration { return time.Duration(2500+r.IntN(4000)) * time.Millisecond },
		func(int) int { return 1000 + r.IntN(1500) }, func(int) bool { return r.Float64() < 0.95 }, 2)
	if hits := EvaluatePlayer(fast); len(hits) != 0 {
		t.Fatalf("schneller Mensch markiert: %+v", hits)
	}
}

func TestEvaluatePlayerTooFewAnswers(t *testing.T) {
	list := samples(BotMinAnswered-1, func(int) time.Duration { return time.Second }, func(int) int { return 100 },
		func(int) bool { return true }, 5)
	for i := range list {
		list[i].AckMissing = true
	}
	if hits := EvaluatePlayer(list); hits != nil {
		t.Fatalf("unter %d Antworten markiert: %+v", BotMinAnswered, hits)
	}
}

func TestEvaluatePlayerBot(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	// Bot: 300–500 ms, all correct, exact 1.5 s cadence, without display confirmation, hard questions
	list := samples(80, func(int) time.Duration { return 1500*time.Millisecond + time.Duration(r.IntN(50))*time.Millisecond },
		func(int) int { return 300 + r.IntN(200) }, func(int) bool { return true }, 4)
	for i := range list {
		list[i].AckMissing = true
	}
	got := rules(EvaluatePlayer(list))
	want := []string{RuleNoRenderAck, RulePerfectStreak, RuleRoboticCadence, RuleTooFastAccurate}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestEvaluatePlayerSingleRules(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	irregular := func(int) time.Duration { return time.Duration(2000+r.IntN(8000)) * time.Millisecond }

	// a) fast + accurate, but irregular and easy questions
	list := samples(60, irregular, func(int) int { return 400 + r.IntN(250) }, func(i int) bool { return i%20 != 0 }, 1)
	if got := rules(EvaluatePlayer(list)); !slices.Equal(got, []string{RuleTooFastAccurate}) {
		t.Fatalf("too_fast_accurate: %v", got)
	}
	// fast, but only 90 % correct → no flag (threshold: more than 90 %)
	list = samples(60, irregular, func(int) int { return 400 }, func(i int) bool { return i%10 != 0 }, 1)
	if got := EvaluatePlayer(list); len(got) != 0 {
		t.Fatalf("90 %%: %v", rules(got))
	}

	// b) steady cadence, otherwise human; pauses > 2 min don't count
	list = samples(70, func(i int) time.Duration {
		if i == 30 {
			return time.Hour
		}
		return 6*time.Second + time.Duration(r.IntN(400))*time.Millisecond
	}, func(int) int { return 2500 + r.IntN(3000) }, func(i int) bool { return i%3 != 0 }, 2)
	if got := rules(EvaluatePlayer(list)); !slices.Equal(got, []string{RuleRoboticCadence}) {
		t.Fatalf("robotic_cadence: %v", got)
	}

	// c) display confirmation missing for more than half
	list = samples(60, irregular, func(int) int { return 3000 + r.IntN(3000) }, func(i int) bool { return i%3 != 0 }, 2)
	for i := range list {
		list[i].AckMissing = i%3 != 0
	}
	if got := rules(EvaluatePlayer(list)); !slices.Equal(got, []string{RuleNoRenderAck}) {
		t.Fatalf("no_render_ack: %v", got)
	}

	// d) 30 correct hard questions in a row at ~1 s each, human before/after (overall accuracy < 90 %)
	list = samples(100, irregular, func(i int) int {
		if i >= 40 && i < 70 {
			return 900 + r.IntN(300)
		}
		return 3000 + r.IntN(4000)
	}, func(i int) bool { return (i >= 40 && i < 70) || i%2 == 0 }, 3)
	hits := EvaluatePlayer(list)
	if got := rules(hits); !slices.Equal(got, []string{RulePerfectStreak}) {
		t.Fatalf("perfect_streak: %v", got)
	}
	if hits[0].Details["meanMs"].(int) >= botStreakMeanMs {
		t.Fatalf("details %+v", hits[0].Details)
	}
	// same streak at difficulty 2 → no flag
	for i := range list {
		list[i].Difficulty = 2
	}
	if got := EvaluatePlayer(list); len(got) != 0 {
		t.Fatalf("Schwierigkeit 2: %v", rules(got))
	}
}
