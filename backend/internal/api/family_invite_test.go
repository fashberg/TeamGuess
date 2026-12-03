package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// famInviteTree: me (player) with mother, grandmother (2), child, grandchild (2), uncle (3), deceased father (1) and a
// brother (2) whose login was used already.
type famInviteTree struct {
	me, mother, oma, kid, enkel, uncle, father, brother uuid.UUID
	meUser, brotherUser                                 uuid.UUID
}

func (e *manualEnv) famInviteTree(tn store.Tenant) (famInviteTree, func(method, path string, body any) mtResp) {
	e.t.Helper()
	ctx := context.Background()
	var f famInviteTree
	sfx := uuid.NewString()[:6]
	uid, c := e.famPlayer(tn, "me-"+sfx+"@fam.test")
	f.meUser = uid
	as := func(method, path string, body any) mtResp { return e.do(method, path, body, c) }
	f.brotherUser = e.user(tn, "bro-"+sfx+"@fam.test", store.RolePlayer)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE users SET first_login_at=now() WHERE id=$1`, f.brotherUser); err != nil {
		e.t.Fatal(err)
	}
	kidBirth := family.FullPDate(time.Now().AddDate(-10, 0, 0))
	f.me = e.famInsert(tn, store.FamilyPerson{GivenName: "Max", Surname: "Inv", Gender: family.GenderMale, UserID: &f.meUser})
	f.mother = e.famInsert(tn, store.FamilyPerson{GivenName: "Mia", Surname: "Inv", Gender: family.GenderFemale})
	f.oma = e.famInsert(tn, store.FamilyPerson{GivenName: "Olga", Surname: "Inv", Gender: family.GenderFemale})
	f.kid = e.famInsert(tn, store.FamilyPerson{GivenName: "Kim", Surname: "Inv", Gender: family.GenderFemale, Birth: &kidBirth})
	f.enkel = e.famInsert(tn, store.FamilyPerson{GivenName: "Emil", Surname: "Inv", Gender: family.GenderMale})
	f.uncle = e.famInsert(tn, store.FamilyPerson{GivenName: "Udo", Surname: "Inv", Gender: family.GenderMale})
	f.father = e.famInsert(tn, store.FamilyPerson{GivenName: "Fritz", Surname: "Inv", Gender: family.GenderMale, Deceased: true})
	f.brother = e.famInsert(tn, store.FamilyPerson{GivenName: "Ben", Surname: "Inv", Gender: family.GenderMale, UserID: &f.brotherUser})
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		for _, r := range []store.FamilyRelation{
			{Kind: family.RelParent, AID: f.oma, BID: f.mother},
			{Kind: family.RelParent, AID: f.oma, BID: f.uncle},
			{Kind: family.RelParent, AID: f.mother, BID: f.me},
			{Kind: family.RelParent, AID: f.father, BID: f.me},
			{Kind: family.RelParent, AID: f.mother, BID: f.brother},
			{Kind: family.RelParent, AID: f.me, BID: f.kid},
			{Kind: family.RelParent, AID: f.kid, BID: f.enkel},
		} {
			if _, err := store.InsertFamilyRelation(ctx, tx, tn.ID, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
	return f, as
}

type invitableRow struct {
	PersonID  uuid.UUID  `json:"personId"`
	Name      string     `json:"name"`
	Relation  string     `json:"relation"`
	InvitedAt *time.Time `json:"invitedAt"`
}

// TestFamilyPlayerInvite: reach (≤ 2 steps), refusals, the link only goes by mail, acceptance links the person,
// credits the inviter and starts a child in kids mode; a re-invite replaces the pending link (new address).
func TestFamilyPlayerInvite(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	f, me := e.famInviteTree(tn)
	meCookie := e.sessionFor(tn, f.meUser, store.RolePlayer).cookies[0]

	list := func() map[uuid.UUID]invitableRow {
		t.Helper()
		w := e.rawReq("GET", "/api/family/invitable?lang=de", "", "", nil, meCookie)
		if w.Code != 200 {
			t.Fatalf("invitable: %d %s", w.Code, w.Body.String())
		}
		var rows []invitableRow
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]invitableRow{}
		for _, r := range rows {
			out[r.PersonID] = r
		}
		return out
	}
	got := list()
	for _, id := range []uuid.UUID{f.mother, f.oma, f.kid, f.enkel} {
		if _, ok := got[id]; !ok {
			t.Errorf("invitable misses %s: %v", id, got)
		}
	}
	for _, id := range []uuid.UUID{f.me, f.uncle, f.father, f.brother} {
		if _, ok := got[id]; ok {
			t.Errorf("invitable lists %s", id)
		}
	}
	if got[f.mother].Relation != "Mutter" || got[f.mother].InvitedAt != nil {
		t.Errorf("mother row: %+v", got[f.mother])
	}

	inv := func(id uuid.UUID, email string) mtResp {
		return me("POST", "/api/family/persons/"+id.String()+"/invite", map[string]any{"email": email, "lang": "de"})
	}
	sfx := uuid.NewString()[:6]
	for _, c := range []struct {
		id    uuid.UUID
		email string
		code  int
		err   string
	}{
		{f.uncle, "udo-" + sfx + "@fam.test", 403, "not_in_reach"},
		{f.brother, "ben2-" + sfx + "@fam.test", 409, "already_has_login"},
		{f.me, "me2-" + sfx + "@fam.test", 409, "already_has_login"},
		{f.father, "fritz-" + sfx + "@fam.test", 409, "not_invitable"},
		{f.mother, "not-an-email", 400, "invalid_email"},
		{f.mother, e.getUser(tn, f.brotherUser).Email, 409, "email_in_use"},
	} {
		if r := inv(c.id, c.email); r.code != c.code || r.body["error"] != c.err {
			t.Errorf("invite %s: %d %v, want %d %s", c.err, r.code, r.body, c.code, c.err)
		}
	}
	if e.mail.count() != 0 {
		t.Fatalf("mails sent for refused invitations: %d", e.mail.count())
	}

	// mother: invited – the response never carries the link
	momMail := "mia-" + sfx + "@fam.test"
	r := inv(f.mother, momMail)
	if r.code != 200 || r.body["ok"] != true || r.body["invitedAt"] == nil {
		t.Fatalf("invite mother: %d %v", r.code, r.body)
	}
	tok1 := e.inviteToken(1)
	if raw, _ := json.Marshal(r.body); strings.Contains(string(raw), tok1) || strings.Contains(string(raw), "/invite/") {
		t.Fatalf("link leaked to the inviter: %s", raw)
	}
	if m := e.mail.wait(t, 1); m.To != momMail || !strings.Contains(m.Subject, "Max Inv") {
		t.Errorf("mail: to=%s subject=%s", m.To, m.Subject)
	}
	var momUser uuid.UUID
	if err := e.s.DB.Sys.QueryRow(ctx, `SELECT user_id FROM family_persons WHERE id=$1`, f.mother).Scan(&momUser); err != nil {
		t.Fatal(err)
	}
	if u := e.getUser(tn, momUser); u.Role != store.RolePlayer || u.Email != momMail {
		t.Errorf("mother login: %+v", u)
	}
	if row, ok := list()[f.mother]; !ok || row.InvitedAt == nil {
		t.Errorf("pending invitation not listed: %+v %v", row, ok)
	}

	// re-invite with a corrected address: same login, new address, the old link is dead
	momMail2 := "mia2-" + sfx + "@fam.test"
	if r := inv(f.mother, momMail2); r.code != 200 {
		t.Fatalf("re-invite: %d %v", r.code, r.body)
	}
	tok2 := e.inviteToken(2)
	if u := e.getUser(tn, momUser); u.Email != momMail2 {
		t.Errorf("address not updated: %s", u.Email)
	}
	if r := e.do("GET", "/api/auth/invite/"+tok1, nil); r.code != 404 {
		t.Errorf("old link still valid: %d %v", r.code, r.body)
	}

	// acceptance: signed in, person linked, inviter credited
	if r := e.do("POST", "/api/auth/invite/"+tok2, map[string]any{"mode": "play"}); r.code != 200 {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	var linked *uuid.UUID
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT user_id FROM family_persons WHERE id=$1`, f.mother).Scan(&linked)
	if linked == nil || *linked != momUser {
		t.Errorf("mother not linked after acceptance: %v", linked)
	}
	if n := e.count(`SELECT count(*) FROM referrals WHERE inviter_id=$1 AND invitee_id=$2 AND points > 0`, f.meUser, momUser); n != 1 {
		t.Errorf("referral credit: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM family_anchors WHERE user_id=$1 AND person_id=$2 AND kind='invited'`, f.meUser, f.mother); n != 1 {
		t.Errorf("invited anchor: %d", n)
	}
	if _, ok := list()[f.mother]; ok {
		t.Errorf("accepted person still invitable")
	}
	if r := inv(f.mother, momMail2); r.code != 409 || r.body["error"] != "already_has_login" {
		t.Errorf("invite after acceptance: %d %v", r.code, r.body)
	}

	// a child under 14 starts in kids mode
	if r := inv(f.kid, "kim-"+sfx+"@fam.test"); r.code != 200 {
		t.Fatalf("invite kid: %d %v", r.code, r.body)
	}
	kidTok := e.inviteToken(3)
	if r := e.do("POST", "/api/auth/invite/"+kidTok, map[string]any{"mode": "play"}); r.code != 200 {
		t.Fatalf("accept kid: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM user_settings s JOIN family_persons p ON p.user_id=s.user_id WHERE p.id=$1 AND s.kids_mode`, f.kid); n != 1 {
		t.Errorf("kid not in kids mode")
	}

	// rate limits: 3 per person and day, 10 per inviter and day
	for i := 0; i < 3; i++ {
		if r := inv(f.oma, "olga-"+sfx+"@fam.test"); r.code != 200 {
			t.Fatalf("invite oma #%d: %d %v", i+1, r.code, r.body)
		}
	}
	if r := inv(f.oma, "olga-"+sfx+"@fam.test"); r.code != 429 || r.body["error"] != "rate_limited" {
		t.Errorf("person limit: %d %v", r.code, r.body)
	}
	e.s.RDB.Set(ctx, "pinv:by:"+f.meUser.String(), playerInvitesPerDay, time.Hour)
	if r := inv(f.enkel, "emil-"+sfx+"@fam.test"); r.code != 429 || r.body["error"] != "rate_limited" {
		t.Errorf("inviter limit: %d %v", r.code, r.body)
	}
}

// TestFamilyPlayerInviteLimits: plan limit (player seats), closed beta and company tenants.
func TestFamilyPlayerInviteLimits(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Free, false) // 5 players
	f, me := e.famInviteTree(tn)
	for i := 0; i < 3; i++ { // me + brother + 3 = 5 players
		e.user(tn, uuid.NewString()[:8]+"@fam.test", store.RolePlayer)
	}
	sfx := uuid.NewString()[:6]
	if r := me("POST", "/api/family/persons/"+f.mother.String()+"/invite", map[string]any{"email": "mia-" + sfx + "@fam.test"}); r.code != 403 ||
		r.body["error"] != "plan_limit" || r.body["limit"] != "players" {
		t.Errorf("plan limit: %d %v", r.code, r.body)
	}
	var linked *uuid.UUID
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT user_id FROM family_persons WHERE id=$1`, f.mother).Scan(&linked)
	if linked != nil || e.mail.count() != 0 {
		t.Errorf("refused invitation left traces: linked=%v mails=%d", linked, e.mail.count())
	}

	// closed beta: only admins invite
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET status='beta', plan='basic' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	if r := me("POST", "/api/family/persons/"+f.mother.String()+"/invite", map[string]any{"email": "mia-" + sfx + "@fam.test"}); r.code != 403 ||
		r.body["error"] != "invites_closed" {
		t.Errorf("beta: %d %v", r.code, r.body)
	}

	// company tenants: edition
	co := e.tenant(store.TenantActive, false)
	uid := e.user(co, "co-"+sfx+"@corp.test", store.RolePlayer)
	c := e.sessionFor(co, uid, store.RolePlayer).cookies[0]
	if r := e.do("GET", "/api/family/invitable", nil, c); r.code != 403 {
		t.Errorf("company tenant: %d %v", r.code, r.body)
	}
}

// TestFamilyStaffInvite: staff invite any person of the tenant (no reach rule, also platform admins with ?tenant=);
// players can't use ?tenant=; a person a player just created with a relation to themselves is in reach right away.
func TestFamilyStaffInvite(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	f, me := e.famInviteTree(tn)
	sfx := uuid.NewString()[:6]
	body := func(name string) map[string]any {
		return map[string]any{"email": name + "-" + sfx + "@fam.test", "lang": "en"}
	}

	// fresh person (child of me) → invite immediately
	r := me("POST", "/api/family/persons", map[string]any{"givenName": "Nina", "surname": "Inv", "gender": "f",
		"relation": map[string]any{"kind": "child", "otherId": f.me}})
	nina := famID(t, r, "person")
	if r := me("POST", "/api/family/persons/"+nina+"/invite", body("nina")); r.code != 200 {
		t.Errorf("invite fresh person: %d %v", r.code, r.body)
	}
	// a player can't switch to the admin path
	if r := me("POST", "/api/family/persons/"+f.uncle.String()+"/invite?tenant="+tn.ID.String(), body("udo")); r.code != 403 {
		t.Errorf("player with ?tenant=: %d %v", r.code, r.body)
	}

	// moderator: no reach rule (uncle is 3 steps from me, the moderator has no own person at all)
	modID := e.user(tn, "mod-"+sfx+"@fam.test", store.RoleModerator)
	mod := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	if r := e.do("POST", "/api/family/persons/"+f.uncle.String()+"/invite", body("udo"), mod); r.code != 200 {
		t.Errorf("moderator invite: %d %v", r.code, r.body)
	}
	// still refused: login exists, deceased
	// staff may copy the link instead of mailing it; players may not
	cl := body("udo2")
	cl["copyLink"] = true
	if r := me("POST", "/api/family/persons/"+nina+"/invite", cl); r.code != 403 {
		t.Fatalf("player copyLink: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+f.uncle.String()+"/invite", cl, mod); r.code != 200 || !strings.Contains(fmt.Sprint(r.body["link"]), "/invite/") {
		t.Fatalf("staff copyLink: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+f.brother.String()+"/invite", body("ben"), mod); r.code != 409 || r.body["error"] != "already_has_login" {
		t.Errorf("moderator, login exists: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/family/persons/"+f.father.String()+"/invite", body("fritz"), mod); r.code != 409 || r.body["error"] != "not_invitable" {
		t.Errorf("moderator, deceased: %d %v", r.code, r.body)
	}

	// platform admin from another tenant with ?tenant=
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-"+sfx+"@x.test", store.RoleSuperAdmin)
	saC := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies[0]
	if r := e.do("POST", "/api/family/persons/"+f.enkel.String()+"/invite?tenant="+tn.ID.String(), body("emil"), saC); r.code != 200 {
		t.Errorf("platform admin invite: %d %v", r.code, r.body)
	}
	var linked *uuid.UUID
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT user_id FROM family_persons WHERE id=$1`, f.enkel).Scan(&linked)
	if linked == nil {
		t.Errorf("enkel not linked")
	}
}
