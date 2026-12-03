package game

import "github.com/google/uuid"

// Hidden org chart bonus (company edition): the player selects people in the org chart and wins when the selection
// is a union of complete teams forming one connected subtree of the reporting tree. team(m) = m + all direct
// reports of a manager m (at least one report). Mirrors the frontend check.
const (
	EggPointsPerPerson = 50
	EggMinPeople       = 3
	EggRewardedWins    = 3    // solves per player and tenant-local day that earn points; later solves earn 0
	EggMaxPeople       = 5000 // request sanity cap
	EggBoardPoints     = 250  // "board meeting" bonus: once per player and tenant-local day
)

// ValidEggBoardSelection: the "board meeting" bonus – the selection contains every root of the org chart (people
// without a visible manager) and there are at least two roots; extra people are allowed but all ids must exist.
func ValidEggBoardSelection(people []ChartPerson, selected []uuid.UUID) bool {
	known := make(map[uuid.UUID]bool, len(people))
	for _, p := range people {
		known[p.ID] = true
	}
	sel := make(map[uuid.UUID]bool, len(selected))
	for _, id := range selected {
		if !known[id] {
			return false
		}
		sel[id] = true
	}
	roots := 0
	for _, p := range people {
		if p.ManagerID == nil {
			if !sel[p.ID] {
				return false
			}
			roots++
		}
	}
	return roots >= 2
}

// ValidEggSelection checks a selection against the org chart (people as delivered by Directory.OrgChart, i.e.
// managerId = nearest visible manager). Returns the number of distinct selected people and whether the selection
// wins. Rules: all ids exist, at least EggMinPeople distinct people; M = selected managers whose direct reports
// are all selected; the union of team(m) for m ∈ M must equal the selection, and the selection must be connected
// (exactly one selected person whose manager is not selected).
func ValidEggSelection(people []ChartPerson, selected []uuid.UUID) (int, bool) {
	manager := make(map[uuid.UUID]*uuid.UUID, len(people))
	reports := map[uuid.UUID][]uuid.UUID{}
	for _, p := range people {
		manager[p.ID] = p.ManagerID
		if p.ManagerID != nil {
			reports[*p.ManagerID] = append(reports[*p.ManagerID], p.ID)
		}
	}
	sel := make(map[uuid.UUID]bool, len(selected))
	for _, id := range selected {
		if _, ok := manager[id]; !ok {
			return 0, false
		}
		sel[id] = true
	}
	n := len(sel)
	if n < EggMinPeople {
		return n, false
	}
	covered := make(map[uuid.UUID]bool, n)
	for m := range sel {
		rs := reports[m]
		if len(rs) == 0 {
			continue
		}
		complete := true
		for _, r := range rs {
			if !sel[r] {
				complete = false
				break
			}
		}
		if !complete {
			continue
		}
		covered[m] = true
		for _, r := range rs {
			covered[r] = true
		}
	}
	if len(covered) != n { // covered ⊆ sel by construction
		return n, false
	}
	roots := 0
	for id := range sel {
		if m := manager[id]; m == nil || !sel[*m] {
			roots++
		}
	}
	return n, roots == 1
}

// FamilyEggPerson: a person of the family tree as the viewer sees it (family edition hidden bonus). Parents = the
// person's visible parents (parent relations); Partners = visible current partners; Exes = visible former partners;
// Pet marks pets, which never count.
type FamilyEggPerson struct {
	ID       uuid.UUID
	Parents  []uuid.UUID
	Partners []uuid.UUID
	Exes     []uuid.UUID
	Pet      bool
}

