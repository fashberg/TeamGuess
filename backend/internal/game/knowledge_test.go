package game

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func TestFacetMappingCoversTemplates(t *testing.T) {
	for _, tmpl := range Templates {
		f := FacetOf(tmpl.Key)
		if f == FacetNone {
			t.Errorf("template %s has no facet", tmpl.Key)
		}
		if ParseFacet(f.String()) != f {
			t.Errorf("facet %v does not round-trip", f)
		}
	}
	if FacetOf(SpecialPrefix+"x") != FacetNone {
		t.Error("specials must not be tracked")
	}
	// department → person: the correct person's department is learned, not their face
	if FacetOf("dept_member") != FacetDepartment || FacetOf("photo_department") != FacetDepartment || FacetOf("photo_who") != FacetFace {
		t.Error("unexpected mapping")
	}
}

func TestKnowItemApply(t *testing.T) {
	now := time.Now()
	var it KnowItem
	it = it.Apply("correct", now)
	if it.Mastered() || it.Streak != 1 || it.MasteredAt != nil {
		t.Fatalf("one correct must not master: %+v", it)
	}
	it = it.Apply("correct", now.Add(time.Minute))
	if !it.Mastered() || it.MasteredAt == nil {
		t.Fatalf("two correct in a row must master: %+v", it)
	}
	first := *it.MasteredAt
	it = it.Apply("correct", now.Add(2*time.Minute))
	if !it.MasteredAt.Equal(first) || it.Correct != 3 {
		t.Fatalf("mastered_at must stay at first mastery: %+v", it)
	}
	it = it.Apply("wrong", now.Add(3*time.Minute))
	if it.Mastered() || it.Streak != 0 || it.Wrong != 1 || it.MasteredAt != nil {
		t.Fatalf("wrong must reset: %+v", it)
	}
	it = it.Apply("correct", now).Apply("correct", now).Apply("skipped", now)
	if it.Mastered() || it.Wrong != 1 || it.Streak != 0 {
		t.Fatalf("skip resets streak but is not wrong: %+v", it)
	}
}

func TestKnowItemWeights(t *testing.T) {
	now := time.Now()
	weak := KnowItem{Wrong: 1, LastSeen: now}
	learning := KnowItem{Correct: 1, Streak: 1, LastSeen: now}
	mastered := KnowItem{Correct: 2, Streak: 2, LastSeen: now}
	due := KnowItem{Correct: 2, Streak: 2, LastSeen: now.Add(-RefreshAfter - time.Hour)}
	if !(weightUnseen > weak.Weight(now) && weak.Weight(now) > learning.Weight(now) &&
		learning.Weight(now) > due.Weight(now) && due.Weight(now) > mastered.Weight(now) && mastered.Weight(now) > 0) {
		t.Fatal("expected unseen > weak > learning > refresh-due > mastered > 0")
	}
}

func TestTrainerPrecedence(t *testing.T) {
	off, on := false, true
	cases := []struct {
		tenant *bool
		player bool
		want   bool
	}{{nil, true, true}, {nil, false, false}, {&on, true, true}, {&off, true, false}, {&off, false, false}}
	for _, c := range cases {
		tn := store.Tenant{Settings: store.TenantSettings{LearnTrainer: c.tenant}}
		if got := TrainerActive(tn, c.player); got != c.want {
			t.Errorf("tenant=%v player=%v: got %v", c.tenant, c.player, got)
		}
	}
}

// knowRows: entries for the people ids (facet f) with the given state.
func knowRows(ids []uuid.UUID, f KnowFacet, streak, wrong int, seen time.Time) []store.KnowledgeRow {
	out := make([]store.KnowledgeRow, len(ids))
	for i, id := range ids {
		out[i] = store.KnowledgeRow{SubjectID: id, Facet: f.String(), Correct: streak, Wrong: wrong, Streak: streak, LastSeenAt: seen}
	}
	return out
}

// countSubjects draws n questions and counts the subjects per template facet.
func countSubjects(dir *Directory, player uuid.UUID, o GenOpts, n int, seed uint64) map[KnowFacet]map[uuid.UUID]int {
	rng := rand.New(rand.NewPCG(seed, seed))
	out := map[KnowFacet]map[uuid.UUID]int{}
	for i := 0; i < n; i++ {
		g := GenerateRandom(dir, player, o, rng, nil, nil)
		if g == nil {
			continue
		}
		f := FacetOf(g.Template)
		if out[f] == nil {
			out[f] = map[uuid.UUID]int{}
		}
		out[f][g.SubjectID]++
	}
	return out
}

func sumOver(m map[uuid.UUID]int, ids []uuid.UUID) int {
	s := 0
	for _, id := range ids {
		s += m[id]
	}
	return s
}

