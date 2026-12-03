package api

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// familyTenant: family edition tenant (manual, invite).
func (e *manualEnv) familyTenant(plan string, demo bool) store.Tenant {
	e.t.Helper()
	slug := "fam-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Familie " + slug, Slug: slug,
		Status: store.TenantInvite, Edition: store.EditionFamily, Plan: plan,
		Settings: store.TenantSettings{AuthMode: store.AuthManual, Demo: demo}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

func (e *manualEnv) famPlayer(tn store.Tenant, email string) (uuid.UUID, *http.Cookie) {
	e.t.Helper()
	id := e.user(tn, email, store.RolePlayer)
	return id, e.sessionFor(tn, id, store.RolePlayer).cookies[0]
}

func famID(t *testing.T, r mtResp, key string) string {
	t.Helper()
	m, ok := r.body[key].(map[string]any)
	if !ok {
		t.Fatalf("no %s in %d %v", key, r.code, r.body)
	}
	return m["id"].(string)
}

func TestFamilyEditionRules(t *testing.T) {
	e := newManualEnv(t)
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-fam@x.test", store.RoleSuperAdmin)
	sess := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
	slug := "fe-" + uuid.NewString()[:8]
	cleanup := func(id string) {
		t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, id) })
	}
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": slug, "slug": slug}, sess...); r.code != 400 || r.body["error"] != "edition_required" {
		t.Errorf("edition required: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": slug, "slug": slug, "edition": "family", "status": "active"}, sess...); r.code != 400 || r.body["error"] != "invalid_status_for_edition" {
		t.Errorf("family active: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": slug, "slug": slug, "edition": "family", "settings": map[string]any{"authMode": "entra"}}, sess...); r.code != 400 || r.body["error"] != "edition_requires_manual" {
		t.Errorf("family entra: %d %v", r.code, r.body)
	}
	r := e.do("POST", "/api/admin/tenants", map[string]any{"name": slug, "slug": slug, "edition": "family", "emailDomains": []string{"x.de"}}, sess...)
	if r.code != 201 {
		t.Fatalf("create family: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	cleanup(id)
	st, _ := r.body["settings"].(map[string]any)
	if r.body["edition"] != "family" || r.body["status"] != "invite" || st["authMode"] != "manual" || len(r.body["emailDomains"].([]any)) != 0 {
		t.Errorf("family defaults: %v", r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug, "edition": "company", "status": "invite"}, sess...); r.code != 400 || r.body["error"] != "edition_immutable" {
		t.Errorf("edition immutable: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug + " neu", "status": "active"}, sess...); r.code != 400 || r.body["error"] != "invalid_status_for_edition" {
		t.Errorf("update to active: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug + " neu", "status": "inactive"}, sess...); r.code != 200 || r.body["edition"] != "family" {
		t.Errorf("update family: %d %v", r.code, r.body)
	}
	// company tenants: family endpoints are refused
	_, c := e.famPlayer(host, "p-fam@x.test")
	if r := e.do("GET", "/api/family/persons", nil, c); r.code != 403 || r.body["error"] != "edition" {
		t.Errorf("company tenant family api: %d %v", r.code, r.body)
	}
	// plans: family free = 100 objects, company free = 50
	fam := store.Tenant{Plan: plans.Free, Edition: store.EditionFamily}
	if l := plans.Effective(fam).Objects; l == nil || *l != 100 {
		t.Errorf("family free objects: %v", l)
	}
	if l := plans.Effective(store.Tenant{Plan: plans.Free}).Objects; l == nil || *l != 50 {
		t.Errorf("company free objects: %v", l)
	}
}

func TestFamilyPersonsRelationsPoints(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	me, c := e.famPlayer(tn, "anna@fam.test")
	other, c2 := e.famPlayer(tn, "bob@fam.test")
	_ = other

	r := e.do("GET", "/api/me", nil, c)
	if r.code != 200 || r.body["tenant"].(map[string]any)["edition"] != "family" {
		t.Fatalf("/me edition: %d %v", r.code, r.body["tenant"])
	}
	if fam, _ := r.body["family"].(map[string]any); fam == nil || fam["personId"] != nil || r.body["profileComplete"] != false {
		t.Errorf("/me family before self: %v %v", r.body["family"], r.body["profileComplete"])
	}
	if r := e.do("GET", "/api/family/todos", nil, c); r.code != 200 || r.body["items"].([]any)[0].(map[string]any)["kind"] != "link_self" {
		t.Errorf("todos link_self: %d %v", r.code, r.body)
	}
	// own person
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Berg", "gender": "f", "birthDate": "1980-04-22"}, c)
	if r.code != 201 || r.body["points"].(float64) != 0 || r.body["reason"] != "self" {
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	annaID := famID(t, r, "person")
	if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "X"}, c); r.code != 409 {
		t.Errorf("second self: %d", r.code)
	}
	r = e.do("GET", "/api/me", nil, c)
	if fam := r.body["family"].(map[string]any); fam["personId"] != annaID || r.body["profileComplete"] != true {
		t.Errorf("/me after self: %v %v", fam, r.body["profileComplete"])
	}
	// a person without relation is refused for players
	if r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Lose"}, c); r.code != 409 || r.body["error"] != "relation_required" {
		t.Errorf("relation required: %d %v", r.code, r.body)
	}
	// mother: +100 person +50 relation
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Monika", "surname": "Berg", "birthDate": "1955-03-14",
		"relation": map[string]any{"kind": "mother", "otherId": annaID}}, c)
	if r.code != 201 || r.body["points"].(float64) != 150 {
		t.Fatalf("mother: %d %v", r.code, r.body)
	}
	monika := famID(t, r, "person")
	if p := r.body["person"].(map[string]any); p["gender"] != "f" {
		t.Errorf("gender preset from relation: %v", p["gender"])
	}
	if n := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1`, me); n != 150 {
		t.Errorf("ledger: %d", n)
	}
	if n := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, me); n != 150 {
		t.Errorf("stats points: %d", n)
	}
	// father via relation endpoint +50 needs a person: create father with relation "father" of Anna
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Klaus", "surname": "Berg", "gender": "m", "birthDate": "1953-10-02",
		"relation": map[string]any{"kind": "father", "otherId": annaID}}, c)
	if r.code != 201 {
		t.Fatalf("father: %d %v", r.code, r.body)
	}
	klaus := famID(t, r, "person")
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "married", "personId": monika, "otherId": klaus, "civilDate": "1978-05-12"}, c)
	if r.code != 201 || r.body["points"].(float64) != 50 {
		t.Fatalf("married: %d %v", r.code, r.body)
	}
	if rel := r.body["relation"].(map[string]any); rel["civilDate"] != "1978-05-12" || rel["married"] != true {
		t.Errorf("relation json: %v", rel)
	}
	// brother: attached to both stored parents → full brother
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Tom", "surname": "Berg", "birthDate": "1983-02-03",
		"relation": map[string]any{"kind": "brother", "otherId": annaID}}, c)
	if r.code != 201 || len(r.body["relations"].([]any)) != 2 {
		t.Fatalf("brother: %d %v", r.code, r.body)
	}
	tom := famID(t, r, "person")
	r = e.do("GET", "/api/family/persons/"+annaID+"/kinship/"+tom, nil, c)
	if r.body["label"] != "Bruder" || r.body["labelEn"] != "brother" {
		t.Errorf("kinship brother: %v", r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+tom, nil, c); r.code != 200 || r.body["person"].(map[string]any)["kinship"].(map[string]any)["label"] != "dein Bruder" {
		t.Errorf("person kinship: %d %v", r.code, r.body["person"])
	} else if rel := r.body["relatives"].(map[string]any); len(rel["parents"].([]any)) != 2 || len(rel["siblings"].([]any)) != 1 {
		t.Errorf("relatives: %v", rel)
	}
	// validation errors
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "parent", "personId": annaID, "otherId": monika}, c); r.code != 409 || r.body["error"] != "cycle" {
		t.Errorf("cycle: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "sister", "personId": annaID, "otherId": tom}, c); r.code != 409 || r.body["error"] != "use_parents" {
		t.Errorf("use_parents: %d %v", r.code, r.body)
	}
	// pet: +100 incl. owner edge +50; pets take no kinship relations
	r = e.do("POST", "/api/family/persons", map[string]any{"kind": "pet", "givenName": "Bello", "species": "Hund",
		"relation": map[string]any{"kind": "pet", "otherId": annaID}}, c)
	if r.code != 201 || r.body["points"].(float64) != 150 {
		t.Fatalf("pet: %d %v", r.code, r.body)
	}
	bello := famID(t, r, "person")
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "godchild", "personId": bello, "otherId": annaID}, c); r.code != 409 || r.body["error"] != "pet_relation" {
		t.Errorf("pet relation: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+annaID+"/kinship/"+bello, nil, c); r.body["label"] != "Haustier (Hund)" {
		t.Errorf("pet label: %v", r.body)
	}
	// delete + re-add the same fact: never paid twice
	if r := e.do("DELETE", "/api/family/persons/"+tom, nil, c); r.code != 200 {
		t.Fatalf("delete own contribution: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Tom", "surname": "Berg", "birthDate": "1983-02-03",
		"relation": map[string]any{"kind": "brother", "otherId": annaID}}, c)
	if r.code != 201 || r.body["points"].(float64) != 0 || r.body["reason"] != "already_rewarded" {
		t.Errorf("re-add: %d %v", r.code, r.body)
	}
	// another player: no edit of persons with login, sees unconfirmed fact? (relation touches Anna, created by Anna → confirmed)
	if r := e.do("PUT", "/api/family/persons/"+annaID, map[string]any{"residence": "Kassel"}, c2); r.code != 403 {
		t.Errorf("edit other login person: %d", r.code)
	}
	// persons without login: only within 4 kinship steps (or entered by oneself) – the other player isn't related
	if r := e.do("PUT", "/api/family/persons/"+monika, map[string]any{"residence": "Kassel"}, c2); r.code != 403 {
		t.Errorf("edit unrelated person without login: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/family/persons/"+monika, map[string]any{"residence": "Kassel"}, c); r.code != 200 {
		t.Errorf("edit own mother: %d %v", r.code, r.body)
	}
	// duplicates
	if r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "monika", "surname": "berg", "birthDate": "1955-03-14",
		"relation": map[string]any{"kind": "mother", "otherId": tom}}, c2); r.code != 409 || r.body["error"] != "duplicate_person" {
		t.Errorf("duplicate: %d %v", r.code, r.body)
	}
	// privacy: private birth date is hidden from others
	if r := e.do("PUT", "/api/family/persons/"+annaID, map[string]any{"privateFields": []string{"birth_date"}}, c); r.code != 200 {
		t.Fatalf("private: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+annaID, nil, c2); r.body["person"].(map[string]any)["birthDate"] != nil {
		t.Errorf("private birth date visible: %v", r.body["person"])
	}
	if r := e.do("GET", "/api/family/persons/"+annaID, nil, c); r.body["person"].(map[string]any)["birthDate"] != "1980-04-22" {
		t.Errorf("own private birth date hidden: %v", r.body["person"])
	}
	// list rows
	r = e.do("GET", "/api/family/persons", nil, c2)
	if r.code != 200 || len(r.body["persons"].([]any)) != 5 {
		t.Errorf("list: %d %v", r.code, r.body)
	}
	// unconfirmed fact for Anna from Bob, dispute
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Berg", "gender": "m"}, c2)
	bob := famID(t, r, "person")
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "godfather", "personId": bob, "otherId": annaID}, c2)
	if r.code != 201 {
		t.Fatalf("bob godfather: %d %v", r.code, r.body)
	}
	relID := famID(t, r, "relation")
	r = e.do("GET", "/api/family/todos", nil, c)
	found := false
	for _, it := range r.body["items"].([]any) {
		found = found || it.(map[string]any)["kind"] == "unconfirmed_fact"
	}
	if !found {
		t.Errorf("unconfirmed fact missing: %v", r.body)
	}
	if r := e.do("POST", "/api/family/relations/"+relID+"/dispute", nil, c); r.code != 200 {
		t.Errorf("dispute: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/relations/"+relID+"/dispute", nil, c2); r.code != 403 {
		t.Errorf("dispute by uninvolved creator: %d", r.code)
	}
	// claim: a person without login can be claimed once
	_, c3 := e.famPlayer(tn, "carl@fam.test")
	if r := e.do("POST", "/api/family/persons/"+klaus+"/claim", nil, c3); r.code != 200 {
		t.Errorf("claim: %d %v", r.code, r.body)
	}
	_, c4 := e.famPlayer(tn, "dora@fam.test")
	if r := e.do("POST", "/api/family/persons/"+klaus+"/claim", nil, c4); r.code != 409 || r.body["error"] != "already_claimed" {
		t.Errorf("claim twice: %d %v", r.code, r.body)
	}
	// tree
	if r := e.do("GET", "/api/family/tree", nil, c); r.code != 200 || r.body["root"] != annaID || len(r.body["nodes"].([]any)) != 6 {
		t.Errorf("tree: %d %v", r.code, r.body)
	}
	// tree relative to another person (interactive selection): rel = how each node is related to monika
	if r := e.do("GET", "/api/family/tree?ref="+monika, nil, c); r.code != 200 || r.body["ref"] != monika {
		t.Errorf("tree ref: %d %v", r.code, r.body)
	} else {
		rels := map[string]map[string]any{}
		for _, n := range r.body["nodes"].([]any) {
			n := n.(map[string]any)
			if rel, ok := n["rel"].(map[string]any); ok {
				rels[n["id"].(string)] = rel
			}
		}
		if rels[annaID]["short"] != "Tochter" || rels[annaID]["class"] != "blood" || rels[klaus]["class"] != "partner" {
			t.Errorf("tree ref labels: %v", rels)
		}
		if _, ok := rels[monika]; ok {
			t.Errorf("tree ref: reference person must have no rel")
		}
	}
	if r := e.do("GET", "/api/family/tree", nil, c); r.body["ref"] != nil || r.body["nodes"].([]any)[0].(map[string]any)["rel"] != nil {
		t.Errorf("tree without ref must not carry rel: %v", r.body)
	}
	// plan usage: users + persons without login
	var u store.PlanUsage
	_ = e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.CountPlanUsage(context.Background(), tx, tn.ID)
		return err
	})
	// soft-deleted persons/accounts don't count
	withoutLogin := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND user_id IS NULL AND deleted_at IS NULL`, tn.ID)
	users := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND deleted_at IS NULL`, tn.ID)
	if u.Objects != users+withoutLogin || withoutLogin == 0 {
		t.Errorf("objects %d, want %d+%d", u.Objects, users, withoutLogin)
	}
}

func TestFamilyCapsAdminAndGuest(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "cap@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Cap", "surname": "Test", "gender": "m"}, c)
	me := famID(t, r, "person")
	got := []float64{}
	for i := 0; i < 6; i++ {
		r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Kind" + string(rune('A'+i)), "surname": "Test",
			"relation": map[string]any{"kind": "child", "otherId": me}}, c)
		if r.code != 201 {
			t.Fatalf("child %d: %d %v", i, r.code, r.body)
		}
		got = append(got, r.body["points"].(float64))
	}
	if got[4] != 150 || got[5] != 50 {
		t.Errorf("daily person cap: %v", got)
	}
	// admin UI entries: no points
	admin := e.user(tn, "admin@fam.test", store.RoleTenantAdmin)
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	r = e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Adminfall", "surname": "Test"}, ac...)
	if r.code != 201 || r.body["points"].(float64) != 0 || r.body["reason"] != "admin_entry" {
		t.Errorf("admin entry: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/family/persons", nil, ac...); r.code != 200 || r.body["persons"].([]any)[0].(map[string]any)["source"] == nil {
		t.Errorf("admin list: %d %v", r.code, r.body)
	}
	// guests can't contribute
	guest := e.user(tn, "guest@guest.invalid", store.RolePlayer)
	_, _ = e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET guest=true WHERE id=$1`, guest)
	gc := e.sessionFor(tn, guest, store.RolePlayer).cookies
	if r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "G"}, gc...); r.code != 403 || r.body["error"] != "guest" {
		t.Errorf("guest write: %d %v", r.code, r.body)
	}
}

