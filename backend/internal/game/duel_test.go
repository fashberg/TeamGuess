package game

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

func TestDuelPoints(t *testing.T) {
	for _, c := range []struct {
		diff    int
		factor  float64
		elapsed time.Duration
		want    int
	}{
		{1, 0, 0, 20},                       // ≤ 3 s: ×2
		{2, 0, 3 * time.Second, 40},         // still ×2
		{2, 0, 6500 * time.Millisecond, 30}, // halfway to 10 s: ×1.5
		{2, 0, 10 * time.Second, 20},        // ×1
		{2, 0, 20 * time.Second, 11},        // halfway between 10 s and 30 s: ×0.55
		{2, 0, 30 * time.Second, 2},         // ×0.1
		{1, 0, 40 * time.Second, 1},         // at least 1
		{2, 1.5, 2 * time.Second, 60},       // family points factor
		{0, 0, 10 * time.Second, 10},        // difficulty at least 1
		{3, 0.5, 30 * time.Second, 2},       // 30 × 0.1 × 0.5 = 1.5 → 2
		{1, 0.3, 30 * time.Second, 1},       // rounds to 0 → 1
		{4, 1, 10*time.Second + time.Millisecond, 40},
	} {
		if got := DuelPoints(c.diff, c.factor, c.elapsed); got != c.want {
			t.Errorf("DuelPoints(%d, %v, %v) = %d, want %d", c.diff, c.factor, c.elapsed, got, c.want)
		}
	}
	if f := DuelTimeFactor(-time.Second); f != 2 {
		t.Errorf("negative elapsed: %v", f)
	}
}

