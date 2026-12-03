package game

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func frozenAuto(t *testing.T, dir *Directory) store.QotD {
	t.Helper()
	g := hardAutogen(dir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(1, 1)), func(string) bool { return false }, uuid.Nil)
	if g == nil {
		t.Fatal("no hard question")
	}
	tmpl, subj := g.Template, g.SubjectID
	x := store.QotD{Template: &tmpl, SubjectID: &subj, Day: time.Now()}
	if err := freeze(&x, store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "auto", Template: g.Template,
		Options: g.Options, PhotoOnly: g.PhotoOnly}, Reveal: g.Reveal}, g.Correct, g.Difficulty); err != nil {
		t.Fatal(err)
	}
	return x
}

func TestHardAutogenPrefersHardTemplates(t *testing.T) {
	entries, _ := testDirectory(60)
	dir := NewDirectory(entries)
	g := hardAutogen(dir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(2, 2)), func(string) bool { return false }, uuid.Nil)
	if g == nil || (g.Template != "reports_to" && g.Template != "manager_of") {
		t.Fatalf("expected a hard template, got %+v", g)
	}
	// all question types locked → no question
	if hardAutogen(dir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(2, 2)), func(string) bool { return true }, uuid.Nil) != nil {
		t.Fatal("skip must be respected")
	}
}

// TestHardAutogenUsesNewHardTemplates: short code questions only with short codes enabled, similar names first.
func TestHardAutogenUsesNewHardTemplates(t *testing.T) {
	entries, _ := testDirectory(60) // all with short codes (PAA, PBA, …)
	dir := NewDirectory(entries)
	never := func(string) bool { return false }
	count := func(o GenOpts) map[string]int {
		got := map[string]int{}
		for seed := uint64(0); seed < 40; seed++ {
			if g := hardAutogen(dir, o, rand.New(rand.NewPCG(seed, 7)), never, uuid.Nil); g != nil {
				got[g.Template]++
			}
		}
		return got
	}
	off := count(GenOpts{Level: hardLevel})
	for k := range off {
		if strings.Contains(k, "code") {
			t.Fatalf("Kürzel-Frage ohne Kürzel-Einstellung: %v", off)
		}
	}
	on := count(GenOpts{Level: hardLevel, Shortcodes: true})
	if on["code_photo"] == 0 {
		t.Fatalf("code_photo mit Kürzeln erwartet: %v", on)
	}
	for k := range on {
		if k != "code_photo" && k != "reports_to" {
			t.Fatalf("nur schwerste Stufe erwartet: %v", on)
		}
	}
	// reports_to locked, without short codes → next tier (manager_of; no similar names present)
	skipReports := func(k string) bool { return strings.HasPrefix(k, "reports_to|") }
	if g := hardAutogen(dir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(1, 1)), skipReports, uuid.Nil); g == nil || g.Template != "manager_of" {
		t.Fatalf("manager_of erwartet, got %+v", g)
	}

	// directory with similar names: similar_name_photo from the pool (without managers, without short codes)
	names, _ := nameDirectory()
	ndir := NewDirectory(names)
	got := map[string]int{}
	for seed := uint64(0); seed < 30; seed++ {
		if g := hardAutogen(ndir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(seed, 3)), never, uuid.Nil); g != nil {
			got[g.Template]++
		}
	}
	if got["similar_name_photo"] == 0 {
		t.Fatalf("similar_name_photo erwartet: %v", got)
	}
	// similar names locked → spelling questions of the second tier
	noSimilar := func(k string) bool { return strings.HasPrefix(k, "similar_name_photo|") }
	got = map[string]int{}
	for seed := uint64(0); seed < 30; seed++ {
		if g := hardAutogen(ndir, GenOpts{Level: hardLevel}, rand.New(rand.NewPCG(seed, 3)), noSimilar, uuid.Nil); g != nil {
			got[g.Template]++
		}
	}
	if got["name_spelling"]+got["surname_spelling"] == 0 {
		t.Fatalf("Schreibweise-Fragen erwartet: %v", got)
	}
}

func TestFreezeKeepsRefsServerSide(t *testing.T) {
	entries, _ := testDirectory(60)
	x := frozenAuto(t, NewDirectory(entries))
	if len(x.OptionRefs) != 4 || x.OptionRefs[*x.CorrectIndex] == uuid.Nil {
		t.Fatalf("refs: %v", x.OptionRefs)
	}
	var raw map[string]any
	_ = json.Unmarshal(x.Payload, &raw)
	if b, _ := json.Marshal(raw["options"]); strings.Contains(strings.ToLower(string(b)), `"ref"`) {
		t.Fatalf("refs must not be serialized: %s", b)
	}
}

func TestRepairQotD(t *testing.T) {
	entries, _ := testDirectory(60)
	dir := NewDirectory(entries)
	x := frozenAuto(t, dir)
	rng := rand.New(rand.NewPCG(3, 3))

	// unchanged directory → nothing to do
	if changed, replace, err := repairQotD(dir, &x, true, rng); err != nil || changed || replace {
		t.Fatalf("no-op expected: %v %v %v", changed, replace, err)
	}

	// distractor person drops out → only this answer is replaced, correct answer + position stay
	wrong := (*x.CorrectIndex + 1) % 4
	gone := x.OptionRefs[wrong]
	correctBefore := x.OptionRefs[*x.CorrectIndex]
	dir2 := NewDirectory(without(entries, gone))
	changed, replace, err := repairQotD(dir2, &x, true, rng)
	if err != nil || !changed || replace {
		t.Fatalf("expected correction: %v %v %v", changed, replace, err)
	}
	if x.OptionRefs[wrong] == gone || x.OptionRefs[*x.CorrectIndex] != correctBefore || dir2.Get(x.OptionRefs[wrong]) == nil {
		t.Fatalf("bad correction: %v", x.OptionRefs)
	}

	// target person drops out → replace the whole question
	dir3 := NewDirectory(without(entries, *x.SubjectID))
	if _, replace, _ := repairQotD(dir3, &x, true, rng); !replace {
		t.Fatal("missing subject must trigger replace")
	}

	// personalized question no longer active → replace
	qid := uuid.New()
	x.QuestionID = &qid
	if _, replace, _ := repairQotD(dir, &x, false, rng); !replace {
		t.Fatal("inactive question must trigger replace")
	}
}

func TestExcludedFromQotD(t *testing.T) {
	subj, correct, other := uuid.New(), uuid.New(), uuid.New()
	c := 1
	x := store.QotD{SubjectID: &subj, CorrectIndex: &c, OptionRefs: []uuid.UUID{other, correct, uuid.New(), uuid.New()}}
	if !excludedFromQotD(x, subj) || !excludedFromQotD(x, correct) || excludedFromQotD(x, other) {
		t.Fatal("exclusion rules")
	}
}

func without(entries []store.DirEntry, id uuid.UUID) []store.DirEntry {
	var out []store.DirEntry
	for _, e := range entries {
		if e.ID != id {
			out = append(out, e)
		}
	}
	return out
}
