package family

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidateWitnesses(t *testing.T) {
	f := newFixture()
	for _, n := range []string{"Anna", "Bert", "W1", "W2", "W3", "W4", "W5"} {
		f.person(n, GenderNeutral, 0, false)
	}
	f.pet("Bello", "Hund")
	f.rel(RelPartner, "Anna", "Bert", married, former)
	f.rel(RelPartner, "W1", "W2")
	g := f.graph()
	var marriage, unmarried Relation
	for _, r := range g.Relations() {
		if r.Married {
			marriage = r
		} else {
			unmarried = r
		}
	}
	ids := func(names ...string) []uuid.UUID {
		out := []uuid.UUID{}
		for _, n := range names {
			out = append(out, f.ids[n])
		}
		return out
	}
	for _, tc := range []struct {
		name string
		rel  Relation
		ids  []uuid.UUID
		want string
	}{
		{"former marriage, four", marriage, ids("W1", "W2", "W3", "W4"), ""},
		{"duplicates count once", marriage, ids("W1", "W1", "W2"), ""},
		{"empty", marriage, nil, ""},
		{"five", marriage, ids("W1", "W2", "W3", "W4", "W5"), ErrTooManyWitnesses},
		{"spouse", marriage, ids("W1", "Anna"), ErrInvalidWitness},
		{"pet", marriage, ids("Bello"), ErrInvalidWitness},
		{"unknown", marriage, []uuid.UUID{uuid.New()}, ErrInvalidWitness},
		{"not married", unmarried, ids("W3"), ErrNotMarried},
		{"not married, clearing", unmarried, nil, ""},
	} {
		if got := g.ValidateWitnesses(tc.rel, tc.ids); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
