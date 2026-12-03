package game

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// in runs fn in the fixture tenant's transaction.
func (f *visFix) in(t *testing.T, fn func(tx pgx.Tx) error) {
	t.Helper()
	if err := f.d.InTenant(context.Background(), f.tn.ID, fn); err != nil {
		t.Fatal(err)
	}
}

func (f *visFix) question(t *testing.T, id uuid.UUID) store.Question {
	t.Helper()
	var q store.Question
	f.in(t, func(tx pgx.Tx) error {
		var err error
		q, err = store.GetQuestion(context.Background(), tx, id)
		return err
	})
	return q
}

// personalQuestion: an active own person question of creator with the given options.
func (f *visFix) personalQuestion(t *testing.T, creator string, opts ...store.Option) uuid.UUID {
	t.Helper()
	text := "Wer hat als Kind am liebsten Pfannkuchen gegessen?"
	var id uuid.UUID
	f.in(t, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateQuestion(context.Background(), tx, store.NewQuestion{TenantID: f.tn.ID, CreatorID: f.user[creator],
			Category: "personal", Target: "person", SourceLang: "de", TextDe: &text, TextEn: &text, Options: opts})
		if err != nil {
			return err
		}
		return store.SetQuestionStatus(context.Background(), tx, id, "active", nil)
	})
	return id
}

// familyQuestion: an active family question (person_name) with the given options.
func (f *visFix) familyQuestion(t *testing.T, opts ...store.Option) uuid.UUID {
	t.Helper()
	text := "Wer hat den Familienstammbaum angefangen?"
	at := AnswerPersonName
	var id uuid.UUID
	f.in(t, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateCompanyQuestion(context.Background(), tx, store.NewQuestion{TenantID: f.tn.ID, Target: "person",
			SourceLang: "de", TextDe: &text, TextEn: &text, Options: opts, AnswerType: &at}, f.user["admin"])
		if err != nil {
			return err
		}
		return store.SetQuestionStatus(context.Background(), tx, id, "active", nil)
	})
	return id
}

func personOpt(id uuid.UUID) store.Option { return store.Option{Kind: store.OptionPerson, Ref: &id} }
func userOpt(id uuid.UUID) store.Option   { return store.Option{Kind: store.OptionUser, Ref: &id} }

var randomOpt = store.Option{Kind: store.OptionRandom}

// TestSearchPersonsVisibility: the editor's person search finds persons without login, never invisible persons, pets
// or the viewer; random preview samples follow the same rules; company tenants are refused.
func TestSearchPersonsVisibility(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	alma := f.user["Alma"]
	_, view := f.viewDir(t, f.tn, "Alma")
	found := func(q string) map[uuid.UUID]PersonOption {
		list, err := f.eng.SearchPersons(ctx, f.tn, alma, q, 50)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]PersonOption{}
		for _, p := range list {
			if !view.Sees(p.ID) {
				t.Fatalf("search %q: invisible person %s", q, p.Name)
			}
			out[p.ID] = p
		}
		return out
	}
	al := found("albrecht")
	axel, ok := al[f.person["Axel"]]
	if !ok { // Axel has no login
		t.Fatalf("person without login missing: %+v", al)
	}
	if axel.HasLogin || axel.Relation == "" || axel.BirthYear != 1995 {
		t.Fatalf("Axel row: %+v", axel)
	}
	if _, ok := al[f.person["Alma"]]; ok {
		t.Fatal("the viewer finds herself")
	}
	if _, ok := al[f.person["Arnold"]]; !ok {
		t.Fatal("Arnold (login) missing")
	}
	if got := found("Benno"); len(got) != 0 {
		t.Fatalf("invisible Benno found: %+v", got)
	}
	if got := found("brandl"); len(got) != 0 {
		t.Fatalf("invisible Brandl family found: %+v", got)
	}
	if got := found("arnd"); len(got) != 1 || got[f.person["Agathe"]].Name == "" { // maiden name
		t.Fatalf("maiden name search: %+v", got)
	}
	for i := 0; i < 10; i++ {
		list, err := f.eng.RandomPersons(ctx, f.tn, alma, 5, []uuid.UUID{f.person["Axel"]})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 5 {
			t.Fatalf("random: %d persons", len(list))
		}
		for _, p := range list {
			if !view.Sees(p.ID) || p.ID == f.person["Alma"] || p.ID == f.person["Axel"] {
				t.Fatalf("random: %s", p.Name)
			}
		}
	}

	company, err := store.CreateTenant(ctx, f.d.Sys, store.TenantInput{Name: "co-" + f.tn.Slug, Slug: "co-" + f.tn.Slug,
		Status: "invite"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, company.ID) })
	if _, err := f.eng.SearchPersons(ctx, company, alma, "al", 5); !errors.Is(err, ErrNotFamily) {
		t.Fatalf("company tenant: %v", err)
	}
}

