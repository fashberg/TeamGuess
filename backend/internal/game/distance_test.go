package game

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/store"
)

// orgBuilder: small helper scaffold for constructed org charts.
type orgBuilder struct {
	entries []store.DirEntry
	ids     map[string]uuid.UUID
	depts   map[string]uuid.UUID
}

func newOrg() *orgBuilder {
	return &orgBuilder{ids: map[string]uuid.UUID{}, depts: map[string]uuid.UUID{}}
}

// add: person name with manager (empty = root), department and location (empty = none).
func (o *orgBuilder) add(name, manager, dept, loc string) {
	id := uuid.New()
	o.ids[name] = id
	e := store.DirEntry{ID: id, Name: name}
	if manager != "" {
		m, ok := o.ids[manager]
		if !ok {
			m = uuid.New() // unknown manager → root
		}
		e.ManagerID = &m
	}
	if dept != "" {
		did, ok := o.depts[dept]
		if !ok {
			did = uuid.New()
			o.depts[dept] = did
		}
		dn := dept
		e.DepartmentID, e.Department = &did, &dn
	}
	if loc != "" {
		l := loc
		e.Location = &l
	}
	o.entries = append(o.entries, e)
}

func (o *orgBuilder) dir() *Directory { return NewDirectory(o.entries) }

func dist(t *testing.T, ds *Distances, o *orgBuilder, name string) float64 {
	t.Helper()
	d, ok := ds.Of(o.ids[name])
	if !ok {
		t.Fatalf("no distance for %s", name)
	}
	return d
}

func TestTreeDistances(t *testing.T) {
	o := newOrg()
	o.add("CEO", "", "", "")
	o.add("CFO", "", "", "") // second root
	o.add("HeadA", "CEO", "", "")
	o.add("HeadB", "CEO", "", "")
	for i := 1; i <= 3; i++ {
		o.add(fmt.Sprintf("A%d", i), "HeadA", "", "")
		o.add(fmt.Sprintf("B%d", i), "HeadB", "", "")
	}
	o.add("B1a", "B1", "", "")
	o.add("Orphan", "Gone", "", "") // manager not (or no longer) in the directory → root
	d := o.dir()
	ds := d.ComputeDistances(o.ids["A1"])
	want := map[string]float64{"A1": 0, "HeadA": 1, "A2": 2, "CEO": 2, "HeadB": 3, "B1": 4, "B1a": 5,
		"CFO": 4, "Orphan": 4} // roots via the super root: depth(a)+depth(b)+2
	for name, w := range want {
		if got := dist(t, ds, o, name); got != w {
			t.Errorf("d(A1,%s) = %v, want %v", name, got, w)
		}
	}
	if d.ComputeDistances(uuid.New()) != nil {
		t.Fatal("unknown player must yield nil")
	}
	var nilDs *Distances
	if _, ok := nilDs.Of(o.ids["A1"]); ok {
		t.Fatal("nil distances must be unknown")
	}
}

func TestDistanceModifiers(t *testing.T) {
	o := newOrg()
	o.add("CEO", "", "Board", "HQ")
	o.add("Head", "CEO", "Sales", "HQ")
	o.add("P", "Head", "Sales", "HQ")
	o.add("Mate", "Head", "Sales", "hq ") // same location (case and whitespace don't matter)
	o.add("Remote", "Head", "Sales", "Remote")
	o.add("Other", "Head", "IT", "Berlin")
	ds := o.dir().ComputeDistances(o.ids["P"])
	for name, w := range map[string]float64{
		"Mate":   0.5, // 2 − 1 − 0.5
		"Remote": 1,   // 2 − 1
		"Other":  2,   // nothing in common
		"Head":   0.5, // 1 − 1 − 0.5 → minimum 0.5
		"CEO":    1.5, // 2 − 0.5
	} {
		if got := dist(t, ds, o, name); got != w {
			t.Errorf("d(P,%s) = %v, want %v", name, got, w)
		}
	}
}

