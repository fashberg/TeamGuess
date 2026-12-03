package game

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// Family questions (company questions in family tenants): answers are family persons (incl. persons without login),
// person_title shows the profession, location the residence; departments and short codes are refused.
func TestFamilyCompanyQuestionOptions(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	tid := uuid.New()
	ref := func(name string) *uuid.UUID { id := f.id(name); return &id }
	in := func(at string, answers ...CompanyAnswer) *CompanyInput {
		return &CompanyInput{Lang: "de", Text: "Wer kocht am besten in der Familie?", AnswerType: at, Answers: answers}
	}
	random := CompanyAnswer{Mode: "random"}
	code := func(err error) string {
		var ve ValidationError
		if errors.As(err, &ve) {
			return ve.Code
		}
		return ""
	}

	// person answers by family person id – monika and finn have no login
	target, at, opts, err := buildCompanyOptions(d, tid, false, in(AnswerPersonName,
		CompanyAnswer{Mode: "fixed", Ref: ref("monika")}, CompanyAnswer{Mode: "fixed", Ref: ref("finn")}, random, random))
	if err != nil || target != "person" || at != AnswerPersonName || *opts[0].Ref != f.id("monika") || *opts[1].Ref != f.id("finn") {
		t.Fatalf("person_name: %v %s %s %+v", err, target, at, opts)
	}
	if opts[0].Kind != "person" || opts[1].Kind != "person" {
		t.Fatalf("family person answers stored as kind %q/%q", opts[0].Kind, opts[1].Kind)
	}
	// login ids are refused in family tenants (persons only, person_options.go)
	uid := f.users["thomas"]
	if _, _, _, err := buildCompanyOptions(d, tid, false, in(AnswerPersonName,
		CompanyAnswer{Mode: "fixed", Ref: &uid}, random, random, random)); code(err) != "unknown_user" {
		t.Fatalf("user id: %v", err)
	}
	// pets are no people answers
	if _, _, _, err := buildCompanyOptions(d, tid, false, in(AnswerPersonName,
		CompanyAnswer{Mode: "fixed", Ref: ref("bello")}, random, random, random)); code(err) != "unknown_user" {
		t.Fatalf("pet as person answer: %v", err)
	}
	// no departments, no short codes
	for _, bad := range []string{AnswerDepartment, AnswerPersonCode} {
		if _, _, _, err := buildCompanyOptions(d, tid, true, in(bad, CompanyAnswer{Mode: "fixed", Ref: ref("monika")}, random, random, random)); code(err) != "answer_type" {
			t.Fatalf("%s in a family tenant: %v", bad, err)
		}
	}
	// person_title = profession; finn has none
	if _, _, _, err := buildCompanyOptions(d, tid, false, in(AnswerPersonTitle,
		CompanyAnswer{Mode: "fixed", Ref: ref("monika")}, random, random, random)); err != nil {
		t.Fatalf("profession: %v", err)
	}
	if _, _, _, err := buildCompanyOptions(d, tid, false, in(AnswerPersonTitle,
		CompanyAnswer{Mode: "fixed", Ref: ref("finn")}, random, random, random)); code(err) != "no_title" {
		t.Fatalf("person without profession: %v", err)
	}

	player := f.users["sabine"]
	// serving: person answers never contain the player's own person; reveal = the family person
	q := store.Question{Category: CategoryCompany, AnswerType: ptrStr(AnswerPersonName), Target: "person", Options: opts}
	q.Options = []store.Option{{Kind: "user", Ref: ref("monika")}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}
	for i := 0; i < 30; i++ {
		po, rv, _, ok := companyOptions(d, q, player, false, nil)
		if !ok || rv == nil || rv.PersonID == nil || *rv.PersonID != f.id("monika") {
			t.Fatalf("serve person question: ok=%v reveal=%+v", ok, rv)
		}
		for _, o := range po {
			if o.Ref == nil || *o.Ref == f.id("sabine") || d.fp(*o.Ref) == nil || d.fp(*o.Ref).p.IsPet() {
				t.Fatalf("bad person option %+v", o)
			}
		}
	}
	// the player themselves as the correct answer → not playable for them
	self := store.Question{Category: CategoryCompany, AnswerType: ptrStr(AnswerPersonName), Target: "person",
		Options: []store.Option{{Kind: "user", Ref: ref("sabine")}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}}
	if _, _, _, ok := companyOptions(d, self, player, false, nil); ok {
		t.Fatal("question about the player must not be served to them")
	}
	// professions: four distinct public professions
	tq := store.Question{Category: CategoryCompany, AnswerType: ptrStr(AnswerPersonTitle), Target: "person",
		Options: []store.Option{{Kind: "user", Ref: ref("monika")}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}}
	po, _, _, ok := companyOptions(d, tq, player, false, nil)
	if !ok || po[0].De != "Buchhalterin" {
		t.Fatalf("profession question: %v %+v", ok, po)
	}
	seen := map[string]bool{}
	for _, o := range po {
		if o.De == "" || seen[strings.ToLower(o.De)] {
			t.Fatalf("professions must be distinct and non-empty: %+v", po)
		}
		seen[strings.ToLower(o.De)] = true
	}
	// residences: random ones from the family's public residences
	lq := store.Question{Category: CategoryCompany, AnswerType: ptrStr(AnswerLocation), Target: "freetext",
		Options: []store.Option{{Kind: "location", De: "Kassel", En: "Kassel"}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}}
	po, _, _, ok = companyOptions(d, lq, player, false, nil)
	if !ok {
		t.Fatal("residence question not playable")
	}
	for _, o := range po[1:] {
		found := false
		for _, r := range d.fam.residences {
			found = found || r == o.De
		}
		if !found || o.De == "Kassel" {
			t.Fatalf("random residence %q not from the family pool", o.De)
		}
	}
	// stored department questions (e.g. legacy data) are not served in family tenants
	dq := store.Question{Category: CategoryCompany, AnswerType: ptrStr(AnswerDepartment), Target: "department",
		Options: []store.Option{{Kind: "department", Ref: ref("monika")}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}}
	if _, _, _, ok := companyOptions(d, dq, player, false, nil); ok {
		t.Fatal("department question served in a family tenant")
	}
}

// Own personal questions in family tenants: only the person target (no departments).
func TestFamilyPersonalQuestionRefusesDepartmentTarget(t *testing.T) {
	f := newFamFix()
	d := f.dir()
	random := Distractor{Mode: "random"}
	in := CreateInput{Category: "personal", Target: "department", Lang: "de", Text: "In welcher Abteilung arbeite ich?",
		Distractors: []Distractor{random, random, random}}
	_, _, err := buildOptions(d, f.users["sabine"], in, true, false)
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Code != "target" {
		t.Fatalf("department target in a family tenant: %v", err)
	}
	in.Target = "person"
	if target, opts, err := buildOptions(d, f.users["sabine"], in, true, false); err != nil || target != "person" || len(opts) != 4 {
		t.Fatalf("person target: %v %s %d", err, target, len(opts))
	}
}

func ptrStr(s string) *string { return &s }
