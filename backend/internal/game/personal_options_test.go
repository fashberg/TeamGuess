package game

import (
	"testing"

	"github.com/google/uuid"
	"github.com/teamguess/backend/internal/store"
)

// TestPersonalQuestionRandomOptions: random options of a personal question ("Wer ist der Bruder von Lukas
// Hartmann?") never name a person mentioned in the question (full name or a unique given name) and have the
// creator's gender as long as there are enough such people.
func TestPersonalQuestionRandomOptions(t *testing.T) {
	entries, player := testDirectory(20)
	for i := range entries {
		entries[i].Gender = map[bool]string{true: "m", false: "f"}[i%2 == 0]
		g := []string{"Lukas", "Matthias", "Sophia", "Philip", "Anna"}[i%5] + string(rune('a'+i))
		entries[i].GivenName = &g
	}
	lukas := "Lukas"
	entries[4].GivenName = &lukas // unique given name
	dir := NewDirectory(entries)
	creator := entries[2]
	e := &Engine{}
	rnd := store.Option{Kind: "random"}
	q := func(text string) store.Question {
		return store.Question{ID: uuid.New(), Category: "personal", Target: "person", CreatorID: creator.ID, TextDe: &text,
			Options: []store.Option{{Kind: "self"}, rnd, rnd, rnd}}
	}
	for _, c := range []struct {
		text    string
		exclude uuid.UUID
	}{{"Wer ist der Bruder von " + entries[6].Name + "?", entries[6].ID}, {"Wer ist der Bruder von Lukas?", entries[4].ID}} {
		for i := 0; i < 100; i++ {
			inst, ok := e.materialize(dir, q(c.text), player, false)
			if !ok {
				t.Fatalf("%s: no instance", c.text)
			}
			for _, o := range inst.Payload.Options {
				if *o.Ref == c.exclude {
					t.Fatalf("%s: named person as option", c.text)
				}
				if dir.Get(*o.Ref).Gender != "m" {
					t.Fatalf("%s: option of the other gender: %s", c.text, o.De)
				}
			}
		}
	}
}
