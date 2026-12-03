package game

import (
	"bytes"
	"encoding/binary"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// ---- Organizational distance player ↔ colleague ----
//
// The distance d (stored in half steps) is:
//   edges in the org chart (manager links) via the nearest common manager
//   − 1   same primary department
//   − 0.5 same location
// at least 0.5 (only the person themselves has 0). People without an (active) manager are roots; a root with a
// department (e.g. their team lead left, or the manager is not synced) is attached to the most common manager of
// their department's colleagues, so the team stays connected; all remaining roots hang off a virtual super root
// (so two managing directors have distance 2, like siblings).
// Cycles in the manager data are broken (one member of the cycle becomes a root).
//
// Examples: own manager/direct reports 1 (same department + location: 0.5 – minimum), teammate
// (same manager) 2 → with same department and location 0.5, neighboring team ("cousin") 4, other areas 6+.

// orgTree: tree over all active people (including those excluded from autogen – they still connect their team
// to the rest of the company). Nodes sorted by ID so the distance array is independent of the DB order.
type orgTree struct {
	nodes    []*store.DirEntry
	idx      map[uuid.UUID]int32
	parent   []int32 // -1 = root
	children [][]int32
	roots    []int32
	dept     []int32 // primary department as a small number (-1 = none)
	loc      []int32 // location (case-insensitive) as a small number (-1 = none)
	userNode []int32 // Directory.Users[i] → node
	fp       uint64  // fingerprint of people, managers, departments and locations (cache key)
}

const distMaxHops = 120 // cap so the half step fits into a byte

func buildOrgTree(entries []*store.DirEntry, users []*store.DirEntry) orgTree {
	t := orgTree{idx: make(map[uuid.UUID]int32, len(entries))}
	t.nodes = append([]*store.DirEntry(nil), entries...)
	sort.Slice(t.nodes, func(i, j int) bool { return bytes.Compare(t.nodes[i].ID[:], t.nodes[j].ID[:]) < 0 })
	n := len(t.nodes)
	for i, e := range t.nodes {
		t.idx[e.ID] = int32(i)
	}
	t.parent = make([]int32, n)
	t.dept = make([]int32, n)
	t.loc = make([]int32, n)
	deptNo, locNo := map[uuid.UUID]int32{}, map[string]int32{}
	h := fnv.New64a()
	var buf [8]byte
	for i, e := range t.nodes {
		t.parent[i] = -1
		if e.ManagerID != nil && *e.ManagerID != e.ID {
			if m, ok := t.idx[*e.ManagerID]; ok {
				t.parent[i] = m
			}
		}
		t.dept[i], t.loc[i] = -1, -1
		h.Write(e.ID[:])
		if e.ManagerID != nil {
			h.Write(e.ManagerID[:])
		}
		h.Write([]byte{0})
		if e.DepartmentID != nil {
			no, ok := deptNo[*e.DepartmentID]
			if !ok {
				no = int32(len(deptNo))
				deptNo[*e.DepartmentID] = no
			}
			t.dept[i] = no
			h.Write(e.DepartmentID[:])
		}
		h.Write([]byte{0})
		if e.Location != nil {
			if l := strings.ToLower(strings.TrimSpace(*e.Location)); l != "" {
				no, ok := locNo[l]
				if !ok {
					no = int32(len(locNo))
					locNo[l] = no
				}
				t.loc[i] = no
				h.Write([]byte(l))
			}
		}
		h.Write([]byte{0})
	}
	binary.LittleEndian.PutUint64(buf[:], uint64(n))
	h.Write(buf[:])
	t.fp = h.Sum64()

	// Break cycles: follow each node upwards; if the path hits itself, the
	// node at which the cycle closes becomes a root. state: 0 new, 1 on current path, 2 done.
	state := make([]uint8, n)
	var path []int32
	for i := range t.nodes {
		path = path[:0]
		v := int32(i)
		for v >= 0 && state[v] == 0 {
			state[v] = 1
			path = append(path, v)
			if p := t.parent[v]; p >= 0 && state[p] == 1 {
				t.parent[v] = -1 // cycle: v becomes root
				break
			}
			v = t.parent[v]
		}
		for _, x := range path {
			state[x] = 2
		}
	}
	t.attachOrphans()
	t.children = make([][]int32, n)
	for i, p := range t.parent {
		if p >= 0 {
			t.children[p] = append(t.children[p], int32(i))
		} else {
			t.roots = append(t.roots, int32(i))
		}
	}
	t.userNode = make([]int32, len(users))
	for i, u := range users {
		t.userNode[i] = t.idx[u.ID]
	}
	return t
}

// attachOrphans: a root with a primary department gets the most common manager of its department colleagues as
// parent (not itself and nobody below it – no cycles). Roots without department, or whose colleagues all report to
// them (the head of the department), stay roots.
func (t *orgTree) attachOrphans() {
	n := len(t.nodes)
	byDept := map[int32]map[int32]int{} // department → manager → number of members reporting to them
	for i := 0; i < n; i++ {
		if d, p := t.dept[i], t.parent[i]; d >= 0 && p >= 0 {
			if byDept[d] == nil {
				byDept[d] = map[int32]int{}
			}
			byDept[d][p]++
		}
	}
	below := func(m, r int32) bool { // m is r or a descendant of r
		for v, steps := m, 0; v >= 0 && steps <= n; v, steps = t.parent[v], steps+1 {
			if v == r {
				return true
			}
		}
		return false
	}
	for i := 0; i < n; i++ {
		r := int32(i)
		if t.parent[r] >= 0 || t.dept[r] < 0 {
			continue
		}
		best, bestN := int32(-1), 0
		for m, c := range byDept[t.dept[r]] {
			if c > bestN || (c == bestN && m < best) { // ties: smallest index (deterministic)
				if !below(m, r) {
					best, bestN = m, c
				}
			}
		}
		if best >= 0 {
			t.parent[r] = best
		}
	}
}

// hops: edges in the tree from src to all nodes (BFS, O(n)); roots are connected via the virtual super root
// (index n).
func (t *orgTree) hops(src int32) []int32 {
	n := int32(len(t.nodes))
	dist := make([]int32, n+1)
	for i := range dist {
		dist[i] = -1
	}
	queue := make([]int32, 0, n+1)
	dist[src] = 0
	queue = append(queue, src)
	visit := func(v, d int32) {
		if dist[v] < 0 {
			dist[v] = d
			queue = append(queue, v)
		}
	}
	for qi := 0; qi < len(queue); qi++ {
		v := queue[qi]
		d := dist[v] + 1
		if v == n {
			for _, r := range t.roots {
				visit(r, d)
			}
			continue
		}
		if p := t.parent[v]; p >= 0 {
			visit(p, d)
		} else {
			visit(n, d)
		}
		for _, c := range t.children[v] {
			visit(c, d)
		}
	}
	return dist[:n]
}

// Distances: distance of a player to all people in the directory
// (half steps, aligned with orgTree.nodes). nil = unknown (e.g. QotD without player).
type Distances struct {
	dir  *Directory
	half []uint8
}

// ComputeDistances computes the distances from player to all people (nil if player is not in the directory).
func (d *Directory) ComputeDistances(player uuid.UUID) *Distances {
	player = d.PlayerID(player) // family: user id → person id
	t := &d.tree
	src, ok := t.idx[player]
	if !ok {
		return nil
	}
	if d.fam != nil {
		return d.familyDistances(src)
	}
	hops := t.hops(src)
	half := make([]uint8, len(hops))
	for i, h := range hops {
		if int32(i) == src {
			continue // 0
		}
		v := 2 * min(h, distMaxHops)
		if t.dept[src] >= 0 && t.dept[i] == t.dept[src] {
			v -= 2
		}
		if t.loc[src] >= 0 && t.loc[i] == t.loc[src] {
			v--
		}
		half[i] = uint8(max(v, 1))
	}
	return &Distances{dir: d, half: half}
}

// distancesFrom: bind distances loaded from the cache to the directory (nil on mismatched length).
func (d *Directory) distancesFrom(half []uint8) *Distances {
	if len(half) != len(d.tree.nodes) {
		return nil
	}
	return &Distances{dir: d, half: half}
}

// Fingerprint changes as soon as people, managers, departments or locations change.
func (d *Directory) Fingerprint() uint64 { return d.tree.fp }

// Of returns the distance to the person (false = unknown).
func (ds *Distances) Of(id uuid.UUID) (float64, bool) {
	if ds == nil {
		return 0, false
	}
	i, ok := ds.dir.tree.idx[id]
	if !ok {
		return 0, false
	}
	return float64(ds.half[i]) / 2, true
}

// ofUser: distance to Directory.Users[i] (without map access).
func (ds *Distances) ofUser(i int) float64 {
	return float64(ds.half[ds.dir.tree.userNode[i]]) / 2
}

// ---- Distance bands per tier ----

// DistanceBand: preferred distance of the target person in a tier. Share: fraction of questions whose subject
// is drawn from the band (newbie-weighted) – the rest from everyone as before, so all colleagues still
// appear. If the band is (almost) empty, it is widened step by step (small tenants, flat org charts).
// Weight (1 in the band, outside distFalloff^distance) is used to gently prefer own questions.
type DistanceBand struct {
	Lo    float64 `json:"lo"`
	Hi    float64 `json:"hi"` // 0 = open-ended
	Share float64 `json:"share"`
}

const distFalloff = 0.4

// Tier 1: close – own manager, team, department and neighbouring teams (family: parents, siblings, grandparents,
// aunts/uncles) – with a high share, so newcomers first learn the people around them. After that the band moves
// outwards. In tiers 1–2 colleagues with a similar job title are additionally preferred (titleBoost).
var distanceBands = [...]DistanceBand{
	{Lo: 1, Hi: 3.5, Share: 0.9}, // beginners: own team/department, neighbouring teams; family: closest relatives
	{Lo: 1.5, Hi: 4.5, Share: 0.85},
	{Lo: 3.5, Hi: 5.5, Share: 0.7},
	{Lo: 4.5, Hi: 7, Share: 0.6},
	{Lo: 5.5, Hi: 0, Share: 0.5},
}

// BandFor: distance band of a tier (1..5).
func BandFor(tier int) DistanceBand {
	return distanceBands[min(max(tier, 1), len(distanceBands))-1]
}

// Weight (0..1]: 1 in the band, otherwise distFalloff^distance to the band.
func (b DistanceBand) Weight(d float64) float64 {
	gap := 0.0
	switch {
	case d < b.Lo:
		gap = b.Lo - d
	case b.Hi > 0 && d > b.Hi:
		gap = d - b.Hi
	}
	if gap == 0 {
		return 1
	}
	return math.Pow(distFalloff, gap)
}

// minBandPeople: a band should contain at least this many people, otherwise it is widened.
const minBandPeople = 5

// widen: band widened by k half steps on both sides.
func (b DistanceBand) widen(k int) DistanceBand {
	b.Lo -= float64(k) / 2
	if b.Hi > 0 {
		b.Hi += float64(k) / 2
	}
	return b
}

func (b DistanceBand) contains(d float64) bool { return d >= b.Lo && (b.Hi <= 0 || d <= b.Hi) }

// subjectPicker draws subjects: with probability Share from the tier's distance band, otherwise from everyone –
// each with newbie weight. Cumulative weights per tier are computed once per generation (O(n)).
type subjectPicker struct {
	dir    *Directory
	dist   *Distances
	player uuid.UUID
	know   *KnowView // learning trainer: additionally weighted by knowledge of the facet (nil = off)
	title  []string  // significant words of the player's job title (titleBoost)
	cum    map[pickKey][]float64
}

// pickKey: cumulative weights per tier (-1 = without band) and facet (FacetNone = without knowledge weight).
type pickKey struct {
	tier  int
	facet KnowFacet
}

func newSubjectPicker(dir *Directory, dist *Distances, player uuid.UUID) *subjectPicker {
	if dist != nil && dist.dir != dir {
		dist = nil // distances for a different directory state – indices don't match
	}
	p := &subjectPicker{dir: dir, dist: dist, player: player, cum: map[pickKey][]float64{}}
	if e := dir.Get(player); e != nil && e.Title != nil {
		p.title = titleWords(*e.Title)
	}
	return p
}

// titleBoost: in the beginner bands (tiers 1–2, Lo < 2) colleagues with the same job title ×2, with a shared
// significant title word (e.g. "Developer", "Consultant") ×1.5; otherwise 1.
func (p *subjectPicker) titleBoost(band DistanceBand, u *store.DirEntry) float64 {
	if len(p.title) == 0 || band.Lo >= 2 || u.Title == nil {
		return 1
	}
	w := titleWords(*u.Title)
	if strings.Join(w, " ") == strings.Join(p.title, " ") {
		return 2
	}
	for _, a := range w {
		for _, b := range p.title {
			if a == b {
				return 1.5
			}
		}
	}
	return 1
}

// titleWords: lower-case words of a job title with at least 4 letters (drops "of", "and", "Sr." …).
func titleWords(title string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	}) {
		if len([]rune(f)) >= 4 {
			out = append(out, f)
		}
	}
	return out
}