func TestTreeCycles(t *testing.T) {
	o := newOrg()
	for _, n := range []string{"X", "Y", "Z", "W", "Self"} {
		o.add(n, "", "", "")
	}
	set := func(a, b string) { m := o.ids[b]; o.entries[indexOf(o, a)].ManagerID = &m }
	set("X", "Y")
	set("Y", "Z")
	set("Z", "X") // cycle X → Y → Z → X
	set("W", "X")
	set("Self", "Self") // own manager
	d := o.dir()
	roots := 0
	for _, p := range d.tree.parent {
		if p < 0 {
			roots++
		}
	}
	if roots != 2 { // one cycle member + self
		t.Fatalf("roots = %d, want 2", roots)
	}
	ds := d.ComputeDistances(o.ids["W"])
	for _, n := range []string{"X", "Y", "Z", "Self"} {
		if v := dist(t, ds, o, n); v <= 0 || v > 6 {
			t.Errorf("d(W,%s) = %v", n, v)
		}
	}
	if v := dist(t, ds, o, "X"); v != 1 {
		t.Errorf("d(W,X) = %v, want 1", v)
	}
}

func indexOf(o *orgBuilder, name string) int {
	for i, e := range o.entries {
		if e.ID == o.ids[name] {
			return i
		}
	}
	return -1
}

// syntheticOrg: n people as a 5-ary tree (depth ~log5 n), departments from level 2, 4 locations, all with photo.
func syntheticOrg(n int, seed uint64) []store.DirEntry {
	rng := rand.New(rand.NewPCG(seed, seed))
	entries := make([]store.DirEntry, n)
	depth := make([]int, n)
	dept := make([]int, n)
	locs := []string{"Hamburg", "Berlin", "München", "Remote"}
	deptIDs := map[int]uuid.UUID{}
	for i := range entries {
		e := &entries[i]
		e.ID = uuid.New()
		e.Name = fmt.Sprintf("Person %04d", i)
		key := fmt.Sprintf("p/%d.jpg", i)
		e.PhotoKey = &key
		title := fmt.Sprintf("Titel %d", i%17)
		e.Title = &title
		l := locs[rng.IntN(len(locs))]
		e.Location = &l
		dept[i] = 0
		if i > 0 {
			m := (i - 1) / 5
			e.ManagerID = &entries[m].ID
			depth[i] = depth[m] + 1
			dept[i] = dept[m]
			if depth[i] == 2 {
				dept[i] = i // each level-2 manager leads their own department
			}
		}
		did, ok := deptIDs[dept[i]]
		if !ok {
			did = uuid.New()
			deptIDs[dept[i]] = did
		}
		dn := fmt.Sprintf("Abteilung %d", dept[i])
		e.DepartmentID, e.Department = &did, &dn
	}
	return entries
}

func TestTierBandsSubjectDistribution(t *testing.T) {
	dir := NewDirectory(syntheticOrg(400, 7))
	player := dir.Users[len(dir.Users)-1].ID // leaf deep in the tree
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(42, 42))
	const draws = 20000
	means := make([]float64, 6)
	for tier := 1; tier <= 5; tier++ {
		p := newSubjectPicker(dir, ds, player)
		sum, inBand, far, self := 0.0, 0, 0, 0
		band := BandFor(tier)
		for i := 0; i < draws; i++ {
			s := p.pick(rng, tier, FacetNone)
			if s.ID == player {
				self++
			}
			d, _ := ds.Of(s.ID)
			sum += d
			if band.Weight(d) == 1 {
				inBand++
			}
			if d >= 7 {
				far++
			}
		}
		means[tier] = sum / draws
		t.Logf("tier %d: mean distance %.2f, in band %.0f%%, far %.0f%%, self %d", tier, means[tier],
			100*float64(inBand)/draws, 100*float64(far)/draws, self)
		if far == 0 {
			t.Errorf("tier %d: far people starved", tier)
		}
		if tier == 1 && float64(inBand)/draws < 0.5 {
			t.Errorf("tier 1: only %d/%d in band", inBand, draws)
		}
		if tier > 1 && means[tier] <= means[tier-1] {
			t.Errorf("tier %d mean %.2f not farther than tier %d (%.2f)", tier, means[tier], tier-1, means[tier-1])
		}
	}
	// Without distances: old distribution (newbie weighting) – picker falls back to RandomSubject.
	if p := newSubjectPicker(dir, nil, player); p.pick(rng, 1, FacetNone) == nil {
		t.Fatal("picker without distances")
	}
	// distances of a different directory state are ignored
	other := NewDirectory(syntheticOrg(50, 1))
	if p := newSubjectPicker(other, ds, player); p.dist != nil {
		t.Fatal("foreign distances must be ignored")
	}
}