// TestPersonOptionsCreateAndServe: own questions store picked wrong answers as family persons (incl. persons without
// login) visible to the creator; login ids, kind "user", invisible persons and the creator's own person are
// refused; the edit form round-trips the persons; serving resolves person options to names/photos and drops a
// question whose fixed person the player can't see.
func TestPersonOptionsCreateAndServe(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	alma := f.user["Alma"]
	dir, _ := f.viewDir(t, f.tn, "Alma")
	axel, arnold, benno := f.person["Axel"], f.person["Arnold"], f.person["Benno"]
	pick := func(ref uuid.UUID, kind string) Distractor { return Distractor{Mode: "pick", Ref: &ref, Kind: kind} }
	in := func(ds ...Distractor) CreateInput {
		return CreateInput{Category: "personal", Target: "person", Lang: "de", Text: "Wer mag am liebsten Lakritz?", Distractors: ds}
	}
	_, opts, err := buildOptions(dir, alma, in(pick(axel, ""), pick(arnold, ""), Distractor{Mode: "random"}), true, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.Option{{Kind: store.OptionSelf}, personOpt(axel), personOpt(arnold), randomOpt}
	for i := range want {
		if opts[i].Kind != want[i].Kind || (want[i].Ref != nil && (opts[i].Ref == nil || *opts[i].Ref != *want[i].Ref)) {
			t.Fatalf("options: %+v", opts)
		}
	}
	for name, ds := range map[string][]Distractor{
		"login id":       {pick(f.user["Arnold"], ""), {Mode: "random"}, {Mode: "random"}},
		"kind user":      {pick(arnold, store.OptionUser), {Mode: "random"}, {Mode: "random"}},
		"invisible":      {pick(benno, ""), {Mode: "random"}, {Mode: "random"}},
		"unknown":        {pick(uuid.New(), ""), {Mode: "random"}, {Mode: "random"}},
		"own person":     {pick(f.person["Alma"], ""), {Mode: "random"}, {Mode: "random"}},
		"duplicate pick": {pick(axel, ""), pick(axel, ""), {Mode: "random"}},
	} {
		_, _, err := buildOptions(dir, alma, in(ds...), true, false)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: %v, want a validation error", name, err)
		}
	}

	// edit form: persons resolved (legacy kind "user" with a login id comes back as the person)
	id := f.personalQuestion(t, "Alma", store.Option{Kind: store.OptionSelf}, personOpt(axel), userOpt(f.user["Arnold"]), randomOpt)
	_, eo, err := f.eng.GetOwnQuestion(ctx, f.tn.ID, alma, id)
	if err != nil {
		t.Fatal(err)
	}
	if eo[1].Kind != store.OptionPerson || *eo[1].Ref != axel || eo[1].Name != "Axel Albrecht" ||
		eo[2].Kind != store.OptionPerson || *eo[2].Ref != arnold || eo[2].Name != "Arnold Albrecht" {
		t.Fatalf("edit options: %+v", eo)
	}

	// serving to Alma: Arnold's question with Axel (no login) and Annegret as fixed wrong answers
	q := f.question(t, f.personalQuestion(t, "Arnold", store.Option{Kind: store.OptionSelf}, personOpt(axel),
		personOpt(f.person["Annegret"]), randomOpt))
	for i := 0; i < 5; i++ {
		inst, ok := f.eng.materializeFor(dir, q, alma, false, nil)
		if !ok {
			t.Fatal("not playable")
		}
		names := map[string]bool{}
		for _, o := range inst.Payload.Options {
			names[o.De] = true
			if o.Ref == nil {
				t.Fatalf("option without person: %+v", o)
			}
		}
		if !names["Axel Albrecht"] || !names["Annegret Albrecht"] || !names["Arnold Albrecht"] ||
			inst.Payload.Options[inst.CorrectIndex].De != "Arnold Albrecht" {
			t.Fatalf("served options: %+v", inst.Payload.Options)
		}
	}
	// a fixed person outside Alma's view → never served to her
	hidden := f.question(t, f.personalQuestion(t, "Arnold", store.Option{Kind: store.OptionSelf}, personOpt(benno), randomOpt, randomOpt))
	if _, ok := f.eng.materializeFor(dir, hidden, alma, false, nil); ok {
		t.Fatal("question with an invisible person served")
	}

	// family question: correct answer a person without login
	fq := f.question(t, f.familyQuestion(t, personOpt(axel), personOpt(arnold), randomOpt, randomOpt))
	inst, ok := f.eng.materializeFor(dir, fq, f.user["Arnold"], false, nil)
	if !ok {
		t.Fatal("family question not playable")
	}
	if c := inst.Payload.Options[inst.CorrectIndex]; c.Ref == nil || *c.Ref != axel || inst.Payload.Reveal == nil {
		t.Fatalf("family question: correct %+v", c)
	}
}

