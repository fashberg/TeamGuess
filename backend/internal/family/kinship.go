package family

import (
	"sort"

	"github.com/google/uuid"
)

// MaxSteps: relationships are inferred up to this many steps (affinal paths incl. the partner edge,
// ancestor search depth).
const MaxSteps = 5

// MaxBloodSteps: blood relationships may be one step longer so that second cousins (3 up, 3 down) are found.
const MaxBloodSteps = 6

// Direct relationship kinds (Kinship.Direct): b's role relative to a.
const (
	DirectSelf      = "self"
	DirectPartner   = "partner"   // b is a's (current or former) partner; see Married/Current
	DirectGodparent = "godparent" // b is a's godparent
	DirectGodchild  = "godchild"  // b is a's godchild
	DirectPet       = "pet"       // b is a's pet
	DirectOwner     = "owner"     // b owns the pet a
	// social roles (labels of direct social edges only; never returned by Kinship/KinshipAll)
	DirectFriend    = "friend"    // b is a's friend
	DirectColleague = "colleague" // b is a's colleague
	DirectNeighbor  = "neighbor"  // b is a's neighbour
	DirectBoss      = "boss"      // b is a's boss
	DirectEmployee  = "employee"  // b works for a (a is b's boss)
)

// Affinal patterns (Kinship.Affinal), always through exactly one current partner edge.
const (
	// AffPartnerRel: b is a blood relative of a's partner (ViaID); Up/Down describe partner → b.
	// (1,0) parent-in-law, (0,1) stepchild, (1,1) sibling-in-law, else "… by marriage".
	AffPartnerRel = "partner_rel"
	// AffRelPartner: b is the partner of a's blood relative (ViaID); Up/Down describe a → relative.
	// (0,1) child-in-law, (1,0) step-parent, (1,1) sibling-in-law, else "… by marriage".
	AffRelPartner = "rel_partner"
	// AffStepSibling: b is a child of the partner of a's parent (and not a sibling of a).
	AffStepSibling = "step_sibling"
	// AffCoSiblingInLaw ("Schwippschwager"): two marriages apart – b is the spouse of a sibling of a's spouse
	// (ViaID = that sibling, Down = 0), or a sibling of the spouse of a's sibling (ViaID = that spouse, Down = 1).
	// The only pattern through two partner edges; Up = 1 marks the sibling step.
	AffCoSiblingInLaw = "co_sibling_in_law"
)

// Kinship describes how b is related to a ("b is a's …").
//
//   - blood:   Affinal == "" && Direct == "": common ancestor Up steps above a and Down steps above b
//     (Up=1, Down=0 → b is a's parent; Up=0, Down=2 → b is a's grandchild; Up=2, Down=2 → first cousin).
//   - affinal: Affinal != "" (see Aff* constants), Married = the partner edge is a marriage.
//   - direct:  Direct != "" (partner, godparent, godchild, pet, owner, self).
//
// Steps is the length of the path (blood: Up+Down; affinal: Up+Down+1; partner/pet/owner 1; godparent 2).
// Also lists further relationships of other classes (e.g. godmother who is also an aunt by marriage).
type Kinship struct {
	Up, Down int
	Half     bool // blood siblings (1,1) with exactly one shared parent
	Affinal  string
	Direct   string
	Married  bool      // partner / affinal: the partner edge is a marriage
	Current  bool      // direct partner: current (false = former)
	ViaID    uuid.UUID // affinal: the partner (AffPartnerRel) or the relative (AffRelPartner, AffStepSibling: the parent)
	Steps    int
	Also     []Kinship
}

// IsBlood reports a blood relationship.
func (k Kinship) IsBlood() bool { return k.Affinal == "" && k.Direct == "" }

type kinResult struct {
	k  Kinship
	ok bool
}

