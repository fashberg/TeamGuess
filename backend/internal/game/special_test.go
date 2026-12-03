package game

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func testDir() *Directory {
	given := []string{"Anna", "Anna", "Anna", "Ben", "Ben", "Carl", "Dora", "Emil", "Anna", "Ben"}
	surname := []string{"Bauer", "Berg", "Huber", "Bach", "Klein", "Weber", "Brandt", "Lang", "Maier", "Schulz"}
	depts := []string{"Sales", "Sales", "Sales", "Sales", "IT", "IT", "IT", "HR", "HR", "Ops"}
	var entries []store.DirEntry
	for i := range given {
		g, s, d := given[i], surname[i], depts[i]
		entries = append(entries, store.DirEntry{ID: uuid.New(), Name: g + " " + s, GivenName: &g, Surname: &s, Department: &d})
	}
	return NewDirectory(entries)
}

func TestNumericOptions(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{1, 2, 3, 7, 12, 50, 243} {
		opts := NumericOptions(n, rng)
		if len(opts) != 4 || opts[0] != n {
			t.Fatalf("n=%d: %v", n, opts)
		}
		seen := map[int]bool{}
		for _, o := range opts {
			if o <= 0 || seen[o] {
				t.Fatalf("n=%d: invalid/duplicate option in %v", n, opts)
			}
			seen[o] = true
		}
	}
}

func TestGenerateSpecialCount(t *testing.T) {
	dir := testDir()
	rng := rand.New(rand.NewPCG(3, 4))
	tmpl := store.SpecialTemplate{ID: uuid.New(), Kind: "count", Field: "given_name", Op: "equals", ValueMode: "fixed",
		Value: "Anna", MinCount: 3, TextDe: "Wie viele {value} arbeiten bei {company}?", TextEn: "x"}
	g, ok := GenerateSpecial(dir, tmpl, "ACME", rng)
	if !ok || g.TextDe != "Wie viele Anna arbeiten bei ACME?" || g.Options[g.Correct].De != "4" {
		t.Fatalf("unexpected: %+v", g)
	}
	// proof: everyone counted, sorted by name
	if g.Reveal == nil || len(g.Reveal.People) != 4 || g.Reveal.People[0].Name != "Anna Bauer" || g.Reveal.People[3].Name != "Anna Maier" {
		t.Fatalf("proof list: %+v", g.Reveal)
	}
	for _, p := range g.Reveal.People {
		if p.Dept == "" || p.ID == uuid.Nil {
			t.Fatalf("proof entry incomplete: %+v", p)
		}
	}
	// total: proof as head count per department, adding up to the answer
	total := store.SpecialTemplate{ID: uuid.New(), Kind: "total", TextDe: "{company}", TextEn: "{company}"}
	g, ok = GenerateSpecial(dir, total, "ACME", rng)
	sum := 0
	for _, f := range g.Reveal.Facts {
		sum += f.Count
	}
	if !ok || g.Reveal.FactsBy != "department" || sum != 10 || g.Options[g.Correct].De != "10" {
		t.Fatalf("total proof: %+v", g.Reveal)
	}
	// condition not met (Carl appears only once)
	tmpl.Value = "Carl"
	if _, ok := GenerateSpecial(dir, tmpl, "ACME", rng); ok {
		t.Fatal("min_count must be enforced")
	}
	// initial: surnames with B → Bauer, Berg, Bach, Brandt
	ini := store.SpecialTemplate{ID: uuid.New(), Kind: "count", Field: "surname_initial", Op: "startsWith", ValueMode: "fixed",
		Value: "B", MinCount: 3, TextDe: "{value}", TextEn: "{value}"}
	g, ok = GenerateSpecial(dir, ini, "ACME", rng)
	if !ok || g.Options[g.Correct].De != strconv.Itoa(4) {
		t.Fatalf("initial: %+v", g)
	}
}

func TestGenerateSpecialMost(t *testing.T) {
	dir := testDir()
	rng := rand.New(rand.NewPCG(5, 6))
	tmpl := store.SpecialTemplate{ID: uuid.New(), Kind: "most", Field: "department", TextDe: "?", TextEn: "?"}
	g, ok := GenerateSpecial(dir, tmpl, "ACME", rng)
	if !ok || g.Options[g.Correct].De != "Sales" || g.Category != "special" {
		t.Fatalf("most: %+v", g)
	}
	// tie at the top → no question
	tmpl.Field = "surname"
	if _, ok := GenerateSpecial(dir, tmpl, "ACME", rng); ok {
		t.Fatal("tie must not produce a question")
	}
}

func TestEffectiveTierMix(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	easier := 0
	for i := 0; i < 3000; i++ {
		et := EffectiveTier(3, rng)
		if et < 1 || et > 3 {
			t.Fatalf("tier out of range: %d", et)
		}
		if et < 3 {
			easier++
		}
	}
	if easier < 800 || easier > 1200 {
		t.Fatalf("expected ~1/3 easier questions, got %d/3000", easier)
	}
}

