package family

import "github.com/google/uuid"

// Visibility filter for tenants holding several family branches (docs/multifamily.md). Built in, not active yet:
// only the admin test in the tree (GET /api/admin/family/visibility/{id}) uses it.

// Visibility metrics.
const (
	// MetricKinship: distance = Kinship.Steps. Paths across two marriages (in-laws of in-laws) are unrelated and
	// therefore never visible, whatever the radius; the radius only matters up to MaxBloodSteps.
	MetricKinship = "kinship"
	// MetricHops: plain shortest path over family edges (parent, partner, sibling, godparent, owner); a large
	// radius crosses any number of marriages. For comparison only.
	MetricHops = "hops"
)

// MaxVisibilityRadius: largest radius the visibility filter accepts.
const MaxVisibilityRadius = 10

// CloseInLawSteps / CloseInLawSum / CloseInLawPenalty: a path with the partner edge in the middle (my relative's
// partner's relative) only counts when each side is a parent, child or sibling (closeKin); when both together exceed
// CloseInLawSum it costs CloseInLawPenalty extra steps – my sister's partner's mother (2+1) at 4, my brother's
// partner's siblings (2+2) only at 7, grandparents/grandchildren on either side never.
const (
	CloseInLawSteps   = 2
	CloseInLawSum     = 3
	CloseInLawPenalty = 2
)

// HopsAll: shortest path length (family edges, no social ones) from `from` to every person within max hops,
// incl. from itself with 0.
func (g *Graph) HopsAll(from uuid.UUID, max int) map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	if g.Persons[from] == nil {
		return out
	}
	out[from] = 0
	queue := []uuid.UUID{from}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		d := out[id]
		if d >= max {
			continue
		}
		visit := func(o uuid.UUID) {
			if _, seen := out[o]; !seen && g.Persons[o] != nil {
				out[o] = d + 1
				queue = append(queue, o)
			}
		}
		for _, o := range g.parents[id] {
			visit(o)
		}
		for _, o := range g.children[id] {
			visit(o)
		}
		for _, p := range g.partners[id] {
			visit(p.Other)
		}
		for _, s := range g.siblings[id] {
			visit(s.other)
		}
		for _, list := range [][]uuid.UUID{g.godparents[id], g.godkids[id], g.pets[id], g.owners[id]} {
			for _, o := range list {
				visit(o)
			}
		}
	}
	return out
}

// VisibleFrom: the persons the viewer person `from` sees with the given radius and metric. dist holds the
// distance of every person within the radius (from itself = 0); pets follow their owners and get the nearest
// visible owner's distance (the tree shows them as a label at the owner). anchored: persons tied to the viewer by
// a "created by"/"invited by" anchor – always visible (dist missing unless within the radius), as are their pets.
func (g *Graph) VisibleFrom(from uuid.UUID, radius int, metric string, anchored map[uuid.UUID]bool) (visible map[uuid.UUID]bool, dist map[uuid.UUID]int) {
	visible, dist = map[uuid.UUID]bool{}, map[uuid.UUID]int{}
	if g.Persons[from] == nil {
		return
	}
	radius = max(0, min(radius, MaxVisibilityRadius))
	var all map[uuid.UUID]int
	if metric == MetricHops {
		all = g.HopsAll(from, radius)
	} else {
		all = g.DistAll(from)
	}
	for id, d := range all {
		if d <= radius && (id == from || !g.Persons[id].IsPet()) {
			visible[id], dist[id] = true, d
		}
	}
	if metric != MetricHops {
		blood := g.bloodSteps(from, radius)
		for id, d := range blood { // blood relatives beyond the kinship limit (radius > MaxBloodSteps)
			if _, ok := dist[id]; !ok && d <= radius {
				visible[id], dist[id] = true, d
			}
		}
		g.addCoParents(from, radius, blood, visible, dist)
		g.addInLawPartners(from, radius, blood, visible, dist)
	}
	for id := range anchored {
		if g.Persons[id] != nil {
			visible[id] = true
		}
	}
	// pets follow their owners
	for id, p := range g.Persons {
		if !p.IsPet() || visible[id] {
			continue
		}
		best := -1
		for _, o := range g.owners[id] {
			if !visible[o] {
				continue
			}
			visible[id] = true
			if d, ok := dist[o]; ok && (best < 0 || d < best) {
				best = d
			}
		}
		if best >= 0 {
			dist[id] = best
		}
	}
	return
}

