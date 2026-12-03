package game

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// otherQuestion: an active "about someone else" question of creator about subject (person id).
func (f *visFix) otherQuestion(t *testing.T, creator string, subject uuid.UUID, text string, opts ...store.Option) store.Question {
	t.Helper()
	open := SubjectOpen
	var id uuid.UUID
	f.in(t, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateQuestion(context.Background(), tx, store.NewQuestion{TenantID: f.tn.ID, CreatorID: f.user[creator],
			Category: CategoryOther, Target: "person", SourceLang: "de", TextDe: &text, TextEn: &text,
			Options: append([]store.Option{personOpt(subject)}, opts...), SubjectPersonID: &subject, SubjectStatus: &open})
		if err != nil {
			return err
		}
		return store.SetQuestionStatus(context.Background(), tx, id, "active", nil)
	})
	return f.question(t, id)
}

// TestAboutOtherOptionsAndServe: buildOptions stores the subject as the correct person answer (never oneself or an
// invisible person); served questions have the subject as the correct answer and reveal (even when named in the
// text) – never served to the subject, and the asker/subject are no candidates.
func TestAboutOtherOptionsAndServe(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	alma := f.user["Alma"]
	dir, _ := f.viewDir(t, f.tn, "Alma")
	axel, arnold := f.person["Axel"], f.person["Arnold"]
	in := func(subject uuid.UUID) CreateInput {
		return CreateInput{Category: CategoryOther, Lang: "de", Text: "Wer ist schon einmal Fallschirm gesprungen?",
			SubjectPersonID: &subject, Distractors: []Distractor{{Mode: "pick", Ref: &axel}, {Mode: "random"}, {Mode: "random"}}}
	}
	target, opts, err := buildOptions(dir, alma, in(arnold), true, false)
	if err != nil || target != "person" || opts[0].Kind != store.OptionPerson || *opts[0].Ref != arnold || *opts[1].Ref != axel {
		t.Fatalf("options: %s %+v %v", target, opts, err)
	}
	for name, c := range map[string]struct {
		subject uuid.UUID
		code    string
	}{
		"self":      {f.person["Alma"], "subject_self"},
		"invisible": {f.person["Benno"], "subject_not_visible"},
		"duplicate": {axel, "duplicate_option"},
	} {
		var ve ValidationError
		if _, _, err := buildOptions(dir, alma, in(c.subject), true, false); !errors.As(err, &ve) || ve.Code != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Alma asks about Arnold (named in the text): played by the admin → Arnold is correct and revealed
	q := f.otherQuestion(t, "Alma", arnold, "Ist Arnold Albrecht schon einmal Fallschirm gesprungen – oder wer?", randomOpt, randomOpt, randomOpt)
	var full *Directory
	f.in(t, func(tx pgx.Tx) error {
		var err error
		full, err = f.eng.Directory(ctx, tx, f.tn.ID)
		return err
	})
	for i := 0; i < 5; i++ {
		inst, ok := f.eng.materializeFor(full, q, f.user["admin"], false, nil)
		if !ok {
			t.Fatal("not playable")
		}
		c := inst.Payload.Options[inst.CorrectIndex]
		if c.Ref == nil || *c.Ref != arnold || inst.Payload.Reveal == nil || inst.Payload.CreatorName != "" {
			t.Fatalf("correct %+v reveal %+v", c, inst.Payload.Reveal)
		}
		for j, o := range inst.Payload.Options {
			if j != inst.CorrectIndex && (o.Ref == nil || *o.Ref == arnold || *o.Ref == f.person["Alma"]) {
				t.Fatalf("wrong answer %+v", o)
			}
		}
	}
	arnoldDir, _ := f.viewDir(t, f.tn, "Arnold")
	if _, ok := f.eng.materializeFor(arnoldDir, q, f.user["Arnold"], false, nil); ok {
		t.Fatal("served to the subject")
	}
	for _, who := range []string{"Alma", "Arnold"} {
		var cands []store.Question
		f.in(t, func(tx pgx.Tx) error {
			var err error
			cands, err = store.CandidateQuestions(ctx, tx, f.user[who], 100)
			return err
		})
		for _, c := range cands {
			if c.ID == q.ID {
				t.Errorf("%s is a candidate", who)
			}
		}
	}
	// the subject deleted → the question is deactivated (purge rewrites the correct answer)
	f.in(t, func(tx pgx.Tx) error { return store.PurgeFamilyPerson(ctx, tx, arnold) })
	if st := f.question(t, q.ID).Status; st != "deactivated" {
		t.Fatalf("after purge: %s", st)
	}
}

// TestAboutOtherTextMode: mode 2 "question about the person" (target freetext) – buildOptions stores four text
// answers (correct first) plus the subject checks; served with text answers to others, never to the subject.
func TestAboutOtherTextMode(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	alma := f.user["Alma"]
	dir, _ := f.viewDir(t, f.tn, "Alma")
	arnold := f.person["Arnold"]
	in := CreateInput{Category: CategoryOther, Target: "freetext", Lang: "de", Text: "Wie ist der zweite Vorname von Arnold?",
		SubjectPersonID: &arnold, Answers: []string{"Karl", "Paul", "Max", "Otto"}, CorrectIndex: 1}
	target, opts, err := buildOptions(dir, alma, in, false, false) // general not allowed doesn't matter here
	if err != nil || target != "freetext" || len(opts) != 4 || opts[0].Kind != "text" || opts[0].De != "Paul" || opts[1].De != "Karl" {
		t.Fatalf("options: %s %+v %v", target, opts, err)
	}
	self := f.person["Alma"]
	bad := in
	bad.SubjectPersonID = &self
	var ve ValidationError
	if _, _, err := buildOptions(dir, alma, bad, true, false); !errors.As(err, &ve) || ve.Code != "subject_self" {
		t.Fatalf("self: %v", err)
	}
	bad = in
	bad.Answers = []string{"Karl", "karl", "Max", "Otto"}
	if _, _, err := buildOptions(dir, alma, bad, true, false); !errors.As(err, &ve) || ve.Code != "duplicate_option" {
		t.Fatalf("duplicate: %v", err)
	}

	open := SubjectOpen
	text := in.Text
	var id uuid.UUID
	f.in(t, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: f.tn.ID, CreatorID: alma, Category: CategoryOther,
			Target: "freetext", SourceLang: "de", TextDe: &text, TextEn: &text, Options: opts, SubjectPersonID: &arnold, SubjectStatus: &open})
		if err != nil {
			return err
		}
		return store.SetQuestionStatus(ctx, tx, id, "active", nil)
	})
	q := f.question(t, id)
	var full *Directory
	f.in(t, func(tx pgx.Tx) error {
		var err error
		full, err = f.eng.Directory(ctx, tx, f.tn.ID)
		return err
	})
	inst, ok := f.eng.materializeFor(full, q, f.user["admin"], false, nil)
	if !ok {
		t.Fatal("not playable")
	}
	if c := inst.Payload.Options[inst.CorrectIndex]; c.De != "Paul" || c.En != "Paul" || c.Ref != nil || len(inst.Payload.Options) != 4 {
		t.Fatalf("served: %+v", inst.Payload.Options)
	}
	arnoldDir, _ := f.viewDir(t, f.tn, "Arnold")
	if _, ok := f.eng.materializeFor(arnoldDir, q, f.user["Arnold"], false, nil); ok {
		t.Fatal("served to the subject")
	}
	for _, who := range []string{"Alma", "Arnold"} {
		var cands []store.Question
		f.in(t, func(tx pgx.Tx) error {
			var err error
			cands, err = store.CandidateQuestions(ctx, tx, f.user[who], 100)
			return err
		})
		for _, c := range cands {
			if c.ID == q.ID {
				t.Errorf("%s is a candidate", who)
			}
		}
	}
	// the subject deleted → deactivated
	f.in(t, func(tx pgx.Tx) error { return store.PurgeFamilyPerson(ctx, tx, arnold) })
	if st := f.question(t, q.ID).Status; st != "deactivated" {
		t.Fatalf("after purge: %s", st)
	}
}