func TestFamilyRLS(t *testing.T) {
	e := newManualEnv(t)
	a := e.familyTenant(plans.Basic, false)
	b := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	if err := e.s.DB.InTenant(ctx, a.ID, func(tx pgx.Tx) error {
		_, err := store.InsertFamilyPerson(ctx, tx, a.ID, store.FamilyPerson{GivenName: "Nur", Surname: "A"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.s.DB.InTenant(ctx, b.ID, func(tx pgx.Tx) error {
		ps, err := store.ListFamilyPersons(ctx, tx)
		n = len(ps)
		return err
	})
	if n != 0 {
		t.Errorf("tenant B sees %d persons of A", n)
	}
	// writing into another tenant is refused by the policy
	err := e.s.DB.InTenant(ctx, b.ID, func(tx pgx.Tx) error {
		_, err := store.InsertFamilyPerson(ctx, tx, a.ID, store.FamilyPerson{GivenName: "Fremd"})
		return err
	})
	if err == nil {
		t.Error("cross-tenant insert must fail")
	}
}

func TestFamilyXLSXImport(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	admin := e.user(tn, "imp-admin@fam.test", store.RoleTenantAdmin)
	ac := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	if r := e.do("GET", "/api/admin/import/template.xlsx", nil, ac...); r.code != 200 {
		t.Errorf("template: %d", r.code)
	}
	f := excelize.NewFile()
	rows := [][]any{
		{"Vorname", "Nachname", "Geburtsname", "Geschlecht", "E-Mail", "Geburtsdatum", "Sterbedatum", "Art"},
		{"Helga", "Brandt", "Krüger", "w", "", "17.02.1931", "03.11.2015", ""},
		{"Sabine", "Weber", "Hoffmann", "w", "sabine@fam.test", "1980-04-22", "", ""},
		{"Bello", "", "", "", "", "", "", "Hund"},
		{"", "Ohne", "", "", "", "", "", ""},
		{"Zukunft", "Tot", "", "m", "", "", "01.01.2999", ""},
	}
	for i, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &row)
	}
	buf, _ := f.WriteToBuffer()
	upload := func(dry bool) mtResp {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "fam.xlsx")
		_, _ = fw.Write(buf.Bytes())
		_ = mw.Close()
		path := "/api/admin/import/xlsx"
		if dry {
			path += "?dryRun=1"
		}
		return e.do("POST", path, mtMultipart{buf: &body, ct: mw.FormDataContentType()}, ac...)
	}
	r := upload(true)
	sum, _ := r.body["summary"].(map[string]any)
	if r.code != 200 || sum["created"].(float64) != 3 || sum["errors"].(float64) != 2 {
		t.Fatalf("preview: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1`, tn.ID); n != 0 {
		t.Errorf("dry run wrote %d persons", n)
	}
	r = upload(false)
	if sum := r.body["summary"].(map[string]any); sum["created"].(float64) != 3 {
		t.Fatalf("apply: %v", r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND source='xlsx' AND user_id IS NOT NULL`, tn.ID); n != 1 {
		t.Errorf("linked login: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND kind='pet' AND species='Hund'`, tn.ID); n != 1 {
		t.Errorf("pet import: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM points_ledger WHERE tenant_id=$1`, tn.ID); n != 0 {
		t.Errorf("import must not award points: %d", n)
	}
	r = upload(false)
	if sum := r.body["summary"].(map[string]any); sum["unchanged"].(float64) != 3 || sum["created"].(float64) != 0 {
		t.Errorf("re-import: %v", r.body["summary"])
	}
}

func TestDemoFamily(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, true)
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-demo-fam@x.test", store.RoleSuperAdmin)
	sess := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
	for run := 0; run < 2; run++ {
		r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-data", nil, sess...)
		if r.code != 200 || r.body["people"].(float64) != 35 {
			t.Fatalf("demo family run %d: %d %v", run, r.code, r.body)
		}
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1`, tn.ID); n != 35 {
		t.Errorf("persons: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND kind='pet'`, tn.ID); n != 3 {
		t.Errorf("pets: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1`, tn.ID); n != 3 {
		t.Errorf("demo logins: %d", n)
	}
	var g *store.FamilyPerson
	_ = g
	ctx := context.Background()
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		graph, err := store.LoadFamilyGraph(ctx, tx)
		if err != nil {
			return err
		}
		byName := map[string]uuid.UUID{}
		for id, p := range graph.Persons {
			byName[p.GivenName] = id
		}
		for _, c := range []struct{ a, b, want string }{
			{"Lena", "Helga", "Urgroßmutter"}, {"Sabine", "Daniel", "Halbbruder"}, {"Lena", "Stefan", "Onkel"},
			{"Markus", "Monika", "Schwiegermutter"}, {"Finn", "Bello", "Haustier (Hund)"}, {"Lena", "Daniel", "Onkel"},
			{"Lena", "Paul", "Cousin 2. Grades"}, {"Anja", "Felix", "Partner"},
		} {
			if got := graph.LabelOf(byName[c.a], byName[c.b], "de"); got != c.want {
				t.Errorf("demo %s → %s: %q want %q", c.a, c.b, got, c.want)
			}
		}
		return nil
	})
	var u store.PlanUsage
	_ = e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.CountPlanUsage(ctx, tx, tn.ID)
		return err
	})
	if u.Objects != 35 {
		t.Errorf("demo family objects: %d", u.Objects)
	}
}

