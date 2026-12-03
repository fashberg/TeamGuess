package game

import (
	"math/rand/v2"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// Meaner distractors: share of similar distractors grows with the level, easier variants half as mean.
func TestNearChanceGrowsWithLevel(t *testing.T) {
	at := func(level, tier int) float64 { return (&builder{level: level, tier: tier}).nearChance() }
	if at(3, Tier(3)) != 0 || at(4, Tier(4)) <= 0 {
		t.Fatalf("start: L3 %.2f L4 %.2f", at(3, 1), at(4, 2))
	}
	prev := 0.0
	for l := 4; l <= 20; l++ {
		c := at(l, Tier(l))
		if c < prev || c > 0.9 {
			t.Fatalf("level %d: %.2f (prev %.2f)", l, c, prev)
		}
		prev = c
	}
	if at(10, 1) != at(10, Tier(10))/2 {
		t.Fatal("easier variant should be half as mean")
	}
}

// Similar names and closeness in the org chart end up in the confusion pool, strangers don't.
func TestSamePeoplePoolNamesAndOrg(t *testing.T) {
	str := func(s string) *string { return &s }
	boss := uuid.New()
	subject := store.DirEntry{ID: uuid.New(), Name: "Philipp Maier", GivenName: str("Philipp"), Surname: str("Maier"), ManagerID: &boss}
	twin := store.DirEntry{ID: uuid.New(), Name: "Philip Schulz", GivenName: str("Philip"), Surname: str("Schulz")}
	peer := store.DirEntry{ID: uuid.New(), Name: "Anna Berg", GivenName: str("Anna"), Surname: str("Berg"), ManagerID: &boss}
	stranger := store.DirEntry{ID: uuid.New(), Name: "Zoe Quast", GivenName: str("Zoe"), Surname: str("Quast")}
	d := NewDirectory([]store.DirEntry{subject, twin, peer, stranger})
	b := &builder{d: d, subject: d.Get(subject.ID), level: 12, tier: Tier(12), rng: rand.New(rand.NewPCG(1, 1))}
	in := map[uuid.UUID]bool{}
	for _, e := range b.samePeoplePool(b.subject) {
		in[e.ID] = true
	}
	if !in[twin.ID] || !in[peer.ID] || in[stranger.ID] {
		t.Fatalf("pool: twin %v peer %v stranger %v", in[twin.ID], in[peer.ID], in[stranger.ID])
	}
}

// Basics first: face/department preferred, other facets slowed down until the basics are learned.
func TestBasicsFactor(t *testing.T) {
	if BasicsFactor(FacetFace, 1, nil) != 1.5 || BasicsFactor(FacetDepartment, 4, nil) != 1 || BasicsFactor(FacetNone, 1, nil) != 1 {
		t.Fatal("basics/specials")
	}
	if f := BasicsFactor(FacetTitle, 2, nil); f >= 1 || f <= 0.5 {
		t.Fatalf("title without trainer at tier 2: %.2f", f)
	}
	unknown := &KnowView{}
	known := &KnowView{}
	for i := range unknown.need {
		unknown.need[i], known.need[i] = 1, 0.25
	}
	if BasicsFactor(FacetTitle, 3, unknown) != 0.35 || BasicsFactor(FacetTitle, 3, known) != 1 {
		t.Fatalf("trainer: unknown %.2f known %.2f", BasicsFactor(FacetTitle, 3, unknown), BasicsFactor(FacetTitle, 3, known))
	}
}
