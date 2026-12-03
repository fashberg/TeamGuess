package game

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// TestPersonalDistractorPreferences: random answers of own person questions prefer people of a similar age and
// active players (above all those with own questions).
func TestPersonalDistractorPreferences(t *testing.T) {
	entries, player := testDirectory(40)
	for i := range entries {
		entries[i].Gender = "m"
	}
	dir := NewDirectory(entries)
	creator := dir.Users[2]
	for i, u := range dir.Users {
		b := "20-29"
		if i%2 == 1 {
			b = "60-69"
		}
		u.Traits = &store.PhotoTraits{AgeBracket: b}
	}
	creator.Traits = &store.PhotoTraits{AgeBracket: "20-29"}
	active := dir.Users[5] // odd index: other age, but an active question creator
	active.Activity = store.PlayerActivity{Played: true, Recent: true, Questions: 2}
	dist, near := dir.ComputeDistances(player), dir.ComputeDistances(creator.ID)
	sameAge, picksActive := 0, 0
	const n = 4000
	for i := 0; i < n; i++ {
		p := personalDistractor(dir, map[uuid.UUID]bool{creator.ID: true, player: true}, dist, near, creator)
		if p.Traits.AgeBracket == "20-29" {
			sameAge++
		}
		if p == active {
			picksActive++
		}
	}
	if sameAge < n*3/4 {
		t.Fatalf("similar age not preferred: %d/%d", sameAge, n)
	}
	// a plain person of the other age gets ~1/(19 other-age people) of the other-age picks; the active one far more
	if picksActive < (n-sameAge)/19*3 {
		t.Fatalf("active question creator not preferred: %d of %d other-age picks", picksActive, n-sameAge)
	}
}
