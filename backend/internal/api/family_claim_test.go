package api

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

func TestClaimScore(t *testing.T) {
	p := func(given, middle, surname, maiden string) *family.Person {
		return &family.Person{Kind: family.KindPerson, GivenName: given, MiddleName: middle, Surname: surname, MaidenName: maiden}
	}
	cases := []struct {
		given, surname string
		p              *family.Person
		want           int
	}{
		{"anja", "BRANDT", p("Anja", "", "Brandt", ""), 3},
		{"Anja", "Mueller", p("Anja", "", "Müller", ""), 3},
		{"Anja", "Muller", p("Anja", "", "Müller", ""), 3},
		{"Jürgen", "Weiß", p("Juergen", "", "Weiss", ""), 3},
		{"René", "Brandt", p("Rene", "", "Brandt", ""), 3},
		{"Anna Maria", "Berg", p("Anna", "Maria", "Berg", ""), 3},
		{"Anna Maria", "Berg", p("Anna", "", "Berg", ""), 3},
		{"Sabine", "Hoffmann", p("Sabine", "", "Weber", "Hoffmann"), 3}, // maiden name
		{"Anja", "Meyer", p("Anja", "", "Meier", ""), 2},
		{"Stephan", "Brandt", p("Stefan", "", "Brandt", ""), 2},
		{"Anja", "Müller", p("Anja", "", "Müller-Lüdenscheidt", ""), 2},
		{"Anja", "Linke", p("Anja", "", "Linde", ""), 0},
		{"Michaela", "Brandt", p("Michael", "", "Brandt", ""), 0},
		{"Anja", "Brandt", p("Monika", "", "Hoffmann", ""), 0},
		{"Anja", "", p("Anja", "", "Brandt", ""), 0},
	}
	for _, c := range cases {
		if got := claimScore(c.given, c.surname, c.p); got != c.want {
			t.Errorf("claimScore(%q, %q, %s %s/%s) = %d, want %d", c.given, c.surname, c.p.GivenName, c.p.Surname, c.p.MaidenName, got, c.want)
		}
	}
}