// addCoParents: the other parent of a visible blood relative is visible too (one step further than the child),
// although kinship has no label for them – e.g. the ex-partner of a cousin who is the father of her children, or
// the father of a niece who was never entered as the sister's partner. Former partners without common children
// stay invisible (affinal kinship only runs through current partners). In the other direction the blood relatives
// of my children are visible (the ex-partner sees the half-siblings and grandparents of the common child).
func (g *Graph) addCoParents(from uuid.UUID, radius int, blood map[uuid.UUID]int, visible map[uuid.UUID]bool, dist map[uuid.UUID]int) {
	type add struct {
		id uuid.UUID
		d  int
	}
	var adds []add
	for c, dc := range blood {
		if dc+1 > radius {
			continue
		}
		for _, p := range g.parents[c] {
			if !visible[p] {
				adds = append(adds, add{p, dc + 1})
			}
		}
	}
	// the mirror image: the blood relatives of my children (e.g. my daughter's half-brother from her mother's side,
	// her maternal grandparents) – they see me as the other parent of their relative at the same distance
	if radius >= 2 {
		for _, c := range g.children[from] {
			if g.Persons[c] == nil || g.Persons[c].IsPet() {
				continue
			}
			for x, dx := range g.bloodSteps(c, radius-1) {
				if x != from && !visible[x] {
					adds = append(adds, add{x, dx + 1})
				}
			}
		}
	}
	for _, a := range adds {
		if d, ok := dist[a.id]; !ok || a.d < d {
			visible[a.id], dist[a.id] = true, a.d
		}
	}
}

// addInLawPartners: the families on the other side of a current partner edge, beyond the affinal kinship limit
// (MaxSteps; kinship crosses only one partner edge). Visible one step further than the relative:
//   - blood relatives of my current partner – or of a former partner I have a child with – (up to the radius), e.g.
//     the children of my partner's cousins, or my ex-wife's son from another relationship;
//   - current partners of my partner's blood relatives, e.g. the husband of my partner's sister ("Schwippschwager");
//   - parents of my partner's blood relatives, e.g. the other parent of my partner's half-siblings;
//   - current partners of my own blood relatives (the reverse view of the first case);
//   - the close family of a close relative's partner (CloseInLawSteps/Sum), e.g. my sister's partner's mother.
func (g *Graph) addInLawPartners(from uuid.UUID, radius int, blood map[uuid.UUID]int, visible map[uuid.UUID]bool, dist map[uuid.UUID]int) {
	best := map[uuid.UUID]int{}
	offer := func(id uuid.UUID, d int) {
		if d > radius || id == from || g.Persons[id] == nil || g.Persons[id].IsPet() {
			return
		}
		if cur, ok := dist[id]; ok && cur <= d {
			return
		}
		if b, ok := best[id]; !ok || d < b {
			best[id] = d
		}
	}
	partnersOf := func(id uuid.UUID, d int) { // current partners and former ones with a common child
		for _, p := range g.partners[id] {
			if p.Current || g.commonChild(id, p.Other) {
				offer(p.Other, d+1)
			}
		}
	}
	for _, p := range g.partners[from] {
		// a former partner counts like a current one when we have a child together (the family of my child's mother)
		if (!p.Current && !g.commonChild(from, p.Other)) || radius < 2 {
			continue
		}
		for id, d := range g.bloodSteps(p.Other, radius-1) {
			if id == p.Other || id == from {
				continue
			}
			offer(id, d+1)
			partnersOf(id, d+1)
			for _, par := range g.parents[id] { // e.g. the other parent of my partner's half-sibling
				offer(par, d+2)
			}
		}
	}
	for id, d := range blood {
		if id == from || d+1 > radius {
			continue
		}
		partnersOf(id, d)
		// close in-law families: the family of a close relative's partner (my sister's partner's mother) – only
		// parents, children and siblings on each side, so a cousin of my partner never sees my parents
		if !g.closeKin(from, id) {
			continue
		}
		for _, q := range g.partners[id] {
			if !q.Current {
				continue
			}
			for x, dx := range g.bloodSteps(q.Other, CloseInLawSteps) {
				if x == q.Other || x == from || !g.closeKin(q.Other, x) {
					continue
				}
				pen := 0
				if d+dx > CloseInLawSum {
					pen = CloseInLawPenalty
				}
				offer(x, d+1+dx+pen)
			}
		}
	}
	for id, d := range best {
		visible[id], dist[id] = true, d
	}
}

// commonChild: a and b are both stored parents of some child.
func (g *Graph) commonChild(a, b uuid.UUID) bool {
	for _, c := range g.children[a] {
		for _, p := range g.parents[c] {
			if p == b {
				return true
			}
		}
	}
	return false
}

// closeKin: b is a's parent, child or sibling (not a grandparent or grandchild).
func (g *Graph) closeKin(a, b uuid.UUID) bool {
	k, ok := g.Kinship(a, b)
	return ok && k.IsBlood() && (k.Steps == 1 || (k.Up == 1 && k.Down == 1))
}

