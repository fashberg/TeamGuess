package family

import (
	"sort"

	"github.com/google/uuid"
)

// Household: a married couple or a single parent with the children who have no household of their own yet – the
// "Familie <Surname>" of the tree labels, the family grouping of the list, the family leaderboard and the household
// questions. The head of a married couple is the man (else the first partner); his surname names the household.
// Unmarried partners don't share one: each keeps their own (with children) or stays in their parents'. Adults
// without spouse and children belong to their parents' household (the parent whose surname they carry, else the
// father's); persons without any of these form their own. Pets belong to the household of their (first) owner.
type Household struct {
	ID      uuid.UUID   // = Head
	Head    uuid.UUID   // person whose surname names the household
	Surname string      // family name ("" when the head has none)
	Members []uuid.UUID // incl. the head, sorted by birth (oldest first, unknown last)
}

// HouseholdOf: the household person id belongs to (nil for unknown persons).
func (g *Graph) HouseholdOf(id uuid.UUID) *Household {
	g.hhOnce.Do(g.computeHouseholds)
	return g.hh[id]
}

// Households: all households, sorted by surname and head.
func (g *Graph) Households() []*Household {
	g.hhOnce.Do(g.computeHouseholds)
	seen := map[uuid.UUID]bool{}
	var out []*Household
	for _, h := range g.hh {
		if !seen[h.ID] {
			seen[h.ID] = true
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Surname != out[j].Surname {
			return out[i].Surname < out[j].Surname
		}
		return lessID(out[i].Head, out[j].Head)
	})
	return out
}

func (g *Graph) computeHouseholds() {
	g.hh = map[uuid.UUID]*Household{}
	ids := make([]uuid.UUID, 0, len(g.Persons))
	for id, p := range g.Persons {
		if !p.IsPet() {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
	partnerOf := func(id uuid.UUID) (uuid.UUID, bool) { // the current spouse (married)
		for _, p := range g.partners[id] {
			if q := g.Persons[p.Other]; p.Current && p.Married && q != nil && !q.IsPet() {
				return p.Other, true
			}
		}
		return uuid.Nil, false
	}
	hasChildren := func(id uuid.UUID) bool {
		for _, c := range g.children[id] {
			if q := g.Persons[c]; q != nil && !q.IsPet() {
				return true
			}
		}
		return false
	}
	// 1. own households: a spouse or children
	for _, id := range ids {
		if g.hh[id] != nil {
			continue
		}
		mate, paired := partnerOf(id)
		if !paired && !hasChildren(id) {
			continue
		}
		members := []uuid.UUID{id}
		if paired && g.hh[mate] == nil {
			members = append(members, mate)
		}
		head := id
		if paired && g.Persons[mate].Gender == GenderMale && g.Persons[id].Gender != GenderMale {
			head = mate
		}
		h := &Household{ID: head, Head: head, Surname: g.Persons[head].Surname, Members: members}
		if h.Surname == "" && paired { // e.g. only a given name entered for the head
			h.Surname = g.Persons[mate].Surname
		}
		for _, m := range members {
			g.hh[m] = h
		}
	}
	// 2. everybody else: with a parent's household (the one holding both parents, else the father's), else alone
	var rest []uuid.UUID
	for _, id := range ids {
		if g.hh[id] == nil {
			rest = append(rest, id)
		}
	}
	// parents first so that a childless adult's parents are settled (they always own a household: they have children)
	for _, id := range rest {
		var pick *Household
		for _, par := range g.parents[id] {
			h := g.hh[par]
			if h == nil {
				continue
			}
			both := true
			for _, other := range g.parents[id] {
				if g.hh[other] != h {
					both = false
				}
			}
			same := func(x *Household) bool { return x != nil && x.Surname != "" && x.Surname == g.Persons[id].Surname }
			switch {
			case pick == nil, both:
				pick = h
			case same(h) && !same(pick): // the parent whose surname the child carries
				pick = h
			case same(h) == same(pick) && g.Persons[par].Gender == GenderMale && g.Persons[pick.Head].Gender != GenderMale:
				pick = h
			}
			if both {
				break
			}
		}
		if pick == nil {
			pick = &Household{ID: id, Head: id, Surname: g.Persons[id].Surname}
		}
		pick.Members = append(pick.Members, id)
		g.hh[id] = pick
	}
	// pets: with their first owner
	for id, p := range g.Persons {
		if !p.IsPet() {
			continue
		}
		for _, o := range g.owners[id] {
			if h := g.hh[o]; h != nil {
				g.hh[id] = h
				break
			}
		}
	}
	seen := map[*Household]bool{}
	for _, h := range g.hh {
		if seen[h] {
			continue
		}
		seen[h] = true
		sort.SliceStable(h.Members, func(i, j int) bool {
			a, b := g.Persons[h.Members[i]].BirthAt(), g.Persons[h.Members[j]].BirthAt()
			switch {
			case a == nil || b == nil:
				return a != nil
			default:
				return a.Before(*b)
			}
		})
	}
}
