package game

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func TestLevelCurve(t *testing.T) {
	if got := LevelFromXP(0); got.Level != 1 || got.XPNeeds != 100 {
		t.Fatalf("level at 0 xp = %+v", got)
	}
	if got := LevelFromXP(99); got.Level != 1 {
		t.Fatalf("99 xp should be level 1, got %d", got.Level)
	}
	if got := LevelFromXP(100); got.Level != 2 || got.XPIn != 0 {
		t.Fatalf("100 xp should be level 2 start, got %+v", got)
	}
	// Every level costs more (always harder).
	for l := 1; l < 50; l++ {
		if XPForNext(l+1) <= XPForNext(l) {
			t.Fatalf("level %d not harder than %d", l+1, l)
		}
	}
	if Tier(1) != 1 || Tier(4) != 2 || Tier(100) != 5 {
		t.Fatal("tier mapping")
	}
}

func TestPoints(t *testing.T) {
	cases := []struct {
		el   time.Duration
		want int
	}{{0, 60}, {3 * time.Second, 60}, {6 * time.Second, 47}, {10 * time.Second, 30}, {20 * time.Second, 25},
		{40 * time.Second, 14}, {59 * time.Second, 4}, {time.Minute, 3}}
	for _, c := range cases {
		if got := Points(3, 0, c.el); got != c.want {
			t.Errorf("Points(3, 0, %v) = %d, want %d", c.el, got, c.want)
		}
	}
	if Points(1, 10, speedWindow) != 20 || Points(1, 50, speedWindow) != 20 {
		t.Fatal("combo multiplier should cap at x2")
	}
	if Points(1, 0, time.Minute) != 1 {
		t.Fatal("minimum 1 point")
	}
}

func TestStreak(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse("2006-01-02", s); return v }
	last := d("2026-10-23")
	if s, first := NextStreak(&last, d("2026-10-24"), 4); s != 5 || !first {
		t.Fatal("consecutive day")
	}
	if s, first := NextStreak(&last, d("2026-10-23"), 4); s != 4 || first {
		t.Fatal("same day")
	}
	if s, _ := NextStreak(&last, d("2026-10-26"), 4); s != 1 {
		t.Fatal("gap resets")
	}
	if s, first := NextStreak(nil, d("2026-10-26"), 0); s != 1 || !first {
		t.Fatal("first play")
	}
}

