package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

func (e *manualEnv) famPersonCount(tn store.Tenant) int {
	e.t.Helper()
	var n int
	if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT count(*) FROM family_persons WHERE tenant_id=$1`, tn.ID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *manualEnv) famPerson(tn store.Tenant, id uuid.UUID) store.FamilyPerson {
	e.t.Helper()
	var p store.FamilyPerson
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		p, err = store.GetFamilyPerson(context.Background(), tx, id)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// TestAdminCreateUserFamilyExisting: Admin → Users in a family tenant links a new login to an existing family person
// (no duplicate person, person invitation token), refuses persons that can't take a login, reuses an unused login.
func TestAdminCreateUserFamilyExisting(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	sfx := uuid.NewString()[:6]
	adminID := e.user(tn, "adm-"+sfx+"@fam.test", store.RoleTenantAdmin)
	sess := e.sessionFor(tn, adminID, store.RoleTenantAdmin)
	mia := e.famInsert(tn, store.FamilyPerson{GivenName: "Mia", Surname: "Link", Gender: family.GenderFemale})
	dead := e.famInsert(tn, store.FamilyPerson{GivenName: "Fritz", Surname: "Link", Gender: family.GenderMale, Deceased: true})
	usedUser := e.user(tn, "used-"+sfx+"@fam.test", store.RolePlayer)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET first_login_at=now() WHERE id=$1`, usedUser); err != nil {
		t.Fatal(err)
	}
	used := e.famInsert(tn, store.FamilyPerson{GivenName: "Ben", Surname: "Link", Gender: family.GenderMale, UserID: &usedUser})
	before := e.famPersonCount(tn)

	body := func(id uuid.UUID, email string, extra map[string]any) map[string]any {
		b := map[string]any{"familyPersonId": id, "email": email, "role": "player", "lang": "de"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	// refusals
	if r := e.do("POST", "/api/admin/users", body(mia, "", nil), sess.cookies...); r.code != 400 {
		t.Errorf("no email: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users", body(dead, "dead-"+sfx+"@fam.test", nil), sess.cookies...); r.code != 409 || r.body["error"] != "not_invitable" {
		t.Errorf("deceased: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users", body(used, "ben2-"+sfx+"@fam.test", nil), sess.cookies...); r.code != 409 || r.body["error"] != "already_has_login" {
		t.Errorf("used login: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users", body(mia, "used-"+sfx+"@fam.test", nil), sess.cookies...); r.code != 409 || r.body["error"] != "email_exists" {
		t.Errorf("email of someone else: %d %v", r.code, r.body)
	}

	// link + invitation mail
	email := "mia-" + sfx + "@fam.test"
	n := e.mail.count()
	r := e.do("POST", "/api/admin/users", body(mia, email, map[string]any{"invite": true}), sess.cookies...)
	if r.code != 201 || r.body["invited"] != true {
		t.Fatalf("link: %d %v", r.code, r.body)
	}
	user := r.body["user"].(map[string]any)
	uid := uuid.MustParse(user["id"].(string))
	if fp, _ := user["familyPerson"].(map[string]any); fp == nil || fp["id"] != mia.String() || user["displayName"] != "Mia Link" {
		t.Errorf("row: %v", user)
	}
	if got := e.famPersonCount(tn); got != before {
		t.Errorf("persons: %d → %d (duplicate created)", before, got)
	}
	if p := e.famPerson(tn, mia); p.UserID == nil || *p.UserID != uid {
		t.Errorf("person not linked: %+v", p.UserID)
	}
	if u := e.getUser(tn, uid); u.Role != store.RolePlayer || u.Email != email {
		t.Errorf("user: %+v", u)
	}
	var invPerson *uuid.UUID
	if err := e.s.DB.Sys.QueryRow(ctx, `SELECT family_person_id FROM invitations WHERE user_id=$1 AND accepted_at IS NULL`, uid).Scan(&invPerson); err != nil {
		t.Fatalf("invitation: %v", err)
	}
	if invPerson == nil || *invPerson != mia {
		t.Errorf("invitation person: %v", invPerson)
	}
	if m := e.mail.wait(t, n+1); !strings.Contains(m.Text, "/invite/") {
		t.Errorf("mail: %+v", m)
	}

	// the login is still unused: linking the person again reuses it (new address, copy link instead of the mail)
	email2 := "mia2-" + sfx + "@fam.test"
	r = e.do("POST", "/api/admin/users", body(mia, email2, map[string]any{"copyLink": true, "role": "moderator"}), sess.cookies...)
	if r.code != 201 || !strings.Contains(r.body["link"].(string), "/invite/") || r.body["user"].(map[string]any)["id"] != uid.String() {
		t.Fatalf("reuse: %d %v", r.code, r.body)
	}
	if u := e.getUser(tn, uid); u.Email != email2 || u.Role != store.RoleModerator {
		t.Errorf("reused user: %+v", u)
	}
	if got := e.famPersonCount(tn); got != before {
		t.Errorf("persons after reuse: %d → %d", before, got)
	}

	// the users list shows the linked person
	list := e.do("GET", "/api/admin/users?q=mia", nil, sess.cookies...)
	if users, _ := list.body["users"].([]any); len(users) != 1 || users[0].(map[string]any)["familyPerson"] == nil {
		t.Errorf("list: %v", list.body)
	}
}

// TestAdminCreateUserFamilyNew: a new person in a family tenant gets a linked family person (admin source, not
// moderated) and the first relation from the dialog; invalid relations roll everything back.
func TestAdminCreateUserFamilyNew(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	sfx := uuid.NewString()[:6]
	adminID := e.user(tn, "adm-"+sfx+"@fam.test", store.RoleTenantAdmin)
	sess := e.sessionFor(tn, adminID, store.RoleTenantAdmin)
	mia := e.famInsert(tn, store.FamilyPerson{GivenName: "Mia", Surname: "Neu", Gender: family.GenderFemale})
	before := e.famPersonCount(tn)

	// a relation to a missing person: nothing is created
	r := e.do("POST", "/api/admin/users", map[string]any{"givenName": "Lea", "surname": "Neu", "email": "lea-" + sfx + "@fam.test", "role": "player",
		"familyRelation": map[string]any{"kind": "daughter", "otherId": uuid.New()}}, sess.cookies...)
	if r.code != 404 {
		t.Errorf("missing other: %d %v", r.code, r.body)
	}
	if got := e.famPersonCount(tn); got != before {
		t.Errorf("rollback: %d → %d", before, got)
	}

	email := "lea-" + sfx + "@fam.test"
	r = e.do("POST", "/api/admin/users", map[string]any{"givenName": "Lea", "surname": "Neu", "email": email, "role": "player",
		"familyRelation": map[string]any{"kind": "daughter", "otherId": mia}}, sess.cookies...)
	if r.code != 201 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	user := r.body["user"].(map[string]any)
	uid := uuid.MustParse(user["id"].(string))
	fpRef, _ := user["familyPerson"].(map[string]any)
	if fpRef == nil {
		t.Fatalf("no family person: %v", user)
	}
	if got := e.famPersonCount(tn); got != before+1 {
		t.Errorf("persons: %d → %d", before, got)
	}
	var lea store.FamilyPerson
	var rels []store.FamilyRelation
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		var err error
		if lea, err = store.GetFamilyPersonByUser(ctx, tx, uid); err != nil {
			return err
		}
		rels, err = store.ListFamilyRelations(ctx, tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if lea.ID.String() != fpRef["id"] || lea.GivenName != "Lea" || lea.Surname != "Neu" || lea.Gender != family.GenderFemale ||
		lea.Source != store.FamilySourceAdmin || lea.ModPending {
		t.Errorf("person: %+v", lea)
	}
	found := false
	for _, rel := range rels {
		if rel.Kind == family.RelParent && rel.AID == mia && rel.BID == lea.ID {
			found = true
			if rel.ModPending {
				t.Errorf("relation moderated: %+v", rel)
			}
		}
	}
	if !found {
		t.Errorf("relation mia → lea missing: %+v", rels)
	}

	// without relation (first person of an empty branch) is fine as well; no email → placeholder login + person
	r = e.do("POST", "/api/admin/users", map[string]any{"givenName": "Otto", "surname": "Neu", "role": "employee"}, sess.cookies...)
	if r.code != 201 || r.body["user"].(map[string]any)["familyPerson"] == nil {
		t.Errorf("no relation: %d %v", r.code, r.body)
	}
	if got := e.famPersonCount(tn); got != before+2 {
		t.Errorf("persons after Otto: %d → %d", before, got)
	}
}
