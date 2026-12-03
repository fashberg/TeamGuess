package game

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// kinBand: wrong answers come from the correct person's close family first – the far branch only when needed.
func TestKinBand(t *testing.T) {
	ids := map[string]uuid.UUID{}
	var persons []family.Person
	for _, n := range []string{"Anna", "Mama", "Papa", "Bruder", "Oma", "Fremd1", "Fremd2", "Fremd3"} {
		ids[n] = uuid.New()
		persons = append(persons, family.Person{ID: ids[n], Kind: family.KindPerson, GivenName: n})
	}
	rel := func(a, b string) family.Relation {
		return family.Relation{ID: uuid.New(), Kind: family.RelParent, A: ids[a], B: ids[b]}
	}
	g := family.New(persons, []family.Relation{rel("Mama", "Anna"), rel("Papa", "Anna"), rel("Mama", "Bruder"), rel("Oma", "Mama"),
		rel("Fremd1", "Fremd2"), rel("Fremd1", "Fremd3")})
	var pool []*store.DirEntry
	entry := map[string]*store.DirEntry{}
	for _, p := range persons {
		e := &store.DirEntry{ID: p.ID, Name: p.GivenName}
		entry[p.GivenName] = e
		pool = append(pool, e)
	}
	band := kinBand(g, entry["Anna"], pool, 3, uuid.Nil)
	if len(band) == 0 {
		t.Fatal("no band")
	}
	for _, e := range band {
		if e.Name == "Fremd1" || e.Name == "Fremd2" || e.Name == "Fremd3" || e.Name == "Anna" {
			t.Errorf("unrelated or correct person in the band: %s", e.Name)
		}
	}
	if kinBand(g, entry["Anna"], pool, 6, uuid.Nil) != nil {
		t.Error("too few relatives: nil (fallback to the distance band)")
	}
}
