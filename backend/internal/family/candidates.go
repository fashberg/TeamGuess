package family

import (
	"errors"
	"sort"

	"github.com/google/uuid"
)

// Expand turns a requested (normalized) relation into the edges that are actually stored: a sibling edge where
// exactly one side has stored parents becomes parent edges from those parents to the other side ("mother's other
// child = sibling"). Siblings where both sides (or, for half siblings, any side) have stored parents can't be
// stored as a sibling edge: ErrUseParents. Other kinds are returned unchanged.
func (g *Graph) Expand(r Relation) ([]Relation, error) {
	if r.Kind != RelSibling {
		return []Relation{r}, nil
	}
	pa, pb := g.parents[r.A], g.parents[r.B]
	attach := func(parents []uuid.UUID, child uuid.UUID) []Relation {
		out := make([]Relation, 0, len(parents))
		for _, par := range parents {
			out = append(out, Normalize(Relation{ID: uuid.New(), Kind: RelParent, A: par, B: child}))
		}
		return out
	}
	switch {
	case len(pa) > 0 && len(pb) > 0:
		return nil, &ValidationError{Code: ErrUseParents}
	case len(pa) == 0 && len(pb) > 0 && !r.Half:
		return attach(pb, r.A), nil
	case len(pb) == 0 && len(pa) > 0 && !r.Half:
		return attach(pa, r.B), nil
	case len(pa) > 0 || len(pb) > 0: // half sibling with stored parents: which parent is shared is unknown
		return nil, &ValidationError{Code: ErrUseParents}
	}
	return []Relation{r}, nil
}

// Check validates a requested relation as it would be stored (Expand + Validate of every resulting edge
// against the current graph). Returns the first *ValidationError (nil = the relation can be added).
func (g *Graph) Check(r Relation, opts ValidateOpts) error {
	edges, err := g.Expand(r)
	if err != nil {
		return err
	}
	for _, e := range edges {
		if _, err := g.Validate(e, opts); err != nil {
			return err
		}
	}
	return nil
}

// Blocked is a person that can't take part in a requested relation; Soft = only a plausibility rule
// (IsSoft) fails, admins may still save it with Force.
type Blocked struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Soft bool      `json:"soft"`
}

// Candidates runs Check for every person of the graph (except skip) with the relation built by build and
// returns the persons for which the relation is impossible. Missing dates never block (see Validate).
// Soft codes are only reported when no hard rule fails (Validate checks the hard rules first per edge,
// a second pass with Force finds hard failures hidden behind a soft one).
func (g *Graph) Candidates(skip uuid.UUID, build func(candidate uuid.UUID) (Relation, ValidateOpts, bool)) []Blocked {
	out := []Blocked{}
	for id := range g.Persons {
		if id == skip {
			continue
		}
		r, opts, ok := build(id)
		if !ok {
			continue
		}
		err := g.Check(r, opts)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			continue
		}
		b := Blocked{ID: id, Code: ve.Code, Soft: IsSoft(ve.Code)}
		if b.Soft {
			forced := opts
			forced.Force = true
			if err2 := g.Check(r, forced); errors.As(err2, &ve) {
				b = Blocked{ID: id, Code: ve.Code}
			}
		}
		out = append(out, b)
	}
	sortBlocked(out)
	return out
}

func sortBlocked(b []Blocked) {
	sort.Slice(b, func(i, j int) bool { return lessID(b[i].ID, b[j].ID) })
}