// TestTrainerPrefersUnseen: unseen > weak > mastered (per person), mastered rarely, but not never.
func TestTrainerPrefersUnseen(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	var others []uuid.UUID
	for _, u := range dir.Users {
		if u.ID != player {
			others = append(others, u.ID)
		}
	}
	mastered, weak, unseen := others[:20], others[20:40], others[40:]
	now := time.Now()
	rows := append(knowRows(mastered, FacetFace, 2, 0, now), knowRows(weak, FacetFace, 0, 1, now)...)
	know := NewKnowledge(rows).View(dir, player, now)
	counts := countSubjects(dir, player, GenOpts{Level: 1, Know: know}, 20000, 42)[FacetFace]
	m, w, u := float64(sumOver(counts, mastered))/20, float64(sumOver(counts, weak))/20, float64(sumOver(counts, unseen))/float64(len(unseen))
	t.Logf("face questions per person: unseen %.1f, weak %.1f, mastered %.1f", u, w, m)
	if !(u > w && w > 5*m) {
		t.Fatalf("expected unseen > weak >> mastered, got %.1f / %.1f / %.1f", u, w, m)
	}
	if m == 0 {
		t.Fatal("mastered people must still come back occasionally")
	}
	if u/m < 15 {
		t.Fatalf("mastered should be rare: ratio %.1f", u/m)
	}
	// without trainer: all about equally often
	plain := countSubjects(dir, player, GenOpts{Level: 1}, 20000, 42)[FacetFace]
	pm, pu := float64(sumOver(plain, mastered))/20, float64(sumOver(plain, unseen))/float64(len(unseen))
	if pu/pm > 1.5 || pm/pu > 1.5 {
		t.Fatalf("without trainer selection must be unchanged: %.1f vs %.1f", pu, pm)
	}
}

// TestTrainerPerFacet: face mastered, department unknown → the same people keep appearing as
// department questions, face questions become rarer.
func TestTrainerPerFacet(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	var all []uuid.UUID
	for _, u := range dir.Users {
		all = append(all, u.ID)
	}
	now := time.Now()
	know := NewKnowledge(knowRows(all, FacetFace, 3, 0, now)).View(dir, player, now)
	on := countSubjects(dir, player, GenOpts{Level: 1, Know: know}, 6000, 7)
	off := countSubjects(dir, player, GenOpts{Level: 1}, 6000, 7)
	total := func(m map[uuid.UUID]int) int { return sumOver(m, all) }
	faceOn, deptOn := total(on[FacetFace]), total(on[FacetDepartment])
	faceOff, deptOff := total(off[FacetFace]), total(off[FacetDepartment])
	t.Logf("face share on=%.2f off=%.2f", float64(faceOn)/float64(faceOn+deptOn), float64(faceOff)/float64(faceOff+deptOff))
	if float64(faceOn)/float64(faceOn+deptOn) > 0.6*float64(faceOff)/float64(faceOff+deptOff) {
		t.Fatal("mastered faces should make face questions clearly rarer")
	}
	if faceOn == 0 {
		t.Fatal("face questions must not vanish (level progression)")
	}
	// department questions cover (almost) all people even though their faces are mastered
	if n := len(on[FacetDepartment]); n < len(all)-5 {
		t.Fatalf("department questions cover only %d of %d people", n, len(all))
	}
}

// TestTrainerCoverage: simulation of a player who answers everything correctly. With the trainer she gets to know
// more people for the same number of face questions, and known people aren't repeated constantly.
func TestTrainerCoverage(t *testing.T) {
	entries, player := testDirectory(80)
	dir := NewDirectory(entries)
	run := func(trainer bool) (covered, maxAsk int) {
		rng := rand.New(rand.NewPCG(9, 9))
		k := NewKnowledge(nil)
		asks := map[uuid.UUID]int{}
		now := time.Now()
		for i, faces := 0, 0; i < 5000 && faces < 100; i++ { // compare per 100 face questions
			o := GenOpts{Level: 1}
			if trainer {
				o.Know = k.View(dir, player, now)
			}
			g := GenerateRandom(dir, player, o, rng, nil, nil)
			if g == nil || FacetOf(g.Template) != FacetFace {
				continue
			}
			faces++
			asks[g.SubjectID]++
			it, _ := k.Get(g.SubjectID, FacetFace)
			k = k.with(g.SubjectID, FacetFace, it.Apply("correct", now))
		}
		for _, n := range asks {
			maxAsk = max(maxAsk, n)
		}
		return len(asks), maxAsk
	}
	cOn, mOn := run(true)
	cOff, mOff := run(false)
	t.Logf("trainer: %d people, max %d asks; without: %d people, max %d asks", cOn, mOn, cOff, mOff)
	if cOn <= cOff || mOn >= mOff {
		t.Fatalf("trainer should cover more people with fewer repeats")
	}
	if mOn >= 5 {
		t.Fatalf("known people asked %d times", mOn)
	}
}