func (p *subjectPicker) pick(rng *rand.Rand, tier int, facet KnowFacet) *store.DirEntry {
	if !p.know.active(facet) {
		facet = FacetNone // no entries → all equal, previous path
	}
	band := BandFor(tier)
	key := pickKey{tier, facet}
	if p.dist == nil || rng.Float64() >= band.Share {
		if facet == FacetNone {
			return p.dir.RandomSubject(rng)
		}
		key.tier = -1
	}
	cum, ok := p.cum[key]
	if !ok {
		if key.tier < 0 {
			cum = p.allWeights(facet)
		} else {
			cum = p.bandWeights(band, facet)
		}
		p.cum[key] = cum
	}
	if len(cum) == 0 || cum[len(cum)-1] <= 0 {
		return p.dir.RandomSubject(rng)
	}
	r := rng.Float64() * cum[len(cum)-1]
	i := sort.SearchFloat64s(cum, r)
	return p.dir.Users[min(i, len(cum)-1)]
}

// allWeights: cumulative newbie × knowledge weights of all people (without distance band).
func (p *subjectPicker) allWeights(facet KnowFacet) []float64 {
	cum := make([]float64, len(p.dir.Users))
	total, prev := 0.0, 0.0
	for i, u := range p.dir.Users {
		w := p.dir.weights[i] - prev
		prev = p.dir.weights[i]
		total += w * p.know.Weight(u.ID, facet)
		cum[i] = total
	}
	return cum
}