// ValidFamilyEggSelection checks a selection in the family tree (family edition counterpart of ValidEggSelection).
// family(P) = a parent set P (the one or two visible parents of a child) + all children whose visible parent set is
// exactly P + the children's in-laws: current partners without a family of their own (no visible parents, no
// children) – required members, linked to their partner. A family is complete when its children and in-laws are all
// selected and its parents too – except for a former couple (the two parents are exes): there one parent suffices,
// the other is optional. Ex-partners of a child without a family of their own are optional as well (selected:
// covered, linked to their ex). The selection wins when all ids are known non-pet persons, it has at least
// EggMinPeople distinct people, the complete families cover it, it is connected via their parent–child and partner
// links, and it is closed downwards: every child of a required member (anyone covered other than as an optional
// ex) is selected too – over all generations. Returns the number of distinct selected people and whether the
// selection wins.
func ValidFamilyEggSelection(persons []FamilyEggPerson, selected []uuid.UUID) (int, bool) {
	byID := make(map[uuid.UUID]FamilyEggPerson, len(persons))
	for _, p := range persons {
		byID[p.ID] = p
	}
	sel := make(map[uuid.UUID]bool, len(selected))
	for _, id := range selected {
		if p, ok := byID[id]; !ok || p.Pet {
			return 0, false
		}
		sel[id] = true
	}
	n := len(sel)
	if n < EggMinPeople {
		return n, false
	}
	known := func(id uuid.UUID) bool { p, ok := byID[id]; return ok && !p.Pet }
	has := func(list []uuid.UUID, id uuid.UUID) bool {
		for _, x := range list {
			if x == id {
				return true
			}
		}
		return false
	}
	// visible non-pet parents (deduplicated)
	parentsOf := make(map[uuid.UUID][]uuid.UUID, len(persons))
	for _, p := range persons {
		if p.Pet {
			continue
		}
		var ps []uuid.UUID
		for _, q := range p.Parents {
			if known(q) && q != p.ID && !has(ps, q) {
				ps = append(ps, q)
			}
		}
		parentsOf[p.ID] = ps
	}
	// families keyed by the sorted parent set (1 or 2 parents)
	type fam struct {
		parents  []uuid.UUID
		children []uuid.UUID
		former   bool
	}
	fams := map[[2]uuid.UUID]*fam{}
	for _, p := range persons {
		ps := parentsOf[p.ID]
		if p.Pet || len(ps) == 0 || len(ps) > 2 {
			continue
		}
		var key [2]uuid.UUID
		key[0] = ps[0]
		if len(ps) == 2 {
			a, b := ps[0], ps[1]
			if b.String() < a.String() {
				a, b = b, a
			}
			key = [2]uuid.UUID{a, b}
		}
		f := fams[key]
		if f == nil {
			a := byID[ps[0]]
			f = &fam{parents: ps, former: len(ps) == 2 && has(a.Exes, ps[1]) && !has(a.Partners, ps[1])}
			fams[key] = f
		}
		f.children = append(f.children, p.ID)
	}
	isParent := map[uuid.UUID]bool{}
	for _, f := range fams {
		for _, par := range f.parents {
			isParent[par] = true
		}
	}
	// in-laws without a family of their own (no visible parents, not a parent): current partners of a child are
	// required members of the child's family, former partners optional ones
	inlaw, exInlaw := map[uuid.UUID][]uuid.UUID{}, map[uuid.UUID][]uuid.UUID{} // child → partners
	for _, p := range persons {
		if p.Pet || len(parentsOf[p.ID]) > 0 || isParent[p.ID] {
			continue
		}
		for _, q := range p.Partners {
			if known(q) && len(parentsOf[q]) > 0 {
				inlaw[q] = append(inlaw[q], p.ID)
			}
		}
		for _, q := range p.Exes {
			if known(q) && len(parentsOf[q]) > 0 && !has(p.Partners, q) {
				exInlaw[q] = append(exInlaw[q], p.ID)
			}
		}
	}
	// take every complete family (the most connected choice; any valid choice is a subset)
	covered, required := make(map[uuid.UUID]bool, n), make(map[uuid.UUID]bool, n)
	adj := map[uuid.UUID][]uuid.UUID{}
	link := func(a, b uuid.UUID) { adj[a] = append(adj[a], b); adj[b] = append(adj[b], a) }
	for _, f := range fams {
		complete, anyParent := true, false
		for _, c := range f.children {
			if !sel[c] {
				complete = false
			}
			for _, il := range inlaw[c] {
				if !sel[il] {
					complete = false
				}
			}
		}
		for _, par := range f.parents {
			if sel[par] {
				anyParent = true
			} else if !f.former {
				complete = false
			}
		}
		if !complete || !anyParent {
			continue
		}
		for _, c := range f.children {
			covered[c], required[c] = true, true
			for _, par := range f.parents {
				if sel[par] {
					covered[par] = true
					if !f.former {
						required[par] = true
					}
					link(par, c)
				}
			}
			for _, il := range inlaw[c] {
				covered[il], required[il] = true, true
				link(il, c)
			}
			for _, ex := range exInlaw[c] {
				if sel[ex] {
					covered[ex] = true
					link(ex, c)
				}
			}
		}
	}
	if len(covered) != n { // covered ⊆ sel by construction
		return n, false
	}
	// closed downwards: all children of required members are selected (descendants follow by induction)
	for _, p := range persons {
		if p.Pet || sel[p.ID] {
			continue
		}
		for _, q := range parentsOf[p.ID] {
			if required[q] {
				return n, false
			}
		}
	}
	var start uuid.UUID
	for id := range sel {
		start = id
		break
	}
	seen := map[uuid.UUID]bool{start: true}
	stack := []uuid.UUID{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, nb := range adj[cur] {
			if !seen[nb] {
				seen[nb] = true
				stack = append(stack, nb)
			}
		}
	}
	return n, len(seen) == n
}