// famInsert inserts a person directly (like an import: source xlsx, created_by NULL).
func (e *manualEnv) famInsert(tn store.Tenant, p store.FamilyPerson) uuid.UUID {
	e.t.Helper()
	if p.Kind == "" {
		p.Kind = family.KindPerson
	}
	if p.Gender == "" {
		p.Gender = family.GenderNeutral
	}
	if p.Source == "" {
		p.Source = store.FamilySourceXLSX
	}
	var id uuid.UUID
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		row, err := store.InsertFamilyPerson(context.Background(), tx, tn.ID, p)
		id = row.ID
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestFamilyClaimCandidatesAndMerge(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	d := func(s string) *time.Time { v, _ := time.Parse("2006-01-02", s); return &v }

	unusedLogin := e.user(tn, "anja.import@fam.test", store.RolePlayer) // created by an import, never logged in
	usedLogin := e.user(tn, "anja.real@fam.test", store.RolePlayer)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET first_login_at=now() WHERE id=$1`, usedLogin); err != nil {
		t.Fatal(err)
	}
	martin := e.famInsert(tn, store.FamilyPerson{GivenName: "Martin", Surname: "Brandt", Gender: "m", Birth: family.PDateOf(d("1950-02-01"))})
	anja := e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brandt", Gender: "f", Birth: family.PDateOf(d("1986-07-22")),
		Residence: "Göttingen", PrivateFields: []string{family.FieldResidence}})
	anjaUnused := e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brandtt", UserID: &unusedLogin})
	anjaUsed := e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brand", UserID: &usedLogin})
	e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brandt", Death: family.PDateOf(d("2001-01-01")), Birth: family.PDateOf(d("1920-01-01"))})
	e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brandt", Kind: family.KindPet, Species: "Katze"})
	e.famInsert(tn, store.FamilyPerson{GivenName: "Anja", Surname: "Brant", Excluded: true})
	muller := e.famInsert(tn, store.FamilyPerson{GivenName: "Jörg", Surname: "Müller"})
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		_, err := store.InsertFamilyRelation(ctx, tx, tn.ID, store.FamilyRelation{Kind: family.RelParent, AID: martin, BID: anja})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	_, c := e.famPlayer(tn, "anja@fam.test")
	ids := func(r mtResp) []string {
		var out []string
		for _, x := range r.body["candidates"].([]any) {
			out = append(out, x.(map[string]any)["id"].(string))
		}
		return out
	}
	r := e.do("GET", "/api/family/claim-candidates?given=anja&surname=BRANDT", nil, c)
	if r.code != 200 {
		t.Fatalf("candidates: %d %v", r.code, r.body)
	}
	got := ids(r)
	// exact match first, then the person with the unused login; never the used login, deceased, pet, excluded
	if len(got) != 2 || got[0] != anja.String() || got[1] != anjaUnused.String() {
		t.Fatalf("candidates = %v (anja %s, unused %s, used %s)", got, anja, anjaUnused, anjaUsed)
	}
	first := r.body["candidates"].([]any)[0].(map[string]any)
	if first["hint"] != "Tochter von Martin Brandt" || first["birthYear"].(float64) != 1986 || first["residence"] != "" || first["hasLogin"] != false {
		t.Errorf("candidate json: %v", first)
	}
	second := r.body["candidates"].([]any)[1].(map[string]any)
	if second["hasLogin"] != true {
		t.Errorf("unused login candidate: %v", second)
	}
	r = e.do("GET", "/api/family/claim-candidates?given=Anja&surname=Brandt&lang=en", nil, c)
	if h := r.body["candidates"].([]any)[0].(map[string]any)["hint"]; h != "Daughter of Martin Brandt" {
		t.Errorf("hint en: %v", h)
	}
	if r := e.do("GET", "/api/family/claim-candidates?given=JOERG&surname=mueller", nil, c); len(ids(r)) != 1 || ids(r)[0] != muller.String() {
		t.Errorf("umlauts: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/claim-candidates?given=Anja&surname=", nil, c); r.code != 200 || len(ids(r)) != 0 {
		t.Errorf("no surname: %d %v", r.code, r.body)
	}
	// a used login can't be claimed
	if r := e.do("POST", "/api/family/persons/"+anjaUsed.String()+"/claim", nil, c); r.code != 409 || r.body["error"] != "already_claimed" {
		t.Errorf("claim used login: %d %v", r.code, r.body)
	}

	// claim merging the unused login: the person is relinked, the unused account is gone
	me, c := e.famPlayer(tn, "anja2@fam.test")
	r = e.do("POST", "/api/family/persons/"+anjaUnused.String()+"/claim", nil, c)
	if r.code != 200 || r.body["merged"] != true || famID(t, r, "person") != anjaUnused.String() {
		t.Fatalf("claim unused: %d %v", r.code, r.body)
	}
	var n int
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT count(*) FROM users WHERE id=$1`, unusedLogin).Scan(&n)
	if n != 0 {
		t.Errorf("unused login still exists")
	}
	var linked *uuid.UUID
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT user_id FROM family_persons WHERE id=$1`, anjaUnused).Scan(&linked)
	if linked == nil || *linked != me {
		t.Errorf("person linked to %v, want %v", linked, me)
	}
	if r := e.do("GET", "/api/me", nil, c); r.body["family"].(map[string]any)["personId"] != anjaUnused.String() {
		t.Errorf("/me after merge: %v", r.body["family"])
	}
	// a claimed (imported, not self-created) person is "real": no further lookups/claims
	if r := e.do("GET", "/api/family/claim-candidates?given=Anja&surname=Brandt", nil, c); r.code != 409 || r.body["error"] != "already_linked" {
		t.Errorf("lookup after claim: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+anja.String()+"/claim", nil, c); r.code != 409 || r.body["error"] != "already_linked" {
		t.Errorf("second claim: %d %v", r.code, r.body)
	}

	// caller created an empty self-record moments ago: it is replaced by the claimed person
	me3, c3 := e.famPlayer(tn, "anja3@fam.test")
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anja", "surname": "Brandt", "gender": "f"}, c3)
	if r.code != 201 { // no birth date → no hard duplicate
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	self := famID(t, r, "person")
	if r := e.do("GET", "/api/family/claim-candidates?given=Anja&surname=Brandt", nil, c3); r.code != 200 || len(ids(r)) != 1 || ids(r)[0] != anja.String() {
		t.Errorf("candidates with empty self (own person excluded): %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/family/persons/"+anja.String()+"/claim", nil, c3)
	if r.code != 200 || r.body["merged"] != false {
		t.Fatalf("claim with empty self: %d %v", r.code, r.body)
	}
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT count(*) FROM family_persons WHERE id=$1::uuid`, self).Scan(&n)
	if n != 0 {
		t.Errorf("empty self-record not deleted")
	}
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT user_id FROM family_persons WHERE id=$1`, anja).Scan(&linked)
	if linked == nil || *linked != me3 {
		t.Errorf("anja linked to %v, want %v", linked, me3)
	}

	// rate limit: 30 lookups per hour
	_, c4 := e.famPlayer(tn, "anja4@fam.test")
	code := 0
	for i := 0; i <= claimCandidatesPerHour; i++ {
		code = e.do("GET", "/api/family/claim-candidates?given=X&surname=Yz", nil, c4).code
	}
	if code != 429 {
		t.Errorf("rate limit: last code %d", code)
	}
}