func TestKnowledgeWithIsCopyOnWrite(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	k1 := NewKnowledge(knowRows([]uuid.UUID{a}, FacetFace, 1, 0, time.Now()))
	k2 := k1.with(b, FacetFace, KnowItem{Streak: 2})
	if _, ok := k1.Get(b, FacetFace); ok {
		t.Fatal("original must stay unchanged")
	}
	if _, ok := k2.Get(a, FacetFace); !ok || k2.Len() != 2 {
		t.Fatal("copy must contain old and new entries")
	}
}

func TestKnowledgeProgress(t *testing.T) {
	entries, player := testDirectory(30)
	dir := NewDirectory(entries)
	var ids []uuid.UUID
	for _, u := range dir.Users[:10] {
		if u.ID != player {
			ids = append(ids, u.ID)
		}
	}
	now := time.Now()
	rows := append(knowRows(ids[:4], FacetFace, 2, 0, now), knowRows(ids[4:], FacetFace, 1, 0, now)...)
	rows = append(rows, store.KnowledgeRow{SubjectID: player, Facet: "face", Streak: 5}) // oneself doesn't count
	p := NewKnowledge(rows).Progress(dir, player, false)
	face := p["face"]
	if face.Total != 29 || face.Seen != len(ids) || face.Mastered != 4 {
		t.Fatalf("face progress %+v", face)
	}
	if _, ok := p["code"]; ok {
		t.Fatal("code facet only with shortcodes")
	}
	if p["department"].Total != 29 || p["title"].Total != 29 {
		t.Fatalf("progress %+v", p)
	}
}

// BenchmarkGenerateWithTrainer: selection with 2000 people and ~4000 knowledge entries (view rebuilt per question).
func BenchmarkGenerateWithTrainer(b *testing.B) {
	dir := NewDirectory(syntheticOrg(2000, 1))
	player := dir.Users[1234].ID
	ds := dir.ComputeDistances(player)
	var rows []store.KnowledgeRow
	now := time.Now()
	for i, u := range dir.Users {
		if i%2 == 0 {
			rows = append(rows, knowRows([]uuid.UUID{u.ID}, FacetFace, i%3, i%2, now)...)
			rows = append(rows, knowRows([]uuid.UUID{u.ID}, FacetDepartment, i%4, 0, now)...)
		}
	}
	k := NewKnowledge(rows)
	rng := rand.New(rand.NewPCG(1, 1))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		o := GenOpts{Level: 1 + i%10, Dist: ds, Know: k.View(dir, player, now)}
		GenerateRandom(dir, player, o, rng, nil, nil)
	}
}

func BenchmarkGenerateWithoutTrainer(b *testing.B) {
	dir := NewDirectory(syntheticOrg(2000, 1))
	player := dir.Users[1234].ID
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(1, 1))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GenerateRandom(dir, player, GenOpts{Level: 1 + i%10, Dist: ds}, rng, nil, nil)
	}
}

// TestTrainerImpliedFace: people whose department the player knows (mastered) rarely appear as "Wer ist das?",
// unless their face was answered wrongly last time.
func TestTrainerImpliedFace(t *testing.T) {
	entries, player := testDirectory(60)
	dir := NewDirectory(entries)
	var others []uuid.UUID
	for _, u := range dir.Users {
		if u.ID != player {
			others = append(others, u.ID)
		}
	}
	known, wrongFace, unseen := others[:20], others[20:25], others[25:]
	now := time.Now()
	rows := append(knowRows(known, FacetDepartment, 2, 0, now), knowRows(known, FacetTitle, 2, 0, now)...)
	rows = append(rows, knowRows(wrongFace, FacetDepartment, 2, 0, now)...)
	rows = append(rows, knowRows(wrongFace, FacetTitle, 2, 0, now)...)
	rows = append(rows, knowRows(wrongFace, FacetFace, 0, 1, now)...)
	v := NewKnowledge(rows).View(dir, player, now)
	if w := v.Weight(known[0], FacetFace); w > 0.05 {
		t.Fatalf("face of a well-known person: weight %.2f", w)
	}
	if w := v.Weight(wrongFace[0], FacetFace); w < 0.6 {
		t.Fatalf("face answered wrongly must stay weak: %.2f", w)
	}
	if w := v.Weight(unseen[0], FacetFace); w != 1 {
		t.Fatalf("unseen face: %.2f", w)
	}
	counts := countSubjects(dir, player, GenOpts{Level: 1, Know: v}, 20000, 11)[FacetFace]
	k, u := float64(sumOver(counts, known))/float64(len(known)), float64(sumOver(counts, unseen))/float64(len(unseen))
	t.Logf("face questions per person: known via department %.1f, unseen %.1f", k, u)
	if u < 10*k {
		t.Fatalf("known people should rarely be face questions: %.1f vs %.1f", k, u)
	}
}
