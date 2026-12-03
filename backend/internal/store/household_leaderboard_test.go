package store

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
)

// TestHouseholdLeaderboard: grouping by household on the graph; same surnames stay separate; the key never names a
// person outside the viewer's range.
func TestHouseholdLeaderboard(t *testing.T) {
	p := func(given, surname, gender string) family.Person {
		return family.Person{ID: uuid.New(), Kind: family.KindPerson, GivenName: given, Surname: surname, Gender: gender}
	}
	hans, grete, kai := p("Hans", "Berg", family.GenderMale), p("Grete", "Berg", family.GenderFemale), p("Kai", "Berg", family.GenderMale)
	ole, uta := p("Ole", "Berg", family.GenderMale), p("Uta", "", family.GenderFemale)
	rel := func(kind string, a, b family.Person, married bool) family.Relation {
		return family.Relation{ID: uuid.New(), Kind: kind, A: a.ID, B: b.ID, Status: family.StatusCurrent, Married: married}
	}
	g := family.New([]family.Person{hans, grete, kai, ole, uta}, []family.Relation{
		rel(family.RelPartner, hans, grete, true), rel(family.RelParent, hans, kai, false), rel(family.RelParent, grete, kai, false),
	})
	u1, u2, u3, u4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pts := []PersonPoints{{u1, grete.ID, 10}, {u2, kai.ID, 30}, {u3, ole.ID, 25}, {u4, uta.ID, 5}}

	rows := HouseholdLeaderboard(g, pts, nil)
	want := []DeptRow{
		{Key: hans.ID.String(), Department: "Berg (Hans)", Points: 40, Players: 2, PerPlayer: 20},
		{Key: ole.ID.String(), Department: "Berg (Ole)", Points: 25, Players: 1, PerPlayer: 25},
		{Key: uta.ID.String(), Department: "", Points: 5, Players: 1, PerPlayer: 5},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows %+v", rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d: %+v, want %+v", i, rows[i], want[i])
		}
	}
	// the head Hans is outside the viewer's range: the key is a visible member instead
	sees := func(id uuid.UUID) bool { return id != hans.ID }
	rows = HouseholdLeaderboard(g, pts[:2], sees)
	if len(rows) != 1 || rows[0].Key == hans.ID.String() || (rows[0].Key != grete.ID.String() && rows[0].Key != kai.ID.String()) {
		t.Fatalf("hidden head leaked: %+v", rows)
	}
}