// Date of death: admins/moderators maintain it for other persons, players only for persons they are a child,
// grandchild, niece/nephew or cousin of; nobody on their own person, and it is never shown on one's own person.
func TestFamilyDeathDatePermissions(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	playerID, player := e.famPlayer(tn, "ann@fam.test")
	modID := e.user(tn, "mod@fam.test", store.RoleModerator)
	mod := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Ann", "surname": "Lind", "gender": "f",
		"birthDate": "1980-01-01", "deathDate": "2020-01-01"}, player)
	self := famID(t, r, "person")
	add := func(given, kind, other string, extra map[string]any) mtResp {
		t.Helper()
		body := map[string]any{"givenName": given, "surname": "Lind", "relation": map[string]any{"kind": kind, "otherId": other}}
		for k, v := range extra {
			body[k] = v
		}
		e.s.RDB.Del(context.Background(), "fwp:"+playerID.String()) // more persons than the daily limit
		r := e.do("POST", "/api/family/persons", body, player)
		if r.code != 201 {
			t.Fatalf("add %s: %d %v", given, r.code, r.body)
		}
		return r
	}
	death := func(r mtResp) any { return r.body["person"].(map[string]any)["deathDate"] }
	// the player adds their mother with a date of death → kept (child of the person)
	r = add("Mama", "mother", self, map[string]any{"birthDate": "1955-01-01", "deathDate": "2010-05-05"})
	mama := famID(t, r, "person")
	if death(r) != "2010-05-05" {
		t.Errorf("child set the mother's date of death on create: %v", death(r))
	}
	// grandparents up the line, at any depth (also beyond the normal edit range of 4 steps)
	gen := mama
	for i, g := range []string{"Oma", "Uroma", "Ururoma", "Urururoma"} {
		r = add(g, "mother", gen, map[string]any{"birthDate": fmt.Sprintf("%d-01-01", 1930-25*i)})
		gen = famID(t, r, "person")
		if r := e.do("PUT", "/api/family/persons/"+gen, map[string]any{"deathDate": fmt.Sprintf("%d-01-01", 2000-25*i)}, player); r.code != 200 || death(r) == nil {
			t.Errorf("%s: %d %v", g, r.code, r.body)
		}
	}
	oma := famID(t, add("Oma2", "father", mama, nil), "person") // grandfather (via the mother)
	// aunt (mother's sister) and cousin (her child): allowed; sister and nephew (sister's child): not
	tante := famID(t, add("Tante", "daughter", oma, nil), "person")
	cousin := famID(t, add("Cousine", "daughter", tante, nil), "person")
	sister := famID(t, add("Schwester", "daughter", mama, nil), "person")
	nephew := famID(t, add("Neffe", "son", sister, nil), "person")
	for id, want := range map[string]bool{oma: true, tante: true, cousin: true, sister: false, nephew: false} {
		d := e.do("GET", "/api/family/persons/"+id, nil, player)
		if d.body["canSetDeath"] != want {
			t.Errorf("canSetDeath %s: %v, want %v", d.body["person"].(map[string]any)["givenName"], d.body["canSetDeath"], want)
		}
		r := e.do("PUT", "/api/family/persons/"+id, map[string]any{"deathDate": "2015-05-05"}, player)
		if got := death(r) != nil; r.code != 200 || got != want {
			t.Errorf("date of death %s: %d %v, want set=%v", d.body["person"].(map[string]any)["givenName"], r.code, death(r), want)
		}
	}
	// a new sibling with a date of death → dropped
	if r := add("Bruder", "son", mama, map[string]any{"deathDate": "2001-01-01"}); death(r) != nil {
		t.Errorf("sibling's date of death kept: %v", death(r))
	}
	if r := e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deathDate": ""}, player); death(r) != nil {
		t.Fatalf("clear: %v", r.body)
	}
	// moderator may set it for others
	r = e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deathDate": "2010-05-05"}, mod)
	if r.code != 200 || r.body["person"].(map[string]any)["deathDate"] != "2010-05-05" {
		t.Fatalf("moderator: %d %v", r.code, r.body)
	}
	// "" removes it again (null = unchanged)
	r = e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deathDate": ""}, mod)
	if r.code != 200 || r.body["person"].(map[string]any)["deathDate"] != nil {
		t.Fatalf("remove date of death: %d %v", r.code, r.body)
	}
	// own person: never set, never shown
	r = e.do("GET", "/api/family/persons/"+self, nil, player)
	if r.code != 200 || r.body["person"].(map[string]any)["deathDate"] != nil || r.body["person"].(map[string]any)["deceased"] != false {
		t.Errorf("own person: %d %v", r.code, r.body["person"])
	}
}

