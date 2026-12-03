package game

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// companyTestDir: directory with locations, one person without photo/title and a duplicate short code.
func companyTestDir() ([]store.DirEntry, *Directory, uuid.UUID) {
	entries, player := testDirectory(20)
	locs := []string{"Hamburg", "Berlin", "München", "Köln"}
	for i := range entries {
		l := locs[i%len(locs)]
		entries[i].Location = &l
	}
	entries[9].PhotoKey, entries[9].Title = nil, nil
	dup := "paa@example.com" // same short code as entries[0] → neither has a unique short code
	entries[10].UPN = &dup
	return entries, NewDirectory(entries), player
}

func TestBuildCompanyAnswerTypes(t *testing.T) {
	entries, dir, _ := companyTestDir()
	tenant := uuid.New()
	img := func(n string) *string { s := tenant.String() + "/uploads/" + n + ".jpg"; return &s }
	person := func(i int) CompanyAnswer { id := entries[i].ID; return CompanyAnswer{Mode: "fixed", Ref: &id} }
	dept := func(i int) CompanyAnswer {
		id := *entries[i].DepartmentID
		return CompanyAnswer{Mode: "fixed", Ref: &id}
	}
	loc := func(l string) CompanyAnswer { return CompanyAnswer{Mode: "fixed", Location: l} }
	text := func(de string) CompanyAnswer { return CompanyAnswer{Mode: "fixed", De: de} }
	image := func(n, caption string) CompanyAnswer { return CompanyAnswer{Mode: "fixed", Media: img(n), De: caption} }
	rnd := CompanyAnswer{Mode: "random"}
	unknown := uuid.New()
	in := func(at string, correct int, a ...CompanyAnswer) CompanyInput {
		return CompanyInput{Lang: "de", Text: "Wer hat die Firma gegründet?", AnswerType: at, Answers: a, CorrectIndex: correct}
	}
	cases := []struct {
		name       string
		in         CompanyInput
		shortcodes bool
		code       string
		kind       string // kind at index 0
		target     string
	}{
		{"person_name", in(AnswerPersonName, 1, rnd, person(1), person(2), rnd), false, "", "user", "person"},
		{"person_photo", in(AnswerPersonPhoto, 0, person(1), rnd, rnd, rnd), false, "", "user", "person"},
		{"person_photo without photo", in(AnswerPersonPhoto, 0, person(9), rnd, rnd, rnd), false, "no_photo", "", ""},
		{"person_title", in(AnswerPersonTitle, 0, person(1), person(2), rnd, rnd), false, "", "user", "person"},
		{"person_title same title", in(AnswerPersonTitle, 0, person(1), person(7), rnd, rnd), false, "duplicate_option", "", ""}, // 1 and 7: "Engineer"
		{"person_title without title", in(AnswerPersonTitle, 0, person(9), rnd, rnd, rnd), false, "no_title", "", ""},
		{"person_code", in(AnswerPersonCode, 0, person(1), rnd, rnd, rnd), true, "", "user", "person"},
		{"person_code disabled", in(AnswerPersonCode, 0, person(1), rnd, rnd, rnd), false, "shortcodes_disabled", "", ""},
		{"person_code not unique", in(AnswerPersonCode, 0, person(10), rnd, rnd, rnd), true, "no_code", "", ""},
		{"unknown user", in(AnswerPersonName, 0, CompanyAnswer{Mode: "fixed", Ref: &unknown}, rnd, rnd, rnd), false, "unknown_user", "", ""},
		{"department", in(AnswerDepartment, 2, rnd, dept(1), dept(2), rnd), false, "", "department", "department"},
		{"department duplicate", in(AnswerDepartment, 0, dept(1), dept(6), rnd, rnd), false, "duplicate_option", "", ""}, // same department
		{"unknown department", in(AnswerDepartment, 0, CompanyAnswer{Mode: "fixed", Ref: &unknown}, rnd, rnd, rnd), false, "unknown_department", "", ""},
		{"location", in(AnswerLocation, 0, loc("Paris"), loc("Hamburg"), rnd, rnd), false, "", "location", "freetext"},
		{"location duplicate", in(AnswerLocation, 0, loc("Paris"), loc(" paris "), rnd, rnd), false, "duplicate_option", "", ""},
		{"location empty", in(AnswerLocation, 0, loc(" "), rnd, rnd, rnd), false, "answer_length", "", ""},
		{"image", in(AnswerImage, 3, image("a", "Logo A"), image("b", ""), image("c", ""), image("d", "")), false, "", "image", "freetext"},
		{"image random", in(AnswerImage, 0, image("a", ""), image("b", ""), image("c", ""), rnd), false, "random_not_allowed", "", ""},
		{"image foreign", in(AnswerImage, 0, CompanyAnswer{Mode: "fixed", Media: ptr(uuid.NewString() + "/uploads/x.jpg")},
			image("b", ""), image("c", ""), image("d", "")), false, "image", "", ""},
		{"image duplicate", in(AnswerImage, 0, image("a", ""), image("a", "x"), image("c", ""), image("d", "")), false, "duplicate_option", "", ""},
		{"text", in(AnswerText, 0, text("1990"), text("2001"), text("1985"), text("2010")), false, "", "text", "freetext"},
		{"text random", in(AnswerText, 0, text("1990"), text("2001"), text("1985"), rnd), false, "random_not_allowed", "", ""},
		{"correct random", in(AnswerPersonName, 0, rnd, person(1), rnd, rnd), false, "correct_must_be_fixed", "", ""},
		{"bad type", in("mixed", 0, text("a"), text("b"), text("c"), text("d")), false, "answer_type", "", ""},
		{"bad mode", in(AnswerText, 0, CompanyAnswer{Mode: "maybe", De: "a"}, text("b"), text("c"), text("d")), false, "answer_mode", "", ""},
	}
	for _, c := range cases {
		x := c.in
		target, at, opts, err := buildCompanyOptions(dir, tenant, c.shortcodes, &x)
		if c.code != "" {
			var ve ValidationError
			if !errors.As(err, &ve) || ve.Code != c.code {
				t.Errorf("%s: want %s, got %v", c.name, c.code, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if at != c.in.AnswerType || target != c.target || len(opts) != 4 || opts[0].Kind != c.kind {
			t.Errorf("%s: at=%s target=%s opts=%+v", c.name, at, target, opts)
		}
	}
	// image: correct answer at index 0 incl. caption in the source language
	x := cases[16].in
	_, _, opts, _ := buildCompanyOptions(dir, tenant, false, &x)
	if opts[0].Media != *img("d") || opts[3].Media != *img("c") || opts[1].De != "Logo A" {
		t.Errorf("image order/caption: %+v", opts)
	}
	// free text with translation from the editor
	tx := in(AnswerText, 0, CompanyAnswer{Mode: "fixed", De: "Ja", En: "Yes"}, text("Nein"), text("Vielleicht"), text("Nie"))
	_, _, opts, _ = buildCompanyOptions(dir, tenant, false, &tx)
	if opts[0].De != "Ja" || opts[0].En != "Yes" || opts[1].En != "" {
		t.Errorf("text translations: %+v", opts)
	}
	// legacy format without answerType: only free text → text, only people → person_name, mixed → mixed
	id := entries[1].ID
	for want, answers := range map[string][]CompanyAnswer{
		AnswerText:       {{Kind: "text", Text: "a"}, {Kind: "text", Text: "b"}, {Kind: "text", Text: "c"}, {Kind: "text", Text: "d"}},
		AnswerPersonName: {{Kind: "user", Ref: &id}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}},
		AnswerMixed:      {{Kind: "user", Ref: &id}, {Kind: "random"}, {Kind: "text", Text: "c"}, {Kind: "text", Text: "d"}},
	} {
		x := CompanyInput{Lang: "en", Text: "Who founded the company?", Answers: answers}
		if _, at, _, err := buildCompanyOptions(dir, tenant, false, &x); err != nil || at != want {
			t.Errorf("legacy %s: got %s %v", want, at, err)
		}
	}
}

func TestCompanyAnswerTypeLegacy(t *testing.T) {
	for target, want := range map[string]string{"freetext": AnswerText, "person": AnswerPersonName, "mixed": AnswerMixed} {
		if got := CompanyAnswerType(store.Question{Target: target}); got != want {
			t.Errorf("%s: %s", target, got)
		}
	}
	at := AnswerLocation
	if got := CompanyAnswerType(store.Question{Target: "freetext", AnswerType: &at}); got != AnswerLocation {
		t.Errorf("column wins: %s", got)
	}
}

func TestCompanyMaterializeTypes(t *testing.T) {
	entries, dir, player := companyTestDir()
	e := &Engine{}
	ref := func(i int) *uuid.UUID { id := entries[i].ID; return &id }
	deptRef := func(i int) *uuid.UUID { id := *entries[i].DepartmentID; return &id }
	q := func(at string, opts ...store.Option) store.Question {
		return store.Question{ID: uuid.New(), Category: CategoryCompany, TextDe: ptr("Frage?"), AnswerType: &at, Options: opts}
	}
	rnd := store.Option{Kind: "random"}
	play := func(name string, x store.Question, shortcodes bool) *store.NewInstance {
		t.Helper()
		inst, ok := e.materialize(dir, x, player, shortcodes)
		if !ok {
			t.Fatalf("%s: not playable", name)
		}
		seen := map[string]bool{}
		for _, o := range inst.Payload.Options {
			k := strings.ToLower(o.De) + "|" + o.Image
			if seen[k] {
				t.Fatalf("%s: duplicate option %+v", name, inst.Payload.Options)
			}
			seen[k] = true
		}
		return inst
	}
	for range 40 {
		// profile photo: photos only, no names, photo tiles; person without photo never as random person
		inst := play("photo", q(AnswerPersonPhoto, store.Option{Kind: "user", Ref: ref(3)}, rnd, rnd, rnd), false)
		if !inst.Payload.PhotoOnly || inst.Payload.Reveal == nil || *inst.Payload.Reveal.UserID != entries[3].ID {
			t.Fatalf("photo payload: %+v", inst.Payload)
		}
		for _, o := range inst.Payload.Options {
			if o.De != "" || o.En != "" || o.Image == "" || *o.Ref == player || *o.Ref == entries[9].ID {
				t.Fatalf("photo options must carry only photos: %+v", o)
			}
		}
		if inst.Payload.Options[inst.CorrectIndex].Image != *entries[3].PhotoKey {
			t.Fatal("photo: wrong correct option")
		}

		// title: titles only (6 distinct in the directory), no name, no person behind it
		inst = play("title", q(AnswerPersonTitle, store.Option{Kind: "user", Ref: ref(1)}, rnd, store.Option{Kind: "user", Ref: ref(7)}, rnd), false)
		for _, o := range inst.Payload.Options {
			if o.Image != "" || o.Ref != nil || strings.HasPrefix(o.De, "Person") {
				t.Fatalf("title options must not leak the person: %+v", o)
			}
		}
		if inst.Payload.Options[inst.CorrectIndex].De != *entries[1].Title || inst.Payload.PhotoOnly {
			t.Fatalf("title correct: %+v", inst.Payload.Options)
		}

		// short code: only unique short codes (entries[0]/[10] share "PAA")
		inst = play("code", q(AnswerPersonCode, store.Option{Kind: "user", Ref: ref(2)}, rnd, rnd, rnd), true)
		for _, o := range inst.Payload.Options {
			if o.De == "PAA" || o.De == "" || o.Image != "" {
				t.Fatalf("code options: %+v", inst.Payload.Options)
			}
		}
		if inst.Payload.Options[inst.CorrectIndex].De != entries[2].Code {
			t.Fatal("code: wrong correct option")
		}

		// department: correct one fixed, rest random from other departments; fixed distractor = correct → replaced
		inst = play("department", q(AnswerDepartment, store.Option{Kind: "department", Ref: deptRef(1)}, store.Option{Kind: "department", Ref: deptRef(6)}, rnd, rnd), false)
		if inst.Payload.Options[inst.CorrectIndex].De != *entries[1].Department || inst.Payload.Reveal != nil {
			t.Fatalf("department: %+v", inst.Payload)
		}

		// location: free input as correct answer, random ones from the directory
		inst = play("location", q(AnswerLocation, store.Option{Kind: "location", De: "Paris", En: "Paris"}, store.Option{Kind: "location", De: "hamburg"}, rnd, rnd), false)
		if inst.Payload.Options[inst.CorrectIndex].De != "Paris" {
			t.Fatal("location: wrong correct option")
		}

		// image: tiles with caption (fallback to the source language)
		inst = play("image", q(AnswerImage, store.Option{Kind: "image", Media: "t/uploads/a.jpg", De: "Logo"}, store.Option{Kind: "image", Media: "t/uploads/b.jpg"},
			store.Option{Kind: "image", Media: "t/uploads/c.jpg"}, store.Option{Kind: "image", Media: "t/uploads/d.jpg"}), false)
		if c := inst.Payload.Options[inst.CorrectIndex]; c.Image != "t/uploads/a.jpg" || c.En != "Logo" || !inst.Payload.PhotoOnly {
			t.Fatalf("image: %+v", inst.Payload)
		}

		// name: name + photo, player never included
		inst = play("name", q(AnswerPersonName, store.Option{Kind: "user", Ref: ref(4)}, rnd, rnd, rnd), false)
		for _, o := range inst.Payload.Options {
			if o.De == "" || *o.Ref == player {
				t.Fatalf("name options: %+v", o)
			}
		}
	}

	// not playable: short codes disabled for tenant, correct person lacks attribute, unknown department, pool too small
	if _, ok := e.materialize(dir, q(AnswerPersonCode, store.Option{Kind: "user", Ref: ref(2)}, rnd, rnd, rnd), player, false); ok {
		t.Error("person_code must not play with shortcodes disabled")
	}
	if _, ok := e.materialize(dir, q(AnswerPersonPhoto, store.Option{Kind: "user", Ref: ref(9)}, rnd, rnd, rnd), player, false); ok {
		t.Error("correct person without photo must not play")
	}
	gone := uuid.New()
	if _, ok := e.materialize(dir, q(AnswerDepartment, store.Option{Kind: "department", Ref: &gone}, rnd, rnd, rnd), player, false); ok {
		t.Error("unknown department must not play")
	}
	if _, ok := e.materialize(dir, q(AnswerLocation, store.Option{Kind: "location", De: "Paris"}, rnd, rnd, rnd, rnd), player, false); ok {
		t.Error("5 options must not play")
	}
	small := NewDirectory(entries[:3]) // 3 people, 3 locations → only two other locations for three random slots
	if _, ok := e.materialize(small, q(AnswerLocation, store.Option{Kind: "location", De: "Paris"}, rnd, rnd, rnd), uuid.Nil, false); !ok {
		t.Error("3 other locations exist: must play")
	}
	if _, ok := e.materialize(small, q(AnswerLocation, store.Option{Kind: "location", De: "Hamburg"}, rnd, rnd, rnd), uuid.Nil, false); ok {
		t.Error("only 2 other locations: must not play")
	}
}