func TestDailyBonus(t *testing.T) {
	for streak, want := range map[int]int{0: 0, 1: 0, 2: 200, 3: 300, 4: 400, 5: 500, 9: 500} {
		if got := DailyBonus(streak); got != want {
			t.Errorf("day %d: got %d want %d", streak, got, want)
		}
	}
}

func TestDailyBonusOffer(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	date := func(y int, m time.Month, d int) *time.Time { // as from a DATE column: midnight UTC
		v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return &v
	}
	// 00:30 local time on 24.10. = still 23.10. in UTC → the local day counts
	early := time.Date(2026, 10, 24, 0, 30, 0, 0, loc)

	// played yesterday (streak 3) → today day 4, 400 points, still open
	if s, b, c := DailyBonusOffer(date(2026, 10, 23), early, 3, date(2026, 10, 23)); s != 4 || b != 400 || c {
		t.Errorf("yesterday: streak=%d bonus=%d claimed=%v", s, b, c)
	}
	// already played today and bonus already credited
	if s, b, c := DailyBonusOffer(date(2026, 10, 24), early, 4, date(2026, 10, 24)); s != 4 || b != 400 || !c {
		t.Errorf("claimed today: streak=%d bonus=%d claimed=%v", s, b, c)
	}
	// streak broken → day 1, no bonus
	if s, b, c := DailyBonusOffer(date(2026, 10, 20), early, 9, date(2026, 10, 20)); s != 1 || b != 0 || c {
		t.Errorf("broken: streak=%d bonus=%d claimed=%v", s, b, c)
	}
	// never played
	if s, b, c := DailyBonusOffer(nil, early, 0, nil); s != 1 || b != 0 || c {
		t.Errorf("new: streak=%d bonus=%d claimed=%v", s, b, c)
	}
	// 23:30 local time (UTC already the next day) – today's bonus still counts as claimed
	late := time.Date(2026, 10, 24, 23, 30, 0, 0, time.FixedZone("UTC-3", -3*3600))
	if !BonusClaimed(date(2026, 10, 24), late) || BonusClaimed(date(2026, 10, 25), late) {
		t.Error("BonusClaimed must compare the local calendar day")
	}
}

func TestGenerateSpecialEdgeCases(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	empty := NewDirectory(nil)
	for _, kind := range []string{"count", "most", "total"} {
		tmpl := store.SpecialTemplate{ID: uuid.New(), Kind: kind, Field: "department", Op: "equals", ValueMode: "sample",
			MinCount: 2, TextDe: "{value}", TextEn: "{value}"}
		if _, ok := GenerateSpecial(empty, tmpl, "ACME", rng); ok {
			t.Errorf("%s on empty directory must not be playable", kind)
		}
	}
	// "most" with exactly 4 distinct values → 3 distractors, no panic
	var entries []store.DirEntry
	for i, d := range []string{"A", "A", "A", "B", "B", "C", "D"} {
		d, n := d, "P"+strconv.Itoa(i)
		entries = append(entries, store.DirEntry{ID: uuid.New(), Name: n, Department: &d})
	}
	most := store.SpecialTemplate{ID: uuid.New(), Kind: "most", Field: "department", TextDe: "x", TextEn: "x"}
	for i := 0; i < 50; i++ {
		g, ok := GenerateSpecial(NewDirectory(entries), most, "ACME", rng)
		if !ok || len(g.Options) != 4 || g.Options[g.Correct].De != "A" {
			t.Fatalf("most: %+v", g)
		}
	}
	// only 3 distinct values → not playable
	if _, ok := GenerateSpecial(NewDirectory(entries[:6]), most, "ACME", rng); ok {
		t.Error("most with 3 distinct values must not be playable")
	}
}

func TestNewbieWeighting(t *testing.T) {
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	ago := func(days int) *time.Time { d := now.AddDate(0, 0, -days); return &d }
	if !IsNewbie(ago(10), now) || IsNewbie(ago(50), now) || IsNewbie(nil, now) {
		t.Fatal("IsNewbie")
	}
	for _, c := range []struct {
		hire *time.Time
		want float64
	}{{ago(3), NewbieBoost}, {ago(45), NewcomerBoost}, {ago(100), 1}, {nil, 1}, {ago(-5), 1}} {
		if got := NewbieWeight(c.hire, now); got != c.want {
			t.Errorf("weight %v: got %v want %v", c.hire, got, c.want)
		}
	}
	// weighted selection: a newbie among 20 people appears ~1.6× as often, but not constantly
	var entries []store.DirEntry
	recent := time.Now().AddDate(0, 0, -7)
	for i := 0; i < 20; i++ {
		e := store.DirEntry{ID: uuid.New(), Name: fmt.Sprint("P", i)}
		if i == 0 {
			e.HireDate = &recent
		}
		entries = append(entries, e)
	}
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(9, 9))
	hits := 0
	for i := 0; i < 20000; i++ {
		if dir.RandomSubject(rng).ID == entries[0].ID {
			hits++
		}
	}
	share := float64(hits) / 20000 // expected 2.5/21.5 ≈ 11.6 % instead of 5 %
	if share < 0.10 || share > 0.135 {
		t.Fatalf("newbie share %.3f", share)
	}
}