// bloodSteps: the blood relatives of id (without id and pets) with their number of steps up to maxSteps – the
// kinship inference up to MaxBloodSteps (incl. explicit sibling edges), beyond it plain lines up to a common
// ancestor and down again (no labels exist for them anyway).
func (g *Graph) bloodSteps(id uuid.UUID, maxSteps int) map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	if g.Persons[id] == nil || maxSteps <= 0 {
		return out
	}
	for x, p := range g.Persons {
		if x == id || p.IsPet() {
			continue
		}
		if k, ok := g.Kinship(id, x); ok && k.IsBlood() && k.Steps <= maxSteps {
			out[x] = k.Steps
		}
	}
	if maxSteps <= MaxBloodSteps {
		return out
	}
	anc := map[uuid.UUID]int{id: 0}
	queue := []uuid.UUID{id}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if anc[x] >= maxSteps {
			continue
		}
		for _, p := range g.parents[x] {
			if _, seen := anc[p]; !seen {
				anc[p] = anc[x] + 1
				queue = append(queue, p)
			}
		}
	}
	type item struct {
		id uuid.UUID
		d  int
	}
	far := map[uuid.UUID]int{}
	for a, up := range anc {
		stack := []item{{a, up}}
		for len(stack) > 0 {
			it := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur, ok := far[it.id]; ok && cur <= it.d {
				continue
			}
			far[it.id] = it.d
			if it.d >= maxSteps {
				continue
			}
			for _, c := range g.children[it.id] {
				stack = append(stack, item{c, it.d + 1})
			}
		}
	}
	for x, d := range far { // the kinship inference stays authoritative where it reaches
		if _, ok := out[x]; !ok && x != id && !g.Persons[x].IsPet() {
			out[x] = d
		}
	}
	return out
}

// View: what one viewer may see. A nil View sees everyone (filter off, admins) – callers simply ask Sees.
type View struct {
	Person  uuid.UUID          // the viewer's person (uuid.Nil: no person node yet)
	Radius  int                // effective radius
	visible map[uuid.UUID]bool // persons incl. pets and the viewer
	Dist    map[uuid.UUID]int  // distance of the persons within the radius
}

// Sees: the viewer may see person id.
func (v *View) Sees(id uuid.UUID) bool { return v == nil || v.visible[id] }

// Filtered: the view restricts anything (false for nil = everyone).
func (v *View) Filtered() bool { return v != nil }

// Count: number of visible persons (incl. the viewer and pets); -1 = everyone.
func (v *View) Count() int {
	if v == nil {
		return -1
	}
	return len(v.visible)
}

// IDs: the visible persons (incl. the viewer and pets); nil for nil (= everyone).
func (v *View) IDs() []uuid.UUID {
	if v == nil {
		return nil
	}
	out := make([]uuid.UUID, 0, len(v.visible))
	for id := range v.visible {
		out = append(out, id)
	}
	return out
}

// NewView builds the view of person `me` (uuid.Nil: viewer without person node – sees only the anchored persons)
// on the visibility graph g: kinship steps within radius, plus anchored persons ("created by"/"invited by",
// direct social edges) and the pets of everyone visible.
func (g *Graph) NewView(me uuid.UUID, radius int, anchored map[uuid.UUID]bool) *View {
	v := &View{Person: me, Radius: radius}
	if g.Persons[me] != nil {
		v.visible, v.Dist = g.VisibleFrom(me, radius, MetricKinship, anchored)
		return v
	}
	v.visible, v.Dist = map[uuid.UUID]bool{}, map[uuid.UUID]int{}
	for id := range anchored {
		if g.Persons[id] != nil {
			v.visible[id] = true
		}
	}
	for id, p := range g.Persons {
		if p.IsPet() {
			for _, o := range g.owners[id] {
				if v.visible[o] {
					v.visible[id] = true
				}
			}
		}
	}
	return v
}

// CloseCircle: the people right around a person – current partners, parents and their current partners, children
// and siblings. A friend's or godchild's circle is visible like the friend (famview).
func (g *Graph) CloseCircle(id uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	partners := func(of uuid.UUID) {
		for _, p := range g.partners[of] {
			if p.Current {
				out = append(out, p.Other)
			}
		}
	}
	partners(id)
	for _, p := range g.parents[id] {
		out = append(out, p)
		partners(p)
	}
	out = append(out, g.children[id]...)
	for _, s := range g.Siblings(id) {
		out = append(out, s.ID)
	}
	return out
}

// Intersect: a view that sees exactly the persons both a and b see (nil = everyone; a nil side doesn't restrict).
// Used where two viewers share one screen (live duel: questions only about persons both players may see). Person,
// Radius and Dist are taken from a.
func Intersect(a, b *View) *View {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	v := &View{Person: a.Person, Radius: min(a.Radius, b.Radius), visible: map[uuid.UUID]bool{}, Dist: map[uuid.UUID]int{}}
	for id := range a.visible {
		if b.visible[id] {
			v.visible[id] = true
			if d, ok := a.Dist[id]; ok {
				v.Dist[id] = d
			}
		}
	}
	return v
}