func TestDeactivationRules(t *testing.T) {
	cases := []struct {
		name string
		s    QuestionStats
		want string
	}{
		{"too few plays", QuestionStats{Plays: 10, Correct: 0}, ""},
		{"low accuracy", QuestionStats{Plays: 11, Correct: 2}, ReasonLowAccuracy},
		{"ok accuracy", QuestionStats{Plays: 11, Correct: 3}, ""},
		{"skip rate", QuestionStats{Plays: 5, Correct: 3, Skips: 6}, ReasonSkipRate},
		{"skip rate at 50%", QuestionStats{Plays: 6, Correct: 3, Skips: 6}, ""},
	}
	for _, c := range cases {
		if got := CheckRules(c.s); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	now := time.Now()
	old := now.Add(-9 * 7 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	if !CheckStale(&old, nil, now) || CheckStale(&recent, &old, now) || CheckStale(nil, nil, now) {
		t.Fatal("stale rule")
	}
}

func TestRankScorePrefersHealthyQuestions(t *testing.T) {
	healthy := RankScore(QuestionStats{Plays: 40, Correct: 20})
	tooHard := RankScore(QuestionStats{Plays: 40, Correct: 5})
	skipped := RankScore(QuestionStats{Plays: 40, Correct: 20, Skips: 30})
	if !(healthy > tooHard && healthy > skipped) {
		t.Fatalf("healthy=%f hard=%f skipped=%f", healthy, tooHard, skipped)
	}
	if RankScore(QuestionStats{Plays: 0}) <= RankScore(QuestionStats{Plays: 12, Correct: 1}) {
		t.Fatal("fresh questions should get a boost")
	}
}

func testDirectory(n int) ([]store.DirEntry, uuid.UUID) {
	depts := []string{"Vertrieb", "Marketing", "IT", "Finanzen", "Personal"}
	deptIDs := make([]uuid.UUID, len(depts))
	for i := range deptIDs {
		deptIDs[i] = uuid.New()
	}
	titles := []string{"Manager", "Engineer", "Analyst", "Designer", "Lead", "Specialist"}
	var out []store.DirEntry
	for i := 0; i < n; i++ {
		di := i % len(depts)
		dn, tn := depts[di], titles[i%len(titles)]
		photo := fmt.Sprintf("t/photos/%d.jpg", i)
		e := store.DirEntry{ID: uuid.New(), Name: "Person " + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			DepartmentID: &deptIDs[di], Department: &dn, Title: &tn, PhotoKey: &photo}
		upn := fmt.Sprintf("p%c%c@example.com", 'a'+i%26, 'a'+i/26) // short codes "PAA", "PBA", …
		e.UPN = &upn
		if i%3 != 0 { // two thirds with a start date (1–9 years)
			h := time.Now().AddDate(-(1 + i%9), 0, -10)
			e.HireDate = &h
		}
		if i > 0 {
			m := out[0].ID
			if i > 5 {
				m = out[i%5+1].ID
			}
			e.ManagerID = &m
		}
		out = append(out, e)
	}
	return out, out[7].ID
}

func TestGeneratorsProduceValidQuestions(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(1, 2))
	for _, tmpl := range Templates {
		if tmpl.Pool != nil && len(tmpl.Pool(dir)) == 0 {
			continue // rare condition (similar names) – separate test
		}
		for tier := tmpl.MinTier; tier <= 5; tier++ {
			produced := 0
			o := GenOpts{Level: max(tmpl.MinLevel, (tier-1)*3+1), Shortcodes: true}
			for _, subj := range dir.Users {
				g, ok := Generate(dir, &tmpl, subj, player, tier, o, rng)
				if !ok {
					continue
				}
				produced++
				if len(g.Options) != 4 || g.Correct < 0 || g.Correct > 3 {
					t.Fatalf("%s: invalid options %+v", tmpl.Key, g)
				}
				seen := map[string]bool{}
				for _, o := range g.Options {
					key := o.De
					if tmpl.PhotoOnly {
						key = o.Image
						if o.De != "" || o.Image == "" {
							t.Fatalf("%s: photo-only option must have a photo and no name: %+v", tmpl.Key, o)
						}
					}
					if seen[key] {
						t.Fatalf("%s: duplicate option %q", tmpl.Key, key)
					}
					seen[key] = true
				}
				if g.SubjectID == player {
					t.Fatalf("%s: player is subject", tmpl.Key)
				}
			}
			if produced == 0 {
				t.Errorf("%s tier %d: nothing generated", tmpl.Key, tier)
			}
		}
	}
}

func TestCorrectAnswersAreCorrect(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(3, 4))
	for i := 0; i < 300; i++ {
		g := GenerateRandom(dir, player, GenOpts{Level: 13}, rng, nil, nil)
		if g == nil {
			t.Fatal("no question")
		}
		subj := dir.Get(g.SubjectID)
		answer := g.Options[g.Correct].De
		switch g.Template {
		case "photo_who", "dept_member", "reports_to":
			if answer != subj.Name {
				t.Fatalf("%s: answer %q != %q", g.Template, answer, subj.Name)
			}
		case "name_department", "photo_department":
			if answer != *subj.Department {
				t.Fatalf("%s: wrong department", g.Template)
			}
		case "name_title":
			if answer != *subj.Title {
				t.Fatalf("%s: wrong title", g.Template)
			}
		case "name_photo":
			if g.Options[g.Correct].Image != *subj.PhotoKey {
				t.Fatalf("name_photo: wrong photo")
			}
		case "manager_of":
			if answer != dir.Get(*subj.ManagerID).Name {
				t.Fatalf("manager_of: wrong manager")
			}
		}
		if g.Template == "dept_member" {
			for j, o := range g.Options {
				if j == g.Correct {
					continue
				}
				for _, u := range dir.Users {
					if u.Name == o.De && *u.DepartmentID == *subj.DepartmentID {
						t.Fatal("dept_member: distractor works in same department")
					}
				}
			}
		}
	}
}

func TestExcludedUsersNeverAppear(t *testing.T) {
	entries, player := testDirectory(40)
	entries[3].Excluded = true
	hidden := entries[3].Name
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(5, 6))
	for i := 0; i < 500; i++ {
		g := GenerateRandom(dir, player, GenOpts{Level: 13}, rng, nil, nil)
		for _, o := range g.Options {
			if o.De == hidden {
				t.Fatal("excluded user appeared as option")
			}
		}
	}
}

func TestGenerateRandomEmptyDirectory(t *testing.T) {
	// Regression: an empty tenant (no import yet) must not panic (IntN(0)).
	if g := GenerateRandom(NewDirectory(nil), uuid.Nil, GenOpts{Level: 4}, rand.New(rand.NewPCG(1, 1)), nil, nil); g != nil {
		t.Fatal("expected nil for empty directory")
	}
}

func TestNoPersonRepeatsWithinWindow(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	rng := rand.New(rand.NewPCG(9, 9))
	var history []uuid.UUID // target people in order
	for i := 0; i < 200; i++ {
		avoid := map[uuid.UUID]bool{}
		for j := len(history) - 1; j >= 0 && j >= len(history)-RecentPersonWindow; j-- {
			avoid[history[j]] = true
		}
		g := GenerateRandom(dir, player, GenOpts{Level: 13}, rng, nil, avoid)
		if g == nil {
			t.Fatal("no question")
		}
		person := g.SubjectID
		if g.Reveal != nil && g.Reveal.UserID != nil {
			person = *g.Reveal.UserID
		}
		if avoid[person] || avoid[g.SubjectID] {
			t.Fatalf("question %d repeats a person from the last %d", i, RecentPersonWindow)
		}
		history = append(history, person)
		if person != g.SubjectID {
			history = append(history, g.SubjectID)
		}
	}
}