func TestDistractorsAtSimilarDistance(t *testing.T) {
	dir := NewDirectory(syntheticOrg(400, 3))
	player := dir.Users[200].ID
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(5, 5))
	avgGap := func(o GenOpts, key string) (float64, int, float64) {
		tmpl := TemplateByKey(key)
		sum, n, close, toCorrect := 0.0, 0, 0, 0.0
		for i := 0; i < 400; i++ {
			subj := dir.Users[rng.IntN(len(dir.Users))]
			g, ok := Generate(dir, tmpl, subj, player, 1, o, rng)
			if !ok {
				continue
			}
			dc, _ := ds.Of(*g.Reveal.UserID)
			for _, op := range g.Options {
				if op.Ref == nil || *op.Ref == *g.Reveal.UserID {
					continue
				}
				if *op.Ref == player {
					t.Fatal("player must never be an option")
				}
				dx, _ := ds.Of(*op.Ref)
				if dd, ok := dir.ComputeDistances(*g.Reveal.UserID).Of(*op.Ref); ok {
					toCorrect += dd
				}
				sum += math.Abs(dx - dc)
				n++
				if math.Abs(dx-dc) <= 1 {
					close++
				}
			}
			if key == "dept_member" { // correctness: distractors not from the department
				for _, op := range g.Options {
					if *op.Ref != subj.ID && dir.Get(*op.Ref).InDepartment(*subj.DepartmentID) {
						t.Fatal("dept_member distractor from the same department")
					}
				}
			}
		}
		return sum / float64(n), close * 100 / n, toCorrect / float64(n)
	}
	// baseline: mean org distance between two random people
	base, bn := 0.0, 0
	for i := 0; i < 2000; i++ {
		a, b := dir.Users[rng.IntN(len(dir.Users))], dir.Users[rng.IntN(len(dir.Users))]
		if d, ok := dir.ComputeDistances(a.ID).Of(b.ID); ok && a != b {
			base += d
			bn++
		}
	}
	base /= float64(bn)
	// distractors come from close to the correct person (closeBand) – hence also at a similar distance to the
	// player, with or without the player's distances
	for _, key := range []string{"photo_who", "dept_member", "name_photo"} {
		with, closeWith, near := avgGap(GenOpts{Level: 1, Dist: ds}, key)
		without, closeWithout, _ := avgGap(GenOpts{Level: 1}, key)
		t.Logf("%s: mean |Δd| %.2f (≤1: %d%%) with distances vs %.2f (≤1: %d%%) without; to correct %.2f vs random %.2f",
			key, with, closeWith, without, closeWithout, near, base)
		limit := base / 2
		if key == "dept_member" { // distractors from other departments only
			limit = base * 0.7
		}
		if with > 1.25 || closeWith < 65 || near > limit {
			t.Errorf("%s: distractor distance gap %.2f (≤1 %d%%), to correct %.2f vs random %.2f", key, with, closeWith, near, base)
		}
	}
}

func TestGenerateRandomWithDistances(t *testing.T) {
	dir := NewDirectory(syntheticOrg(300, 9))
	player := dir.Users[150].ID
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(1, 2))
	n := 0
	for i := 0; i < 300; i++ {
		if g := GenerateRandom(dir, player, GenOpts{Level: 1, Dist: ds}, rng, nil, nil); g != nil {
			if g.SubjectID == player {
				t.Fatal("player as subject")
			}
			n++
		}
	}
	if n < 290 {
		t.Fatalf("only %d/300 generated", n)
	}
}

