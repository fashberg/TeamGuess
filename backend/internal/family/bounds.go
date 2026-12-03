package family

import (
	"time"

	"github.com/google/uuid"
)

// Birth ranges: the earliest and latest possible birth date of every person, also without a known birth date –
// from the own dates and, transitively, from parents and children: a parent is at least HardMinParentAge years
// older than the child, a child is born at most ParentDeathMonths after a parent's death, nobody is born after
// their death or in the future. MaxParentAge narrows the estimate shown as an age range but never blocks a relation.

// HardMinParentAge: nobody becomes a parent before this age (not overridable; MinParentAge is the plausibility rule).
const HardMinParentAge = 10

// ParentDeathMonths: a child is born at most this many months after a parent's death (not overridable).
const ParentDeathMonths = 12

// MaxParentAge: parents are at most this much older than their children (estimate only).
const MaxParentAge = 70

// BirthRange: possible birth dates (nil = open). Lo > Hi: the recorded data contradict each other.
type BirthRange struct {
	Lo, Hi *time.Time
}

func (b BirthRange) feasible() bool { return b.Lo == nil || b.Hi == nil || !b.Lo.After(*b.Hi) }

// BirthRangeOf: the birth range of a person (hard rules only: usable for validation).
func (g *Graph) BirthRangeOf(id uuid.UUID) BirthRange {
	g.bOnce.Do(func() { g.bounds = g.birthRanges(time.Now(), false) })
	return g.bounds[id]
}

// AgeRange (internal, never shown): estimated minimum and maximum age today (ok = false: unknown, birth date known or contradictory data).
// Uses the hard rules plus MaxParentAge.
func (g *Graph) AgeRange(id uuid.UUID, now time.Time) (lo, hi int, ok bool) {
	p := g.Persons[id]
	if p == nil || p.BirthAt() != nil || p.IsPet() {
		return 0, 0, false
	}
	b := g.birthRanges(now, true)[id]
	if (b.Lo == nil && b.Hi == nil) || !b.feasible() {
		return 0, 0, false
	}
	at := now
	if d := p.DeathAt(); d != nil {
		at = *d
	}
	lo, hi = -1, -1
	if b.Hi != nil {
		lo = max(0, YearsBetween(*b.Hi, at))
	}
	if b.Lo != nil {
		hi = YearsBetween(*b.Lo, at)
	}
	return lo, hi, lo >= 0 || hi >= 0
}

// birthRanges propagates the constraints to a fixpoint (parent edges form a DAG: a few passes suffice).
func (g *Graph) birthRanges(now time.Time, estimate bool) map[uuid.UUID]BirthRange {
	out := make(map[uuid.UUID]BirthRange, len(g.Persons))
	lower := func(id uuid.UUID, t time.Time) bool { // raise Lo
		b := out[id]
		if b.Lo == nil || t.After(*b.Lo) {
			b.Lo = &t
			out[id] = b
			return true
		}
		return false
	}
	upper := func(id uuid.UUID, t time.Time) bool { // lower Hi
		b := out[id]
		if b.Hi == nil || t.Before(*b.Hi) {
			b.Hi = &t
			out[id] = b
			return true
		}
		return false
	}
	for id, p := range g.Persons {
		if p.IsPet() {
			continue
		}
		if lo, hi := p.BirthLo(), p.BirthHi(); lo != nil && hi != nil { // year-only: the whole year
			lower(id, *lo)
			upper(id, *hi)
			continue
		}
		upper(id, now)
		if d := p.DeathHi(); d != nil {
			upper(id, *d)
		}
	}
	for pass := 0; pass < 2*len(g.Persons)+2; pass++ {
		changed := false
		for child, ps := range g.parents {
			for _, par := range ps {
				if g.Persons[par] == nil || g.Persons[child] == nil {
					continue
				}
				pb, cb := out[par], out[child]
				if cb.Hi != nil { // the parent was born at least HardMinParentAge years before the child's latest birth
					changed = upper(par, cb.Hi.AddDate(-HardMinParentAge, 0, 0)) || changed
				}
				if pb.Lo != nil {
					changed = lower(child, pb.Lo.AddDate(HardMinParentAge, 0, 0)) || changed
				}
				if d := g.Persons[par].DeathHi(); d != nil {
					changed = upper(child, d.AddDate(0, ParentDeathMonths, 0)) || changed
				}
				if estimate {
					if cb.Lo != nil {
						changed = lower(par, cb.Lo.AddDate(-MaxParentAge, 0, 0)) || changed
					}
					if pb.Hi != nil {
						changed = upper(child, pb.Hi.AddDate(MaxParentAge, 0, 0)) || changed
					}
				}
			}
		}
		if !changed {
			break
		}
	}
	return out
}

// parentRangeConflict: hard date rules of a parent edge with the birth ranges (contradictory ranges never block).
func (g *Graph) parentRangeConflict(parent, child uuid.UUID) string {
	pb, cb := g.BirthRangeOf(parent), g.BirthRangeOf(child)
	if !pb.feasible() || !cb.feasible() {
		return ""
	}
	if pb.Lo != nil && cb.Hi != nil && pb.Lo.AddDate(HardMinParentAge, 0, 0).After(*cb.Hi) {
		return ErrParentTooYoung
	}
	if d := g.Persons[parent].DeathHi(); d != nil && cb.Lo != nil && d.AddDate(0, ParentDeathMonths, 0).Before(*cb.Lo) {
		return ErrParentDied
	}
	if d := g.Persons[child].DeathHi(); d != nil && pb.Lo != nil && d.Before(pb.Lo.AddDate(HardMinParentAge, 0, 0)) {
		return ErrParentTooYoung
	}
	return ""
}
