package family

import (
	"sort"

	"github.com/google/uuid"
)

// Suggestion: a relation that is probably missing, offered with "Stimmt" when adding relations to a person:
// "Person is <Kind> of Other" in the UI vocabulary of POST /api/family/relations.
type Suggestion struct {
	Kind   string    `json:"kind"`
	Person uuid.UUID `json:"personId"`
	Other  uuid.UUID `json:"otherId"`
	Reason string    `json:"reason"` // parent_partner | sibling_parent | partner_child | co_parent
}

// SuggestionsFor: up to max likely missing relations around person id (ordered by plausibility), each one valid
// for Check. skip(kind, person, other) lets the caller drop suggestions (invisible persons, "not recorded" marks).
//   - parent_partner: id has one parent, whose current partner (or the other parent of a common child) is offered
//     as the second parent – the only-child case;
//   - sibling_parent: id has one parent; the other parent of id's (half) siblings is offered – "the father of my
//     brothers is probably mine too";
//   - partner_child: a child of id without a second parent – id's current partner is offered as its other parent;
//   - co_parent: the other parent of a child of id without any partner relation to id – offered as partner
//     (kind "partner"; the answer says how: married, a couple, formerly married, formerly a couple).
func (g *Graph) SuggestionsFor(id uuid.UUID, max int, skip func(s Suggestion) bool) []Suggestion {
	p := g.Persons[id]
	if p == nil || p.IsPet() {
		return nil
	}
	type cand struct {
		s     Suggestion
		score int
	}
	var cands []cand
	seen := map[[2]uuid.UUID]bool{}
	parentKind := func(of uuid.UUID) string {
		switch g.Persons[of].Gender {
		case GenderFemale:
			return "mother"
		case GenderMale:
			return "father"
		}
		return "parent"
	}
	add := func(s Suggestion, score int) {
		key := [2]uuid.UUID{s.Person, s.Other}
		q := g.Persons[s.Person]
		if seen[key] || q == nil || q.IsPet() || s.Person == s.Other || (skip != nil && skip(s)) {
			return
		}
		r := Relation{Kind: RelParent, A: s.Person, B: s.Other}
		if s.Kind == "child" {
			r = Relation{Kind: RelParent, A: s.Other, B: s.Person}
		}
		if s.Kind == "partner" {
			r = Relation{Kind: RelPartner, A: s.Person, B: s.Other, Status: StatusFormer} // former: never blocked by another marriage
		}
		opts := ValidateOpts{}
		if s.Kind == "mother" || s.Kind == "father" {
			opts = ValidateOpts{RoleOf: s.Person, Role: map[string]string{"mother": GenderFemale, "father": GenderMale}[s.Kind]}
		}
		if g.Check(Normalize(r), opts) != nil {
			return
		}
		seen[key] = true
		cands = append(cands, cand{s, score})
	}
	// mates of a person: current partners and partners/co-parents with a common child
	mates := func(x uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, pt := range g.partners[x] {
			if pt.Current {
				out = append(out, pt.Other)
			}
		}
		return out
	}
	if ps := g.parents[id]; len(ps) == 1 {
		known := ps[0]
		// siblings via the known parent: their other parents
		count := map[uuid.UUID]int{}
		for _, sib := range g.children[known] {
			if sib == id {
				continue
			}
			for _, op := range g.parents[sib] {
				if op != known {
					count[op]++
				}
			}
		}
		for op, n := range count {
			add(Suggestion{Kind: parentKind(op), Person: op, Other: id, Reason: "sibling_parent"}, 100+n)
		}
		for _, m := range mates(known) {
			add(Suggestion{Kind: parentKind(m), Person: m, Other: id, Reason: "parent_partner"}, 50)
		}
	}
	for _, c := range g.children[id] { // the other parent of a common child, not linked as partners
		for _, op := range g.parents[c] {
			if op != id && !g.isPartner(id, op) {
				add(Suggestion{Kind: "partner", Person: op, Other: id, Reason: "co_parent"}, 120)
			}
		}
	}
	for _, c := range g.children[id] {
		if cp := g.Persons[c]; cp == nil || cp.IsPet() || len(g.parents[c]) != 1 {
			continue
		}
		for _, m := range mates(id) {
			add(Suggestion{Kind: "child", Person: c, Other: m, Reason: "partner_child"}, 40)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	out := make([]Suggestion, 0, max)
	for _, c := range cands {
		if len(out) == max {
			break
		}
		out = append(out, c.s)
	}
	return out
}