func TestMostRevealFacts(t *testing.T) {
	dir := testDir()
	tmpl := store.SpecialTemplate{ID: uuid.New(), Kind: "most", Field: "department", TextDe: "?", TextEn: "?"}
	g, ok := GenerateSpecial(dir, tmpl, "ACME", rand.New(rand.NewPCG(5, 6)))
	if !ok || g.Reveal == nil || len(g.Reveal.Facts) != 4 {
		t.Fatalf("facts missing: %+v", g)
	}
	f := g.Reveal.Facts
	if f[0].Label != "Sales" || f[0].Count != 4 || !f[0].Correct || f[1].Correct || f[1].Count > f[0].Count || f[3].Count > f[2].Count {
		t.Fatalf("facts not sorted/flagged: %+v", f)
	}
}

func TestSimilarity(t *testing.T) {
	if similarity("Sales DACH", "Sales Nordics") < 0.3 || similarity("Consultant", "Senior Consultant") < 0.5 {
		t.Fatal("similar names should score high")
	}
	if similarity("Entwicklung", "Kundenservice") > 0.4 {
		t.Fatal("different names should score low")
	}
	got := similarFirst("Senior Consultant", []string{"IT Support", "Consultant", "Senior Consultant", "Lead Consultant"})
	if len(got) != 3 || got[2] != "IT Support" {
		t.Fatalf("similarFirst: %v", got)
	}
}

func TestYearsAtCompany(t *testing.T) {
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	d := func(y, m, day int) *time.Time { x := time.Date(y, time.Month(m), day, 0, 0, 0, 0, time.UTC); return &x }
	for _, c := range []struct {
		hire *time.Time
		want int
	}{{d(2019, 3, 1), 7}, {d(2025, 10, 25), 0}, {d(2025, 10, 24), 1}, {nil, 0}, {d(2027, 1, 1), 0}} {
		if got := yearsAtCompany(c.hire, now); got != c.want {
			t.Errorf("%v: got %d want %d", c.hire, got, c.want)
		}
	}
}

func TestQuestionGates(t *testing.T) {
	for _, c := range []struct{ level, need, gate int }{{1, 0, 0}, {4, 0, 0}, {5, 1, 5}, {6, 1, 5}, {7, 2, 7}, {9, 2, 7}, {10, 3, 10}, {14, 3, 10}, {15, 5, 15}, {40, 5, 15}} {
		if n, g := RequiredQuestions(c.level); n != c.need || g != c.gate {
			t.Errorf("level %d: got %d/%d want %d/%d", c.level, n, g, c.need, c.gate)
		}
	}
	if l, n := NextGate(4); l != 5 || n != 1 {
		t.Errorf("next gate from 4: %d/%d", l, n)
	}
	if l, _ := NextGate(15); l != 0 {
		t.Errorf("no gate after 15, got %d", l)
	}
	if g := gateFor(7, 1); !g.Locked || g.Needed != 2 || g.Level != 7 || g.NextLevel != 10 {
		t.Errorf("gateFor: %+v", g)
	}
	if g := gateFor(7, 2); g.Locked {
		t.Error("2 questions unlock level 7")
	}
}

func TestPointsDetail(t *testing.T) {
	for _, el := range []time.Duration{0, 3 * time.Second, 9 * time.Second, 15 * time.Second, 50 * time.Second} {
		b, s := PointsDetail(2, 3, el)
		if b+s != Points(2, 3, el) || (el == speedWindow && s != 0) || (el > speedWindow && s >= 0) || (el == 0 && s <= 0) {
			t.Errorf("elapsed %v: base %d speed %d total %d", el, b, s, Points(2, 3, el))
		}
	}
}

func TestWrongPenalty(t *testing.T) {
	for _, c := range []struct {
		level  int
		points int64
		max    int
		want   int
	}{{2, 5000, 999, 0}, {3, 5000, 999, 150}, {3, 50, 999, 2}, {3, 17, 999, 1}, {3, 16, 999, 0}, {5, 0, 999, 0},
		{10, 1234, 999, 37}, {11, 7597, 72, 72}, {11, 7597, 0, 0}, {3, 1000, 40, 30}} {
		if got := WrongPenalty(c.level, c.points, c.max); got != c.want {
			t.Errorf("level %d points %d max %d: got %d want %d", c.level, c.points, c.max, got, c.want)
		}
	}
}

func TestFastPoints(t *testing.T) {
	for _, c := range []struct {
		difficulty, combo int
		factor            float64
		want              int
	}{{1, 0, 0, 20}, {3, 0, 0, 60}, {3, 2, 0, 72}, {2, 4, 1, 56}, {5, 10, 0, 200}, {5, 25, 0, 200}, {2, 0, 1.5, 60}} {
		if got := FastPoints(c.difficulty, c.combo, c.factor); got != c.want {
			t.Errorf("FastPoints(%d, %d, %v) = %d, want %d", c.difficulty, c.combo, c.factor, got, c.want)
		}
	}
}