// TestConvertFamilyPersonOptions: legacy {kind: user} options become persons (login id → linked person, person ids
// kept); wrong answers of logins without a person become random, such a correct answer stays; idempotent.
func TestConvertFamilyPersonOptions(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	admin := f.user["admin"] // login without a person
	own := f.personalQuestion(t, "Arnold", store.Option{Kind: store.OptionSelf}, userOpt(f.user["Alma"]), userOpt(admin), randomOpt)
	fam := f.familyQuestion(t, userOpt(f.person["Axel"]), userOpt(f.user["Benno"]), randomOpt, randomOpt)
	stuck := f.familyQuestion(t, userOpt(admin), userOpt(f.user["Alma"]), randomOpt, randomOpt)
	done := f.personalQuestion(t, "Alma", store.Option{Kind: store.OptionSelf}, personOpt(f.person["Axel"]), randomOpt, randomOpt)

	var c PersonConversion
	f.in(t, func(tx pgx.Tx) error {
		var err error
		c, err = convertPersonOptions(ctx, tx)
		return err
	})
	if c.Questions != 3 || c.Options != 4 || c.Randomized != 1 || c.Unresolved != 1 {
		t.Fatalf("conversion: %+v", c)
	}
	check := func(id uuid.UUID, want ...store.Option) {
		t.Helper()
		got := f.question(t, id).Options
		for i, w := range want {
			g := got[i]
			if g.Kind != w.Kind || (w.Ref == nil) != (g.Ref == nil) || (w.Ref != nil && *w.Ref != *g.Ref) {
				t.Fatalf("option %d: %+v, want %+v (all %+v)", i, g, w, got)
			}
		}
	}
	check(own, store.Option{Kind: store.OptionSelf}, personOpt(f.person["Alma"]), randomOpt, randomOpt)
	check(fam, personOpt(f.person["Axel"]), personOpt(f.person["Benno"]), randomOpt, randomOpt)
	check(stuck, userOpt(admin), personOpt(f.person["Alma"]), randomOpt, randomOpt)
	check(done, store.Option{Kind: store.OptionSelf}, personOpt(f.person["Axel"]), randomOpt, randomOpt)

	f.in(t, func(tx pgx.Tx) error {
		var err error
		c, err = convertPersonOptions(ctx, tx)
		return err
	})
	if c.Questions != 0 || c.Options != 0 || c.Unresolved != 1 {
		t.Fatalf("second run: %+v", c)
	}
	check(stuck, userOpt(admin), personOpt(f.person["Alma"]), randomOpt, randomOpt)
}

// TestPurgeFamilyPersonOptions: purging a person turns their wrong-answer slots random and deactivates a family question
// whose correct answer they were; merging re-points the answers to the kept person (duplicates become random).
func TestPurgeFamilyPersonOptions(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	axel, arnold, annegret := f.person["Axel"], f.person["Arnold"], f.person["Annegret"]
	own := f.personalQuestion(t, "Arnold", store.Option{Kind: store.OptionSelf}, personOpt(axel), personOpt(annegret), randomOpt)
	fam := f.familyQuestion(t, personOpt(axel), personOpt(arnold), randomOpt, randomOpt)
	legacy := f.familyQuestion(t, personOpt(arnold), userOpt(axel), randomOpt, randomOpt)
	merge := f.familyQuestion(t, personOpt(annegret), personOpt(f.person["Anton"]), randomOpt, randomOpt)

	f.in(t, func(tx pgx.Tx) error { return store.PurgeFamilyPerson(ctx, tx, axel) })
	if q := f.question(t, own); q.Status != "active" || q.Options[1].Kind != store.OptionRandom || q.Options[1].Ref != nil ||
		q.Options[2].Ref == nil || *q.Options[2].Ref != annegret {
		t.Fatalf("own question after purge: %s %+v", q.Status, q.Options)
	}
	q := f.question(t, fam)
	if q.Status != "deactivated" || q.StatusReason == nil || *q.StatusReason != store.PersonOptionReason ||
		q.Options[0].Kind != store.OptionPerson || q.Options[0].Ref != nil {
		t.Fatalf("family question after purge: %s %+v", q.Status, q.Options)
	}
	dir, _ := f.viewDir(t, f.tn, "Alma")
	q.Status = "active" // even if reactivated: no random person as the correct answer
	if _, ok := f.eng.materializeFor(dir, q, f.user["Alma"], false, nil); ok {
		t.Fatal("family question without its correct person served")
	}
	if q := f.question(t, legacy); q.Status != "active" || q.Options[1].Kind != store.OptionRandom {
		t.Fatalf("legacy question after purge: %s %+v", q.Status, q.Options)
	}

	// merge Anton into Annegret (test only: re-pointing ignores kinship) → the duplicate answer becomes random
	into := annegret
	f.in(t, func(tx pgx.Tx) error {
		_, err := store.RewritePersonOptions(ctx, tx, f.person["Anton"], &into)
		return err
	})
	if q := f.question(t, merge); q.Status != "active" || *q.Options[0].Ref != annegret || q.Options[1].Kind != store.OptionRandom {
		t.Fatalf("merged question: %s %+v", q.Status, q.Options)
	}
}