// Moderators may edit the data of other players (person with a login) like admins – players may not.
func TestFamilyModeratorEditsPlayers(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, anna := e.famPlayer(tn, "anna2@fam.test")
	_, bob := e.famPlayer(tn, "bob2@fam.test")
	modID := e.user(tn, "mod2@fam.test", store.RoleModerator)
	mod := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Eck", "gender": "f"}, anna)
	annaID := famID(t, r, "person")
	if r := e.do("PUT", "/api/family/persons/"+annaID, map[string]any{"residence": "Bonn"}, bob); r.code != 403 {
		t.Errorf("player edits another player: %d %v", r.code, r.body)
	}
	r = e.do("PUT", "/api/family/persons/"+annaID, map[string]any{"residence": "Köln", "deathDate": "2024-01-02"}, mod)
	if r.code != 200 || r.body["person"].(map[string]any)["residence"] != "Köln" || r.body["person"].(map[string]any)["deathDate"] != "2024-01-02" {
		t.Fatalf("moderator edits a player: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+annaID, nil, mod); r.body["canEdit"] != true || r.body["canPhoto"] != true || r.body["canDelete"] == true {
		t.Errorf("moderator flags: %v", r.body)
	}
}

// TestFamilyGroupLeaderboard: family tenants rank by residence (default) or surname instead of departments.
func TestFamilyGroupLeaderboard(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, player := e.famPlayer(tn, "kim@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Kim", "surname": "Lind", "gender": "f",
		"birthDate": "1980-01-01", "residence": "Kiel"}, player)
	self := famID(t, r, "person")
	// adding a relative earns points (points_ledger)
	if r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Opa", "surname": "Lind", "birthDate": "1930-01-01",
		"relation": map[string]any{"kind": "father", "otherId": self}}, player); r.code != 200 && r.code != 201 {
		t.Fatalf("add relative: %d %v", r.code, r.body)
	}
	group := func(by string) string {
		r := e.do("GET", "/api/leaderboard/departments?by="+by, nil, player)
		rows, _ := r.body["rows"].([]any)
		if r.code != 200 || len(rows) == 0 {
			t.Fatalf("%s leaderboard: %d %v", by, r.code, r.body)
		}
		return rows[0].(map[string]any)["department"].(string)
	}
	if g := group("residence"); g != "Kiel" {
		t.Errorf("residence group %q", g)
	}
	if g := group("surname"); g != "Lind" {
		t.Errorf("surname group %q", g)
	}
}