func TestDistanceCache(t *testing.T) {
	ctx := context.Background()
	o := newOrg()
	o.add("CEO", "", "", "")
	o.add("Head", "CEO", "", "")
	o.add("P", "Head", "", "")
	o.add("Q", "CEO", "", "")
	dir := o.dir()
	tenant, player := uuid.New(), o.ids["P"]

	// without Redis: in-process only
	e := &Engine{}
	ds := e.Distances(ctx, tenant, dir, player)
	if v, _ := ds.Of(o.ids["Q"]); v != 3 {
		t.Fatalf("d(P,Q) = %v", v)
	}
	if e.Distances(ctx, tenant, dir, uuid.New()) != nil {
		t.Fatal("unknown player")
	}

	opt, err := redis.ParseURL(config.Load().RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	key := distKey(tenant, player, dir.Fingerprint())
	defer rdb.Del(ctx, key)
	e = &Engine{RDB: rdb}
	e.Distances(ctx, tenant, dir, player) // miss → computed and stored in Redis
	stored, err := rdb.Get(ctx, key).Bytes()
	if err != nil || len(stored) != len(dir.tree.nodes) {
		t.Fatalf("redis entry: %v (%d bytes)", err, len(stored))
	}
	if ttl := rdb.TTL(ctx, key).Val(); ttl <= 0 || ttl > distTTL {
		t.Fatalf("ttl %v", ttl)
	}
	// Redis hit in a fresh instance (empty LRU): a tampered value proves it is read.
	fake := make([]byte, len(stored))
	for i := range fake {
		fake[i] = 42
	}
	rdb.Set(ctx, key, fake, distTTL)
	e2 := &Engine{RDB: rdb}
	if v, _ := e2.Distances(ctx, tenant, dir, player).Of(o.ids["Q"]); v != 21 {
		t.Fatalf("expected redis hit (21), got %v", v)
	}
	// LRU hit: Redis value deleted, instance still knows it
	rdb.Del(ctx, key)
	if v, _ := e2.Distances(ctx, tenant, dir, player).Of(o.ids["Q"]); v != 21 {
		t.Fatalf("expected LRU hit, got %v", v)
	}
	// wrong length (e.g. old state) is discarded
	rdb.Set(ctx, key, []byte{1, 2}, distTTL)
	if v, _ := (&Engine{RDB: rdb}).Distances(ctx, tenant, dir, player).Of(o.ids["Q"]); v != 3 {
		t.Fatalf("short redis value must be recomputed, got %v", v)
	}

	// invalidation: Q moves to Head → new fingerprint → new key, recomputed
	head := o.ids["Head"]
	o.entries[indexOf(o, "Q")].ManagerID = &head
	dir2 := o.dir()
	if dir2.Fingerprint() == dir.Fingerprint() {
		t.Fatal("fingerprint must change with manager")
	}
	defer rdb.Del(ctx, distKey(tenant, player, dir2.Fingerprint()))
	if v, _ := e2.Distances(ctx, tenant, dir2, player).Of(o.ids["Q"]); v != 2 {
		t.Fatalf("after org change d(P,Q) = %v, want 2", v)
	}
	// order of the DB rows doesn't change the fingerprint
	rev := append([]store.DirEntry(nil), o.entries...)
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if NewDirectory(rev).Fingerprint() != dir2.Fingerprint() {
		t.Fatal("fingerprint must not depend on row order")
	}
}

func BenchmarkComputeDistances(b *testing.B) {
	dir := NewDirectory(syntheticOrg(2000, 1))
	player := dir.Users[1234].ID
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dir.ComputeDistances(player)
	}
}

func BenchmarkBuildDirectory(b *testing.B) {
	entries := syntheticOrg(2000, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		NewDirectory(entries)
	}
}

func BenchmarkSubjectPicker(b *testing.B) {
	dir := NewDirectory(syntheticOrg(2000, 1))
	player := dir.Users[1234].ID
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(1, 1))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		newSubjectPicker(dir, ds, player).pick(rng, 1+i%5, FacetNone) // new per question (cumulative weights O(n))
	}
}

func TestBandWidensInSmallTenant(t *testing.T) {
	// Flat, without managers: all distances 2 (or less with same department) – tier 5 (≥ 5.5) would be empty.
	o := newOrg()
	for i := 0; i < 6; i++ {
		o.add(fmt.Sprintf("P%d", i), "", "", "")
	}
	dir := o.dir()
	player := o.ids["P0"]
	ds := dir.ComputeDistances(player)
	rng := rand.New(rand.NewPCG(3, 3))
	seen := map[uuid.UUID]bool{}
	p := newSubjectPicker(dir, ds, player)
	for i := 0; i < 2000; i++ {
		s := p.pick(rng, 5, FacetNone)
		if s == nil {
			t.Fatal("nil subject")
		}
		seen[s.ID] = true
	}
	if len(seen) < 5 {
		t.Fatalf("only %d people drawn", len(seen))
	}
}

// TestNewbieOutsideBand: newbies are drawn even if they are far outside the distance band in the org chart.
func TestNewbieOutsideBand(t *testing.T) {
	dir := NewDirectory(syntheticOrg(300, 9))
	player := dir.Users[150].ID
	ds := dir.ComputeDistances(player)
	// newbie = person with the largest distance (far outside tier 1: 2–3.5)
	var far *store.DirEntry
	farD := 0.0
	for i, u := range dir.Users {
		if d := ds.ofUser(i); u.ID != player && d > farD {
			far, farD = u, d
		}
	}
	if farD <= BandFor(1).Hi+1 {
		t.Skipf("kein weit entferntes Subjekt (max %.1f)", farD)
	}
	hire := time.Now().AddDate(0, 0, -10)
	far.HireDate = &hire
	dir = NewDirectory(func() []store.DirEntry {
		out := make([]store.DirEntry, len(dir.Users))
		for i, u := range dir.Users {
			out[i] = *u
		}
		return out
	}())
	ds = dir.ComputeDistances(player)
	p := newSubjectPicker(dir, ds, player)
	rng := rand.New(rand.NewPCG(5, 5))
	hits := 0
	for i := 0; i < 20000; i++ {
		if p.pick(rng, 1, FacetNone).ID == far.ID {
			hits++
		}
	}
	if hits < 100 { // practically never before (distance far outside the band)
		t.Fatalf("far newbie drawn only %d/20000 (distance %.1f)", hits, farD)
	}
}