func TestDuelWinner(t *testing.T) {
	for _, c := range []struct {
		a, b duelTally
		want int
	}{
		{duelTally{3, 100}, duelTally{2, 300}, 1}, // more correct wins despite fewer points
		{duelTally{1, 100}, duelTally{4, 50}, 2},
		{duelTally{2, 120}, duelTally{2, 80}, 1}, // tie → points
		{duelTally{2, 80}, duelTally{2, 120}, 2},
		{duelTally{2, 80}, duelTally{2, 80}, 0}, // full tie: no winner
		{duelTally{0, 0}, duelTally{0, 0}, 0},
	} {
		if got := DuelWinner(c.a, c.b); got != c.want {
			t.Errorf("%v vs %v: %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// TestPickBalanced: on random candidate pools, Q1 is about even, Q2/Q3 skewed and the five shares sum up to ≈ 2.5.
func TestPickBalanced(t *testing.T) {
	worst := 0.0
	for seed := uint64(0); seed < 500; seed++ {
		rng := rand.New(rand.NewPCG(seed, 42))
		shares := make([]float64, duelPoolSize)
		for i := range shares {
			shares[i] = rng.Float64()
		}
		idx := pickBalanced(shares, DuelQuestions, rng)
		if len(idx) != DuelQuestions {
			t.Fatalf("picked %d", len(idx))
		}
		seen := map[int]bool{}
		sum := 0.0
		for _, k := range idx {
			if seen[k] {
				t.Fatalf("candidate %d picked twice", k)
			}
			seen[k] = true
			sum += shares[k]
		}
		if math.Abs(shares[idx[0]]-0.5) > 0.1 {
			t.Errorf("seed %d: Q1 share %.2f", seed, shares[idx[0]])
		}
		worst = max(worst, math.Abs(sum-2.5))
	}
	t.Logf("worst deviation of the share sum: %.4f", worst)
	if worst > 0.05 {
		t.Errorf("sum of shares off by up to %.3f", worst)
	}
	// a skewed pool: still the best available
	idx := pickBalanced([]float64{0.9, 0.95, 0.85, 0.8, 0.99, 0.7}, DuelQuestions, rand.New(rand.NewPCG(1, 2)))
	if len(idx) != DuelQuestions {
		t.Fatalf("small pool: %v", idx)
	}
	// deterministic for the same rng seed
	a := pickBalanced([]float64{0.1, 0.5, 0.3, 0.7, 0.9, 0.2, 0.6, 0.4}, 5, rand.New(rand.NewPCG(7, 7)))
	b := pickBalanced([]float64{0.1, 0.5, 0.3, 0.7, 0.9, 0.2, 0.6, 0.4}, 5, rand.New(rand.NewPCG(7, 7)))
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("not deterministic: %v vs %v", a, b)
		}
	}
}

func TestDuelShare(t *testing.T) {
	x, y := uuid.New(), uuid.New()
	near := func(id uuid.UUID) float64 {
		if id == x {
			return duelCloseness(1, true, false)
		}
		return duelCloseness(0, false, false)
	}
	far := func(uuid.UUID) float64 { return duelCloseness(0, false, false) }
	if s := duelShare(&x, nil, near, far); s <= 0.7 {
		t.Errorf("subject close to A: %.2f", s)
	}
	if s := duelShare(&x, nil, far, near); s >= 0.3 {
		t.Errorf("subject close to B: %.2f", s)
	}
	if s := duelShare(nil, nil, near, far); s != 0.5 {
		t.Errorf("no people: %.2f", s)
	}
	if s := duelShare(&y, []uuid.UUID{x, y}, near, far); s <= 0.5 || s >= duelShare(&x, nil, near, far) {
		t.Errorf("only an option close to A: %.2f", s)
	}
	if duelCloseness(6, true, true) != duelCloseness(0, false, true) {
		t.Error("family: more than 5 steps counts as far")
	}
}

func TestDuelPhaseAndWake(t *testing.T) {
	now := time.Now()
	start := now.Add(2 * time.Second)
	deadline := start.Add(DuelQuestionTime)
	d := store.Duel{Status: store.DuelRunning, StartsAt: &start, Deadline: &deadline, ReadyDeadline: now}
	if p := duelPhase(d, now); p != "countdown" {
		t.Errorf("phase %s", p)
	}
	if w := duelWake(d, now); !w.Equal(start) {
		t.Errorf("wake before the start: %v", w)
	}
	if p := duelPhase(d, start.Add(time.Second)); p != "question" {
		t.Errorf("phase %s", p)
	}
	if w := duelWake(d, start.Add(time.Second)); !w.Equal(deadline.Add(duelAnswerGrace)) {
		t.Errorf("wake in the question: %v", w)
	}
	ru := deadline.Add(DuelRevealTime)
	d.RevealUntil = &ru
	if p := duelPhase(d, deadline); p != "reveal" || !duelWake(d, deadline).Equal(ru) {
		t.Errorf("reveal: %s", p)
	}
	d.Status = store.DuelFinished
	if p := duelPhase(d, now); p != "done" || !duelWake(d, now).IsZero() {
		t.Errorf("finished: %s", p)
	}
	d.Status = store.DuelPending
	if p := duelPhase(d, now); p != "ready" || !duelWake(d, now).Equal(now) {
		t.Errorf("pending: %s", p)
	}
}

// TestDuelQuestionsFamilyVisibility: with the visibility filter, every person in a duel question is visible to both
// players (intersection of their views) and neither duelist is part of a question; no shared material → error.
func TestDuelQuestionsFamilyVisibility(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	gen := func(a, b string, seed uint64) ([]store.DuelQuestion, error) {
		var qs []store.DuelQuestion
		err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
			var err error
			qs, err = f.eng.duelQuestions(ctx, tx, f.tn, f.user[a], f.user[b], rand.New(rand.NewPCG(seed, 1)))
			return err
		})
		return qs, err
	}
	for _, pair := range [][2]string{{"Alma", "Arnold"}, {"Alma", "Benno"}} {
		_, va := f.viewDir(t, f.tn, pair[0])
		_, vb := f.viewDir(t, f.tn, pair[1])
		got := 0
		for seed := uint64(0); seed < 5; seed++ {
			qs, err := gen(pair[0], pair[1], seed)
			if errors.Is(err, ErrDuelNoQuestions) {
				continue
			} else if err != nil {
				t.Fatal(err)
			}
			got++
			if len(qs) != DuelQuestions {
				t.Fatalf("%v: %d questions", pair, len(qs))
			}
			duelists := map[uuid.UUID]bool{f.user[pair[0]]: true, f.user[pair[1]]: true,
				f.person[pair[0]]: true, f.person[pair[1]]: true}
			for _, q := range qs {
				ids := []*uuid.UUID{q.Subject}
				for _, o := range q.Options {
					ids = append(ids, o.Ref)
				}
				if q.Reveal != nil {
					ids = append(ids, q.Reveal.PersonID, q.Reveal.UserID)
					for _, p := range q.Reveal.People {
						id := p.ID
						ids = append(ids, &id)
					}
				}
				for _, id := range ids {
					if id == nil || *id == uuid.Nil {
						continue
					}
					if duelists[*id] {
						t.Fatalf("%v: duelist in question %q", pair, q.TextDe)
					}
					pid := *id
					if p := f.personOfUser(*id); p != uuid.Nil {
						pid = p
					}
					if !va.Sees(pid) || !vb.Sees(pid) {
						t.Fatalf("%v: person %s outside the shared view in %q", pair, pid, q.TextDe)
					}
				}
				if l := append(f.leaks(va, q), f.leaks(vb, q)...); len(l) > 0 {
					t.Fatalf("%v: invisible names %v in %q", pair, l, q.TextDe)
				}
				if HasSecondPerson(q.TextDe) || HasSecondPerson(q.TextEn) {
					t.Fatalf("second person: %q", q.TextDe)
				}
				if q.Correct < 0 || q.Correct >= len(q.Options) || q.PointsFactor <= 0 {
					t.Fatalf("bad question %+v", q)
				}
			}
		}
		if pair[1] == "Arnold" && got == 0 {
			t.Fatalf("father and daughter share enough relatives for a duel")
		}
		t.Logf("%v: %d/5 duels generated", pair, got)
	}
	// players without an own photo show their linked family person's photo
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		ps, err := store.DuelPlayers(ctx, tx, f.user["Alma"], f.user["Benno"])
		if err != nil {
			return err
		}
		for _, n := range []string{"Alma", "Benno"} {
			p := ps[f.user[n]]
			want := f.tn.ID.String() + "/photos/" + strings.ToLower(n) + ".jpg"
			if p.PhotoKey == nil || *p.PhotoKey != want || p.Name == "" {
				t.Errorf("%s: photo %v, name %q", n, p.PhotoKey, p.Name)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := gen("Alma", "Cora", 1); !errors.Is(err, ErrDuelNoQuestions) {
		t.Fatalf("no shared relatives: %v", err)
	}
}

func (f *visFix) personOfUser(id uuid.UUID) uuid.UUID {
	for given, u := range f.user {
		if u == id {
			return f.person[given]
		}
	}
	return uuid.Nil
}

// TestDuelCandidatesSkipHistory: unseen questions first; the normal game history only fills up, earlier duels last.
func TestDuelCandidatesSkipHistory(t *testing.T) {
	q := func(text string) LobbyQuestion {
		return LobbyQuestion{TextDe: text, Options: []store.PayloadOption{{De: "a"}, {De: "b"}}, Correct: 0}
	}
	key := func(text string) string { return duelQuestionKey(text, "", "a") }
	pool := []LobbyQuestion{q("Duel 1"), q("Game 1"), q("New 1"), q("New 2"), q("New 2"), q("Duel 2"), q("New 3")}
	seenGame := map[string]bool{key("Game 1"): true}
	seenDuel := map[string]bool{key("Duel 1"): true, key("Duel 2"): true}
	texts := func(cs []LobbyQuestion) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.TextDe)
		}
		return out
	}
	if got := texts(duelCandidates(pool, seenGame, seenDuel, 3)); !slices.Equal(got, []string{"New 1", "New 2", "New 3"}) {
		t.Fatalf("unseen only: %v", got)
	}
	if got := texts(duelCandidates(pool, seenGame, seenDuel, 4)); !slices.Equal(got, []string{"New 1", "New 2", "New 3", "Game 1"}) {
		t.Fatalf("game history fills up: %v", got)
	}
	if got := texts(duelCandidates(pool, seenGame, seenDuel, 6)); len(got) != 6 || got[4] != "Duel 1" {
		t.Fatalf("earlier duels last: %v", got)
	}
}