// bandWeights: cumulative newbie weights (× knowledge weight of the facet) of the people in the (if necessary
// widened) band plus all newbies.
func (p *subjectPicker) bandWeights(band DistanceBand, facet KnowFacet) []float64 {
	n := len(p.dir.Users)
	for k := 0; k <= 4*distMaxHops; k++ {
		b := band.widen(k)
		count := 0
		for i, u := range p.dir.Users {
			if u.ID != p.player && b.contains(p.dist.ofUser(i)) {
				count++
			}
		}
		if count < min(minBandPeople, n-1) {
			continue
		}
		cum := make([]float64, n)
		total, prev := 0.0, 0.0
		for i, u := range p.dir.Users {
			w := p.dir.weights[i] - prev // newbie weight
			prev = p.dir.weights[i]
			// newbies (weight > 1) also count outside the band – even if they are far away in the org chart
			if u.ID != p.player && (b.contains(p.dist.ofUser(i)) || w > 1) {
				total += w * p.know.Weight(u.ID, facet) * p.titleBoost(band, u)
			}
			cum[i] = total
		}
		return cum
	}
	return nil
}

// ---- Distractors at a similar distance ----

// distBucket: |d(x) − d(ref)| in whole steps (rounded up, max. 4); unknown = 4.
func (ds *Distances) distBucket(ref float64, x *store.DirEntry) int {
	dx, ok := ds.Of(x.ID)
	if !ok {
		return 4
	}
	return min(int(math.Ceil(math.Abs(dx-ref))), 4)
}

