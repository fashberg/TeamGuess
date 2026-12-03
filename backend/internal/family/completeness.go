package family

import (
	"time"

	"github.com/google/uuid"
)

// Completeness marks ("Das sind alle Kinder von Martina", migration 00062): someone confirmed that all children of
// a person are recorded. Count questions (children, siblings, grandchildren, cousins) are only fair when the
// counted set is known to be complete, so the game gates them on the derived functions below.

// AspectChildren: the only completeness aspect so far – all children of the person, from any partner.
const AspectChildren = "children"

// AdultAge: persons younger than this count as minors for the questions (no residence) and have no children of
// their own as far as the game is concerned (their children set is implicitly complete).
const AdultAge = 18

// Mark is one completeness mark: ChildIDs is the snapshot of the children shown when it was confirmed (empty =
// "has no children").
type Mark struct {
	PersonID  uuid.UUID
	Aspect    string
	ChildIDs  []uuid.UUID
	CreatedBy *uuid.UUID
	CreatedAt time.Time
}

// ChildrenStatus: the derived completeness of a person's children.
type ChildrenStatus struct {
	Complete bool  // children set known to be complete (valid mark or implicit)
	Stale    bool  // a mark exists but a current child is missing from its snapshot
	Implicit bool  // minor: complete without a mark
	Mark     *Mark // the stored mark (nil if none)
}

// ChildrenMark: the stored children mark of a person (nil if none).
func (g *Graph) ChildrenMark(id uuid.UUID) *Mark {
	m, ok := g.marks[id]
	if !ok {
		return nil
	}
	return &m
}

// Marks: all completeness marks of the graph (for rebuilding graphs).
func (g *Graph) Marks() []Mark {
	out := make([]Mark, 0, len(g.marks))
	for _, m := range g.marks {
		out = append(out, m)
	}
	return out
}

// markStale: a current child of the person is not in the snapshot (removing children never makes it stale).
func (g *Graph) markStale(m Mark) bool {
	in := make(map[uuid.UUID]bool, len(m.ChildIDs))
	for _, c := range m.ChildIDs {
		in[c] = true
	}
	for _, c := range g.children[m.PersonID] {
		if !in[c] {
			return true
		}
	}
	return false
}

// implicitlyChildless: a person younger than AdultAge (deceased: at death) – never without a birth date.
func (g *Graph) implicitlyChildless(id uuid.UUID, at time.Time) bool {
	p := g.Persons[id]
	if p == nil || p.IsPet() {
		return false
	}
	age, ok := p.Age(at)
	return ok && age < AdultAge
}

// ChildrenOf: the derived completeness of the person's children at `at`.
func (g *Graph) ChildrenOf(id uuid.UUID, at time.Time) ChildrenStatus {
	var st ChildrenStatus
	if m := g.ChildrenMark(id); m != nil {
		st.Mark = m
		st.Stale = g.markStale(*m)
	}
	st.Implicit = g.implicitlyChildless(id, at)
	st.Complete = st.Implicit || (st.Mark != nil && !st.Stale)
	return st
}

// ChildrenComplete: all children of the person are recorded (valid mark or minor).
func (g *Graph) ChildrenComplete(id uuid.UUID, at time.Time) bool {
	return g.ChildrenOf(id, at).Complete
}

// SiblingsComplete: all (incl. half) siblings are recorded – both parents are recorded and their children are
// complete. A missing parent (unknown or marked not recorded) means never complete.
func (g *Graph) SiblingsComplete(id uuid.UUID, at time.Time) bool {
	ps := g.parents[id]
	if len(ps) < 2 {
		return false
	}
	for _, p := range ps {
		if !g.ChildrenComplete(p, at) {
			return false
		}
	}
	return true
}

// GrandchildrenComplete: the person's children and each child's children are complete.
func (g *Graph) GrandchildrenComplete(id uuid.UUID, at time.Time) bool {
	if !g.ChildrenComplete(id, at) {
		return false
	}
	for _, c := range g.children[id] {
		if !g.ChildrenComplete(c, at) {
			return false
		}
	}
	return true
}

// CousinsComplete: both parents are recorded, their siblings are complete and so are the children of every
// aunt/uncle.
func (g *Graph) CousinsComplete(id uuid.UUID, at time.Time) bool {
	ps := g.parents[id]
	if len(ps) < 2 {
		return false
	}
	for _, p := range ps {
		if !g.SiblingsComplete(p, at) {
			return false
		}
		for _, s := range g.Siblings(p) {
			if !g.ChildrenComplete(s.ID, at) {
				return false
			}
		}
	}
	return true
}