// The "wedding_dates" to-do offers the marriages of one's parents – the child may complete them even when someone
// else entered the marriage (regression: 403 "Das darfst du hier nicht ändern").
func TestFamilyChildEditsParentsWedding(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "petra-wed@fam.test")
	_, cx := e.famPlayer(tn, "other-wed@fam.test")
	adminID := e.user(tn, "admin-wed@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	petra := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Petra", "surname": "Wed", "gender": "f"}, c), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Hilde", "surname": "Wed",
		"relation": map[string]any{"kind": "mother", "otherId": petra}}, c), "person")
	dad := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Guenter", "surname": "Wed",
		"relation": map[string]any{"kind": "father", "otherId": petra}}, c), "person")
	r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "married", "personId": mom, "otherId": dad, "civilDate": "1950-07-28"}, cadm)
	if r.code != 201 {
		t.Fatalf("admin marriage: %d %v", r.code, r.body)
	}
	rel := famID(t, r, "relation")
	weddingTodos := func() map[string]map[string]any { // kind → preset
		out := map[string]map[string]any{}
		for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
			if m := it.(map[string]any); strings.HasPrefix(m["kind"].(string), "wedding_") {
				if _, dup := out[m["kind"].(string)]; dup {
					t.Errorf("duplicate %v to-do", m["kind"])
				}
				preset, _ := m["preset"].(map[string]any)
				out[m["kind"].(string)] = preset
			}
		}
		return out
	}
	// civil date known: only the church question is left (the parents' marriage is reached from both parents – one
	// to-do), the dates editor gets the known date
	if w := weddingTodos(); len(w) != 1 || w["wedding_church"]["civilDate"] != "1950-07-28" {
		t.Errorf("wedding to-dos: %v, want only wedding_church with the civil date", w)
	}
	// "no church wedding / not known" → done; a date clears the flag again
	r = e.do("PUT", "/api/family/relations/"+rel, map[string]any{"noChurch": true}, c)
	if r.code != 200 || r.body["relation"].(map[string]any)["noChurch"] != true {
		t.Fatalf("child sets noChurch: %d %v", r.code, r.body)
	}
	if w := weddingTodos(); len(w) != 0 {
		t.Errorf("wedding to-dos after noChurch: %v, want none", w)
	}
	if r := e.do("PUT", "/api/family/relations/"+rel, map[string]any{"civilDate": "", "churchDate": "1950-08-01"}, c); r.code != 200 ||
		r.body["relation"].(map[string]any)["noChurch"] != false {
		t.Errorf("church date clears noChurch: %d %v", r.code, r.body)
	}
	if w := weddingTodos(); len(w) != 1 || w["wedding_civil"] == nil { // civil date removed → asked again
		t.Errorf("wedding to-dos after removing the civil date: %v, want wedding_civil", w)
	}
	if r := e.do("PUT", "/api/family/relations/"+rel, map[string]any{"civilDate": "1950-07-27"}, cx); r.code != 403 {
		t.Errorf("unrelated player: %d", r.code)
	}
}

