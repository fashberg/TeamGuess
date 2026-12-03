package family

import "github.com/google/uuid"

// Wedding witnesses (Trauzeug:innen): persons who witnessed a marriage. Stored per married partner relation
// (current or former marriage), not part of the kinship inference.

// MaxWitnesses: at most this many wedding witnesses per marriage.
const MaxWitnesses = 4

// witness validation error codes (API: 400 with this code)
const (
	ErrTooManyWitnesses = "too_many_witnesses"
	ErrInvalidWitness   = "invalid_witness"
	ErrNotMarried       = "not_married"
)

// HasWitnesses reports whether a relation can have wedding witnesses: a married partner relation (also former).
func (r Relation) HasWitnesses() bool {
	return r.Kind == RelPartner && (r.Married || r.CivilDate != nil || r.ChurchDate != nil)
}

// ValidateWitnesses checks a complete witness set for relation r: r must be a marriage, at most MaxWitnesses
// distinct persons, each existing in g, not a pet and not one of the spouses. Returns "" or an error code.
func (g *Graph) ValidateWitnesses(r Relation, ids []uuid.UUID) string {
	if !r.HasWitnesses() {
		if len(ids) == 0 {
			return ""
		}
		return ErrNotMarried
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		p := g.Persons[id]
		if p == nil || p.IsPet() || id == r.A || id == r.B {
			return ErrInvalidWitness
		}
	}
	if len(seen) > MaxWitnesses {
		return ErrTooManyWitnesses
	}
	return ""
}
