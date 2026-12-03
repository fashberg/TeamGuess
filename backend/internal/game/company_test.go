package game

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

func TestBuildCompanyOptionsValidation(t *testing.T) {
	entries, _ := testDirectory(20)
	dir := NewDirectory(entries)
	tenant := uuid.New()
	a, b := entries[1].ID, entries[2].ID
	unknown := uuid.New()
	text := func(s string) CompanyAnswer { return CompanyAnswer{Kind: "text", Text: s} }
	user := func(id uuid.UUID) CompanyAnswer { return CompanyAnswer{Kind: "user", Ref: &id} }
	random := CompanyAnswer{Kind: "random"}
	cases := []struct {
		name    string
		in      CompanyInput
		code    string
		target  string
		correct string // kind at index 0
	}{
		{"freetext", CompanyInput{Lang: "de", Text: "Wann wurde die Firma gegründet?", CorrectIndex: 2,
			Answers: []CompanyAnswer{text("1990"), text("2001"), text("1985"), text("2010")}}, "", "freetext", "text"},
		{"person", CompanyInput{Lang: "en", Text: "Who founded the company?", CorrectIndex: 1,
			Answers: []CompanyAnswer{random, user(a), user(b), random}}, "", "person", "user"},
		{"mixed", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?", CorrectIndex: 3,
			Answers: []CompanyAnswer{random, user(a), text("Niemand"), text("Der Chef")}}, "", "mixed", "text"},
		{"too few", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?", Answers: []CompanyAnswer{random, user(a), text("x")}}, "answers", "", ""},
		{"bad index", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?", CorrectIndex: 4,
			Answers: []CompanyAnswer{random, user(a), text("x"), text("y")}}, "answers", "", ""},
		{"correct random", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?", CorrectIndex: 0,
			Answers: []CompanyAnswer{random, user(a), text("x"), text("y")}}, "correct_must_be_fixed", "", ""},
		{"unknown user", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?",
			Answers: []CompanyAnswer{user(unknown), random, random, random}}, "unknown_user", "", ""},
		{"duplicate user", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?",
			Answers: []CompanyAnswer{user(a), user(a), random, random}}, "duplicate_option", "", ""},
		{"duplicate text", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?",
			Answers: []CompanyAnswer{text("Ja"), text("ja "), text("Nein"), text("Vielleicht")}}, "duplicate_option", "", ""},
		{"empty text", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?",
			Answers: []CompanyAnswer{text(" "), text("a"), text("b"), text("c")}}, "answer_length", "", ""},
		{"bad kind", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?",
			Answers: []CompanyAnswer{{Kind: "location"}, text("a"), text("b"), text("c")}}, "answer_kind", "", ""},
		{"short text", CompanyInput{Lang: "de", Text: "Wer?", Answers: []CompanyAnswer{text("a"), text("b"), text("c"), text("d")}}, "text_length", "", ""},
		{"foreign image", CompanyInput{Lang: "de", Text: "Wer hat den Firmenlauf gewonnen?", ImageKey: ptr(uuid.NewString() + "/uploads/x.jpg"),
			Answers: []CompanyAnswer{text("a"), text("b"), text("c"), text("d")}}, "image", "", ""},
	}
	for _, c := range cases {
		in := c.in
		target, _, opts, err := buildCompanyOptions(dir, tenant, false, &in)
		if c.code != "" {
			var ve ValidationError
			if !errors.As(err, &ve) || ve.Code != c.code {
				t.Errorf("%s: want %s, got %v", c.name, c.code, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if target != c.target || len(opts) != 4 || opts[0].Kind != c.correct {
			t.Errorf("%s: target %s opts %+v", c.name, target, opts)
		}
	}
	// correct answer ends up at index 0, text in the source language
	in := cases[0].in
	_, _, opts, _ := buildCompanyOptions(dir, tenant, false, &in)
	if opts[0].De != "1985" || opts[0].En != "" {
		t.Errorf("correct must be index 0 in source lang: %+v", opts[0])
	}
}

func ptr[T any](v T) *T { return &v }

func TestCompanyOptionsMaterialize(t *testing.T) {
	entries, player := testDirectory(20)
	dir := NewDirectory(entries)
	correct, distractor := entries[3].ID, entries[4].ID
	gone := uuid.New() // opted out/deactivated: not in the directory
	q := store.Question{ID: uuid.New(), Category: CategoryCompany, Target: "person", TextDe: ptr("Wer hat die Firma gegründet?"),
		Options: []store.Option{{Kind: "user", Ref: &correct}, {Kind: "random"}, {Kind: "user", Ref: &gone}, {Kind: "user", Ref: &distractor}}}
	e := &Engine{}
	for i := 0; i < 30; i++ {
		inst, ok := e.materialize(dir, q, player, false)
		if !ok {
			t.Fatal("company question must be playable without creator")
		}
		p := inst.Payload
		if p.Category != CategoryCompany || p.CreatorName != "" || p.Kind != "personalized" {
			t.Fatalf("payload %+v", p.InstancePayload)
		}
		if ref := p.Options[inst.CorrectIndex].Ref; ref == nil || *ref != correct {
			t.Fatalf("correct option must be the correct person")
		}
		if p.Reveal == nil || p.Reveal.UserID == nil || *p.Reveal.UserID != correct {
			t.Fatalf("reveal must show the correct person: %+v", p.Reveal)
		}
		seen := map[uuid.UUID]bool{}
		hasDistractor := false
		for _, o := range p.Options {
			if o.Ref == nil || seen[*o.Ref] || *o.Ref == player || *o.Ref == gone {
				t.Fatalf("options must be distinct available people without the player: %+v", p.Options)
			}
			seen[*o.Ref] = true
			hasDistractor = hasDistractor || *o.Ref == distractor
		}
		if !hasDistractor {
			t.Fatal("picked distractor missing")
		}
	}
	// correct person not (or no longer) available or the player themselves → not playable
	q.Options[0].Ref = &gone
	if _, ok := e.materialize(dir, q, player, false); ok {
		t.Error("missing correct person must make the question unplayable")
	}
	q.Options[0].Ref = &player
	if _, ok := e.materialize(dir, q, player, false); ok {
		t.Error("player must not be asked about themselves")
	}

	// free text: fallback to the source language, no resolution
	ft := store.Question{ID: uuid.New(), Category: CategoryCompany, Target: "mixed", TextEn: ptr("Who won the company run?"),
		Options: []store.Option{{Kind: "text", En: "Nobody"}, {Kind: "random"}, {Kind: "text", De: "Der Chef", En: "The boss"}, {Kind: "user", Ref: &distractor}}}
	inst, ok := e.materialize(dir, ft, player, false)
	if !ok {
		t.Fatal("mixed question must be playable")
	}
	if o := inst.Payload.Options[inst.CorrectIndex]; o.De != "Nobody" || o.En != "Nobody" || o.Ref != nil {
		t.Errorf("text fallback: %+v", o)
	}
	if inst.Payload.Reveal != nil || inst.Payload.TextDe != "Who won the company run?" {
		t.Errorf("text answer: no reveal, text fallback: %+v", inst.Payload)
	}
}