// TestFamilyHouseholdLeaderboard: by=family groups players by household ("Familie <surname>"); two households with
// the same surname are separate rows (key = household id), and the visibility filter hides foreign households.
func TestFamilyHouseholdLeaderboard(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":5}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	me, player := e.famPlayer(tn, "anton-hh@fam.test")
	carlUser, _ := e.famPlayer(tn, "carl-hh@fam.test")
	doraUser, _ := e.famPlayer(tn, "dora-hh@fam.test")
	adminID := e.user(tn, "admin-hh@fam.test", store.RoleTenantAdmin)
	admin := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	anton := e.famInsert(tn, store.FamilyPerson{GivenName: "Anton", Surname: "Lind", Gender: family.GenderMale, UserID: &me})
	berta := e.famInsert(tn, store.FamilyPerson{GivenName: "Berta", Surname: "Lind", Gender: family.GenderFemale})
	carl := e.famInsert(tn, store.FamilyPerson{GivenName: "Carl", Surname: "Lind", Gender: family.GenderMale, UserID: &carlUser})
	dora := e.famInsert(tn, store.FamilyPerson{GivenName: "Dora", Surname: "Lind", Gender: family.GenderFemale, UserID: &doraUser})
	emil := e.famInsert(tn, store.FamilyPerson{GivenName: "Emil", Surname: "Lind", Gender: family.GenderMale})
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		for _, r := range []store.FamilyRelation{
			{Kind: family.RelPartner, AID: anton, BID: berta, Married: true},
			{Kind: family.RelParent, AID: anton, BID: carl},
			{Kind: family.RelParent, AID: berta, BID: carl},
			{Kind: family.RelPartner, AID: dora, BID: emil, Married: true},
		} {
			if _, err := store.InsertFamilyRelation(ctx, tx, tn.ID, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for u, pts := range map[uuid.UUID]int{me: 100, carlUser: 50, doraUser: 70} {
		if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO points_ledger (tenant_id, user_id, points, reason) VALUES ($1,$2,$3,'answer')`, tn.ID, u, pts); err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		key, name      string
		points, played float64
	}
	get := func(by string, c *http.Cookie) []row {
		t.Helper()
		r := e.do("GET", "/api/leaderboard/departments?by="+by, nil, c)
		if r.code != 200 {
			t.Fatalf("%s leaderboard: %d %v", by, r.code, r.body)
		}
		var out []row
		for _, x := range r.body["rows"].([]any) {
			m := x.(map[string]any)
			k, _ := m["key"].(string)
			out = append(out, row{k, m["department"].(string), m["points"].(float64), m["players"].(float64)})
		}
		return out
	}
	// without the filter (admins play within their range too, so switch it off for the full picker): two "Lind"
	// households, keyed by their heads (the men)
	setFilter := func(on bool) {
		t.Helper()
		q := `UPDATE tenants SET settings = settings - 'familyVisibility' WHERE id=$1`
		if on {
			q = `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":5}}'::jsonb WHERE id=$1`
		}
		if _, err := e.s.DB.Sys.Exec(ctx, q, tn.ID); err != nil {
			t.Fatal(err)
		}
		e.s.invalidateTenant(tn.ID)
	}
	setFilter(false)
	rows := get("family", admin)
	if len(rows) != 2 || rows[0] != (row{anton.String(), "Lind (Anton)", 150, 2}) || rows[1] != (row{emil.String(), "Lind (Emil)", 70, 1}) {
		t.Fatalf("admin by=family: %+v", rows)
	}
	if rows := get("surname", admin); len(rows) != 1 || rows[0] != (row{"", "Lind", 220, 3}) {
		t.Fatalf("admin by=surname: %+v", rows)
	}
	// player under the visibility filter: Dora's household is unrelated and outside the radius
	setFilter(true)
	if rows := get("family", player); len(rows) != 1 || rows[0] != (row{anton.String(), "Lind", 150, 2}) {
		t.Fatalf("player by=family: %+v", rows)
	}
	if rows := get("surname", player); len(rows) != 1 || rows[0] != (row{"", "Lind", 150, 2}) {
		t.Fatalf("player by=surname: %+v", rows)
	}
}

// The type of a relation can be changed (same two persons): husband → ex-husband → friend; a wrong direction or
// other persons are refused.
func TestFamilyChangeRelationKind(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-kind@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Kind", "gender": "f"}, c), "person")
	r := e.do("POST", "/api/family/persons", map[string]any{"givenName": "Bob", "surname": "Kind", "gender": "m",
		"relation": map[string]any{"kind": "married", "otherId": anna, "civilDate": "2010-05-01"}}, c)
	bob := famID(t, r, "person")
	rel := r.body["relations"].([]any)[0].(map[string]any)["id"].(string)
	r = e.do("PUT", "/api/family/relations/"+rel, map[string]any{"kind": "was_married", "personId": bob, "otherId": anna}, c)
	if x, _ := r.body["relation"].(map[string]any); r.code != 200 || x["status"] != "former" || x["married"] != true || x["civilDate"] != "2010-05-01" {
		t.Fatalf("ex-husband: %d %v", r.code, r.body)
	}
	r = e.do("PUT", "/api/family/relations/"+rel, map[string]any{"kind": "friend", "personId": bob, "otherId": anna}, c)
	if x, _ := r.body["relation"].(map[string]any); r.code != 200 || x["kind"] != "friend" || x["id"] != rel {
		t.Fatalf("friend: %d %v", r.code, r.body)
	}
	carl := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Carl", "surname": "Kind",
		"relation": map[string]any{"kind": "brother", "otherId": anna}}, c), "person")
	if r := e.do("PUT", "/api/family/relations/"+rel, map[string]any{"kind": "friend", "personId": carl, "otherId": anna}, c); r.code != 400 {
		t.Errorf("other persons: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/family/relations/"+rel, map[string]any{"kind": "nonsense", "personId": bob, "otherId": anna}, c); r.code != 400 {
		t.Errorf("bad kind: %d", r.code)
	}
	// the plain detail edit still works
	if r := e.do("PUT", "/api/family/relations/"+rel, map[string]any{"half": true}, c); r.code != 200 {
		t.Errorf("detail edit: %d", r.code)
	}
}