// sameDistance: candidates from pool at a similar distance to the player as ref (|Δ| ≤ 1, if needed
// ≤ 2 or ≤ 3), at least need of them – otherwise nil (then the whole pool applies). This way the correct answer
// can't simply be narrowed down by "I know her, she's on my team" or "I don't know her at all".
func (ds *Distances) sameDistance(ref *store.DirEntry, pool []*store.DirEntry, need int, skip ...uuid.UUID) []*store.DirEntry {
	dr, ok := ds.Of(ref.ID)
	if !ok {
		return nil
	}
	buckets := make([]int, len(pool))
	for i, x := range pool {
		buckets[i] = ds.distBucket(dr, x)
		if x.ID == ref.ID {
			buckets[i] = 99
		}
		for _, s := range skip {
			if x.ID == s {
				buckets[i] = 99
			}
		}
	}
	for tol := 1; tol <= 3; tol++ {
		var out []*store.DirEntry
		for i, x := range pool {
			if buckets[i] <= tol {
				out = append(out, x)
			}
		}
		if len(out) >= need {
			return out
		}
	}
	return nil
}

// nearFirst stably sorts (already shuffled) candidates by similar distance to ref – for equal
// distance the random order is kept. Unchanged without distances.
func (ds *Distances) nearFirst(ref *store.DirEntry, xs []*store.DirEntry) {
	dr, ok := ds.Of(ref.ID)
	if !ok {
		return
	}
	b := make(map[*store.DirEntry]int, len(xs))
	for _, x := range xs {
		b[x] = ds.distBucket(dr, x)
	}
	sort.SliceStable(xs, func(i, j int) bool { return b[xs[i]] < b[xs[j]] })
}