// A person whose team lead left (manager missing → root) is attached to the most common manager of their
// department colleagues; the department head (everyone reports to them) and people without department stay roots.
func TestOrphansAttachedByDepartment(t *testing.T) {
	o := newOrg()
	o.add("CEO", "", "Board", "")
	o.add("CTO", "", "Board", "") // second managing director: nobody in Board has a manager → stays a root
	o.add("HeadIT", "CEO", "IT", "")
	o.add("Dev1", "HeadIT", "IT", "")
	o.add("Dev2", "HeadIT", "IT", "")
	o.add("Orphan", "Gone", "IT", "") // lead left: manager not in the directory
	o.add("Loner", "Gone", "", "")    // no department: stays root
	d := o.dir()
	ds := d.ComputeDistances(o.ids["Dev1"])
	if got := dist(t, ds, o, "Orphan"); got != 1 { // sibling under HeadIT (2 hops) − same department 1
		t.Errorf("d(Dev1, Orphan) = %v, want 1", got)
	}
	if got := dist(t, ds, o, "Loner"); got != 4 { // via the super root: depth of Dev1 (2) + 1 + 1
		t.Errorf("d(Dev1, Loner) = %v, want 4", got)
	}
	// the head of a department is never attached below its own reports
	if p := d.tree.parent[d.tree.idx[o.ids["CEO"]]]; p >= 0 && d.tree.nodes[p].Name != "CTO" {
		t.Errorf("CEO attached to %s", d.tree.nodes[p].Name)
	}
}

// Beginner bands prefer colleagues with a similar job title.
func TestTitleBoost(t *testing.T) {
	if w := titleWords("Senior Software Developer (m/w/d)"); len(w) != 3 || w[0] != "senior" || w[2] != "developer" {
		t.Fatalf("titleWords = %v", w)
	}
	o := newOrg()
	o.add("P", "", "IT", "")
	o.add("Same", "P", "IT", "")
	o.add("Word", "P", "IT", "")
	o.add("Other", "P", "IT", "")
	for i := range o.entries {
		title := map[string]string{"P": "Software Developer", "Same": "software developer", "Word": "Frontend Developer", "Other": "Accountant"}[o.entries[i].Name]
		o.entries[i].Title = &title
	}
	d := o.dir()
	p := newSubjectPicker(d, d.ComputeDistances(o.ids["P"]), o.ids["P"])
	b1, b3 := BandFor(1), BandFor(3)
	for name, want := range map[string]float64{"Same": 2, "Word": 1.5, "Other": 1} {
		if got := p.titleBoost(b1, d.Get(o.ids[name])); got != want {
			t.Errorf("titleBoost(%s) = %v, want %v", name, got, want)
		}
	}
	if p.titleBoost(b3, d.Get(o.ids["Same"])) != 1 {
		t.Error("title boost only in the beginner bands")
	}
}

// Onboarding: no own questions in the first 10, then company/family questions only, from 20 on everything –
// with the learning trainer only about people met in automatic questions.
func TestPersonalizedGate(t *testing.T) {
	alice, bob := uuid.New(), uuid.New()
	personal := store.Question{Category: "personal"}
	company := store.Question{Category: CategoryCompany}
	general := store.Question{Category: "general"}
	if (persGate{none: true}).allows(company, alice) {
		t.Fatal("first questions: nothing personalized")
	}
	g := persGate{companyOnly: true}
	if !g.allows(company, alice) || g.allows(personal, alice) || g.allows(general, alice) {
		t.Fatal("company only")
	}
	g = persGate{met: map[uuid.UUID]struct{}{alice: {}}}
	if !g.allows(personal, alice) || g.allows(personal, bob) || g.allows(company, bob) || !g.allows(general, bob) {
		t.Fatal("trainer: only people met before (general questions are not about a person)")
	}
	if !(persGate{}).allows(personal, bob) {
		t.Fatal("no trainer: everything")
	}
}