// Relation suggestions: the father's wife is offered as the mother; "not recorded" mother removes the guess.
func TestFamilySuggestions(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, c := e.famPlayer(tn, "anna-sugg@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Sugg", "gender": "f"}, c), "person")
	dad := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Dirk", "surname": "Sugg", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": anna}}, c), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Maria", "surname": "Sugg", "gender": "f",
		"relation": map[string]any{"kind": "married", "otherId": dad}}, c), "person")
	r := e.do("GET", "/api/family/persons/"+anna+"/suggestions", nil, c)
	list, _ := r.body["suggestions"].([]any)
	if r.code != 200 || len(list) != 1 || list[0].(map[string]any)["personId"] != mom || list[0].(map[string]any)["kind"] != "mother" {
		t.Fatalf("suggestions: %d %v", r.code, r.body)
	}
	// "Stimmt nicht": gone; adding a relation between the two (here: as aunt-like friend) makes it possible again
	if r := e.do("POST", "/api/family/persons/"+anna+"/suggestions/reject", map[string]any{"kind": "mother", "personId": mom, "otherId": anna}, c); r.code != 200 {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+anna+"/suggestions", nil, c); len(r.body["suggestions"].([]any)) != 0 {
		t.Errorf("rejected suggestion offered again: %v", r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_suggestion_rejects WHERE tenant_id=$1`, tn.ID); n != 1 {
		t.Errorf("rejects: %d", n)
	}
	e.do("POST", "/api/family/relations", map[string]any{"kind": "friend", "personId": mom, "otherId": anna}, c)
	if n := e.count(`SELECT count(*) FROM family_suggestion_rejects WHERE tenant_id=$1`, tn.ID); n != 0 {
		t.Errorf("explicit relation must clear the rejection: %d", n)
	}
	e.do("POST", "/api/family/persons/"+anna+"/not-recorded", map[string]any{"aspect": "mother"}, c)
	if r := e.do("GET", "/api/family/persons/"+anna+"/suggestions", nil, c); len(r.body["suggestions"].([]any)) != 0 {
		t.Errorf("not recorded: %v", r.body)
	}
}

// Relation guesses in "Deine Familien-Aufgaben": "Stimmt so" creates the relation (+25), "Falsch" stores the no
// (+25, once per suggestion).
func TestFamilySuggestionTodos(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	me, c := e.famPlayer(tn, "anna-sugtodo@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Todo", "gender": "f"}, c), "person")
	dad := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Dirk", "surname": "Todo", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": anna}}, c), "person")
	mom := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Maria", "surname": "Todo", "gender": "f",
		"relation": map[string]any{"kind": "married", "otherId": dad}}, c), "person")
	find := func() map[string]any {
		for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
			if it := it.(map[string]any); it["kind"] == "relation_suggestion" {
				return it
			}
		}
		return nil
	}
	it := find()
	if it == nil || it["text"] != "Ist Maria Todo die Mutter von Anna Todo?" || it["points"] != float64(25) || it["action"] != "suggestion" {
		t.Fatalf("todo: %v", it)
	}
	before := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1`, me)
	r := e.do("POST", "/api/family/persons/"+anna+"/suggestions/accept", map[string]any{"kind": "mother", "personId": mom, "otherId": anna}, c)
	if r.code != 201 || r.body["points"] != float64(25) {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT coalesce(sum(points),0) FROM points_ledger WHERE user_id=$1`, me); n != before+25 {
		t.Errorf("points after accept: %d, want %d", n, before+25)
	}
	if find() != nil {
		t.Error("accepted suggestion still a to-do")
	}
	// "Falsch": +25 once
	kid := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Kai", "surname": "Todo",
		"relation": map[string]any{"kind": "child", "otherId": dad}}, c), "person") // Kai: father Dirk only → Maria suggested
	_ = kid
	r = e.do("POST", "/api/family/persons/"+anna+"/suggestions/reject", map[string]any{"kind": "mother", "personId": mom, "otherId": kid}, c)
	if r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("reject: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+anna+"/suggestions/reject", map[string]any{"kind": "mother", "personId": mom, "otherId": kid}, c); r.body["points"] != float64(0) {
		t.Errorf("second reject must not pay: %v", r.body)
	}
	// the same guess in the other phrasing ("Kai is a child of Maria") is gone too
	for _, it := range e.do("GET", "/api/family/todos", nil, c).body["items"].([]any) {
		if it := it.(map[string]any); it["kind"] == "relation_suggestion" && strings.Contains(it["text"].(string), "Kai") {
			t.Errorf("rejected guess still offered: %v", it["text"])
		}
	}
}