// Kinship infers how b is related to a (b is a's …). ok=false: unrelated or too far apart
// (blood > MaxBloodSteps, affinal > MaxSteps).
// Priority of the primary relationship: partner > blood > godparent/godchild/pet/owner > affinal.
func (g *Graph) Kinship(a, b uuid.UUID) (Kinship, bool) {
	key := [2]uuid.UUID{a, b}
	if v, ok := g.memo.Load(key); ok {
		r := v.(kinResult)
		return r.k, r.ok
	}
	k, ok := g.kinship(a, b)
	g.memo.Store(key, kinResult{k, ok})
	return k, ok
}

// KinshipAll: Kinship(from, x) for every related person x (pets only via owner edges).
func (g *Graph) KinshipAll(from uuid.UUID) map[uuid.UUID]Kinship {
	out := map[uuid.UUID]Kinship{}
	for id := range g.Persons {
		if id == from {
			continue
		}
		if k, ok := g.Kinship(from, id); ok {
			out[id] = k
		}
	}
	return out
}

// Dist: path length between two persons (Kinship.Steps); ok=false if unrelated.
func (g *Graph) Dist(a, b uuid.UUID) (int, bool) {
	if a == b {
		return 0, true
	}
	pa, pb := g.Persons[a], g.Persons[b]
	if pa == nil || pb == nil || pa.IsPet() || pb.IsPet() {
		return 0, false
	}
	k, ok := g.Kinship(a, b)
	if !ok {
		return 0, false
	}
	return k.Steps, true
}

// DistAll: Dist(from, x) for every related person (incl. from itself with 0); pets are left out,
// missing = unrelated (> MaxSteps or no connection).
func (g *Graph) DistAll(from uuid.UUID) map[uuid.UUID]int {
	if v, ok := g.distMemo.Load(from); ok {
		return v.(map[uuid.UUID]int)
	}
	out := map[uuid.UUID]int{}
	if p := g.Persons[from]; p != nil && !p.IsPet() {
		out[from] = 0
		for id, op := range g.Persons {
			if id == from || op.IsPet() {
				continue
			}
			if d, ok := g.Dist(from, id); ok {
				out[id] = d
			}
		}
	}
	g.distMemo.Store(from, out)
	return out
}

func (g *Graph) kinship(a, b uuid.UUID) (Kinship, bool) {
	pa, pb := g.Persons[a], g.Persons[b]
	if pa == nil || pb == nil {
		return Kinship{}, false
	}
	if a == b {
		return Kinship{Direct: DirectSelf}, true
	}
	// pets: only owner edges
	if pa.IsPet() || pb.IsPet() {
		if !pa.IsPet() && containsID(g.pets[a], b) {
			return Kinship{Direct: DirectPet, Steps: 1}, true
		}
		if pa.IsPet() && containsID(g.owners[a], b) {
			return Kinship{Direct: DirectOwner, Steps: 1}, true
		}
		return Kinship{}, false
	}
	var cands []Kinship // in priority order
	for _, p := range g.partners[a] {
		if p.Other == b {
			cands = append(cands, Kinship{Direct: DirectPartner, Married: p.Married, Current: p.Current, Steps: 1})
			break
		}
	}
	if k, ok := g.blood(a, b); ok {
		cands = append(cands, k)
	}
	if containsID(g.godparents[a], b) {
		cands = append(cands, Kinship{Direct: DirectGodparent, Steps: 2})
	}
	if containsID(g.godkids[a], b) {
		cands = append(cands, Kinship{Direct: DirectGodchild, Steps: 2})
	}
	if k, ok := g.affinal(a, b); ok {
		cands = append(cands, k)
	}
	if len(cands) == 0 {
		return Kinship{}, false
	}
	primary := cands[0]
	if len(cands) > 1 {
		primary.Also = append([]Kinship(nil), cands[1:]...)
	}
	return primary, true
}

func containsID(list []uuid.UUID, id uuid.UUID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// ancestors: node → depth (BFS up through parents, depth ≤ MaxSteps, incl. the person at 0).
// Explicit sibling edges act as a virtual shared parent (node id = relation id) at depth+1.
func (g *Graph) ancestors(id uuid.UUID) map[uuid.UUID]int {
	if v, ok := g.ancMemo.Load(id); ok {
		return v.(map[uuid.UUID]int)
	}
	out := map[uuid.UUID]int{id: 0}
	frontier := []uuid.UUID{id}
	for depth := 1; depth <= MaxSteps && len(frontier) > 0; depth++ {
		var next []uuid.UUID
		for _, n := range frontier {
			for _, p := range g.parents[n] {
				if _, seen := out[p]; !seen {
					out[p] = depth
					next = append(next, p)
				}
			}
			for _, s := range g.siblings[n] {
				if _, seen := out[s.rel]; !seen {
					out[s.rel] = depth // virtual node: has no parents itself
				}
			}
		}
		frontier = next
	}
	g.ancMemo.Store(id, out)
	return out
}

// blood: nearest common ancestor (each side ≤ MaxSteps up, Up+Down ≤ MaxBloodSteps).
func (g *Graph) blood(a, b uuid.UUID) (Kinship, bool) {
	ancA, ancB := g.ancestors(a), g.ancestors(b)
	bestU, bestD, found := 0, 0, false
	for c, u := range ancA {
		d, ok := ancB[c]
		if !ok || u+d > MaxBloodSteps {
			continue
		}
		if !found || u+d < bestU+bestD || (u+d == bestU+bestD && u < bestU) {
			bestU, bestD, found = u, d, true
		}
	}
	if !found || (bestU == 0 && bestD == 0) {
		return Kinship{}, false
	}
	k := Kinship{Up: bestU, Down: bestD, Steps: bestU + bestD}
	if bestU == 1 && bestD == 1 {
		explicit := false
		for _, s := range g.siblings[a] {
			if s.other == b {
				explicit, k.Half = true, s.half
				break
			}
		}
		if !explicit {
			pa, pb := g.parents[a], g.parents[b]
			k.Half = countShared(pa, pb) == 1 && len(pa) == 2 && len(pb) == 2
		}
	}
	return k, true
}

// affinal: shortest relationship through exactly one current partner edge.
func (g *Graph) affinal(a, b uuid.UUID) (Kinship, bool) {
	var cands []Kinship
	// b is a blood relative of a's partner
	for _, p := range g.partners[a] {
		if !p.Current || p.Other == b {
			continue
		}
		if k, ok := g.blood(p.Other, b); ok && k.Steps+1 <= MaxSteps {
			cands = append(cands, Kinship{Up: k.Up, Down: k.Down, Half: k.Half, Affinal: AffPartnerRel, Married: p.Married, ViaID: p.Other, Steps: k.Steps + 1})
		}
	}
	// b is the partner of a's blood relative
	for _, q := range g.partners[b] {
		if !q.Current || q.Other == a {
			continue
		}
		if k, ok := g.blood(a, q.Other); ok && k.Steps+1 <= MaxSteps {
			cands = append(cands, Kinship{Up: k.Up, Down: k.Down, Half: k.Half, Affinal: AffRelPartner, Married: q.Married, ViaID: q.Other, Steps: k.Steps + 1})
		}
	}
	// step-sibling: child of the partner of a's parent
	for _, par := range g.parents[a] {
		for _, q := range g.partners[par] {
			if !q.Current || !containsID(g.children[q.Other], b) {
				continue
			}
			cands = append(cands, Kinship{Up: 1, Down: 1, Affinal: AffStepSibling, Married: q.Married, ViaID: par, Steps: 3})
		}
	}
	// Schwippschwager (only when nothing closer applies): both partner edges current marriages
	if len(cands) == 0 {
		if k, ok := g.coSiblingInLaw(a, b); ok {
			cands = append(cands, k)
		}
	}
	// drop affinal paths that only repeat a blood relationship (own father who is also the mother's
	// husband is not additionally a "stepfather"; full siblings are no step-siblings)
	if bl, ok := g.blood(a, b); ok {
		kept := cands[:0]
		for _, c := range cands {
			if c.Up != bl.Up || c.Down != bl.Down {
				kept = append(kept, c)
			}
		}
		cands = kept
	}
	if len(cands) == 0 {
		return Kinship{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Steps < cands[j].Steps })
	return cands[0], true
}

// coSiblingInLaw: b is the spouse of a sibling of a's spouse, or a sibling of the spouse of a's sibling (current
// marriages, half siblings included) – see AffCoSiblingInLaw.
func (g *Graph) coSiblingInLaw(a, b uuid.UUID) (Kinship, bool) {
	sibling := func(x, y uuid.UUID) bool {
		k, ok := g.blood(x, y)
		return ok && k.Up == 1 && k.Down == 1
	}
	for _, p := range g.partners[a] {
		if !p.Current || !p.Married {
			continue
		}
		for _, q := range g.partners[b] {
			if q.Current && q.Married && q.Other != a && q.Other != p.Other && sibling(p.Other, q.Other) {
				return Kinship{Up: 1, Affinal: AffCoSiblingInLaw, Married: true, ViaID: q.Other, Steps: 4}, true
			}
		}
	}
	for _, par := range g.parents[a] {
		for _, s := range g.children[par] {
			if s == a || s == b {
				continue
			}
			for _, q := range g.partners[s] {
				if q.Current && q.Married && q.Other != a && q.Other != b && sibling(q.Other, b) {
					return Kinship{Up: 1, Down: 1, Affinal: AffCoSiblingInLaw, Married: true, ViaID: q.Other, Steps: 4}, true
				}
			}
		}
	}
	return Kinship{}, false
}

// Generation: generation index of a person (0 = oldest known generation of the connected family part).
// Parent edges go down one generation, partner and sibling edges stay. ok=false for pets and persons
// without any parent/child/partner/sibling edge.
func (g *Graph) Generation(id uuid.UUID) (int, bool) {
	g.genOnce.Do(g.computeGenerations)
	v, ok := g.gens[id]
	return v, ok
}

func (g *Graph) computeGenerations() {
	g.gens = map[uuid.UUID]int{}
	type nb struct {
		id    uuid.UUID
		delta int
	}
	adj := map[uuid.UUID][]nb{}
	for _, r := range g.rels {
		switch r.Kind {
		case RelParent:
			adj[r.A] = append(adj[r.A], nb{r.B, 1})
			adj[r.B] = append(adj[r.B], nb{r.A, -1})
		case RelPartner, RelSibling:
			adj[r.A] = append(adj[r.A], nb{r.B, 0})
			adj[r.B] = append(adj[r.B], nb{r.A, 0})
		}
	}
	// deterministic seeds: oldest birth date first, then id
	ids := make([]uuid.UUID, 0, len(adj))
	for id := range adj {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		bi, bj := g.Persons[ids[i]].BirthAt(), g.Persons[ids[j]].BirthAt()
		if (bi == nil) != (bj == nil) {
			return bi != nil
		}
		if bi != nil && !bi.Equal(*bj) {
			return bi.Before(*bj)
		}
		return lessID(ids[i], ids[j])
	})
	for _, seed := range ids {
		if _, done := g.gens[seed]; done {
			continue
		}
		comp := map[uuid.UUID]int{seed: 0}
		queue := []uuid.UUID{seed}
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			for _, e := range adj[n] {
				if _, seen := comp[e.id]; !seen {
					comp[e.id] = comp[n] + e.delta
					queue = append(queue, e.id)
				}
			}
		}
		lowest := 0
		for _, v := range comp {
			if v < lowest {
				lowest = v
			}
		}
		for id, v := range comp {
			g.gens[id] = v - lowest
		}
	}
}
