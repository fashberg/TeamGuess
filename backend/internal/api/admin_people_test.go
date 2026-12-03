package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

func personBody(given, email, role string, invite bool) map[string]any {
	return map[string]any{"givenName": given, "surname": "Neu", "email": email, "jobTitle": "Engineer", "department": "R&D; Ops",
		"location": "Köln", "hireDate": "2024-03-01", "role": role, "invite": invite, "lang": "de"}
}

func (e *manualEnv) getUser(tn store.Tenant, id uuid.UUID) store.User {
	e.t.Helper()
	var u store.User
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUser(context.Background(), tx, id)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// TestAdminCreateUser: tenant admin adds people in a manual tenant – validation, email uniqueness, source data
// (not overrides), invitation rules and mail content, no-email placeholder.
func TestAdminCreateUser(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"departmentSeparator":";"}' WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	tn, _ = store.GetTenant(context.Background(), e.s.DB.Sys, tn.ID)
	adminID := e.user(tn, "adm-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := e.sessionFor(tn, adminID, store.RoleTenantAdmin)
	mgr := e.user(tn, "boss-"+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)

	// validation: missing required fields + invalid email are reported together
	r := e.do("POST", "/api/admin/users", map[string]any{"givenName": "", "email": "kaputt", "role": "player"}, sess.cookies...)
	if r.code != 400 || r.body["error"] != "invalid_profile" {
		t.Fatalf("validation: %d %v", r.code, r.body)
	}
	for _, c := range []string{"missing_given_name", "missing_job_title", "invalid_email"} {
		if !strings.Contains(strings.Join(mtStrings(r.body["fields"]), ","), c) {
			t.Errorf("missing code %s: %v", c, r.body["fields"])
		}
	}
	// invite only with email and a role that may play
	if r := e.do("POST", "/api/admin/users", personBody("Emil", "emil@corp.test", "employee", true), sess.cookies...); r.code != 400 || r.body["error"] != "invite_not_possible" {
		t.Errorf("invite employee: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users", personBody("Emil", "", "player", true), sess.cookies...); r.code != 400 || r.body["error"] != "invite_not_possible" {
		t.Errorf("invite without email: %d %v", r.code, r.body)
	}
	// only platform admins appoint admins; super_admin is never assignable
	if r := e.do("POST", "/api/admin/users", personBody("Ada", "ada@corp.test", "tenant_admin", false), sess.cookies...); r.code != 403 || r.body["error"] != "role_not_allowed" {
		t.Errorf("tenant_admin by tenant admin: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users", personBody("Ada", "ada@corp.test", "super_admin", false), sess.cookies...); r.code != 400 {
		t.Errorf("super_admin: %d %v", r.code, r.body)
	}

	// create with invitation
	email := "nina-" + uuid.NewString()[:6] + "@corp.test"
	body := personBody("Nina", strings.ToUpper(email), "player", true)
	body["managerId"] = mgr.String()
	r = e.do("POST", "/api/admin/users", body, sess.cookies...)
	if r.code != 201 || r.body["invited"] != true {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	row := r.body["user"].(map[string]any)
	if row["email"] != email || row["displayName"] != "Nina Neu" || row["role"] != "player" || row["level"] == nil {
		t.Errorf("row: %v", row)
	}
	id := uuid.MustParse(row["id"].(string))
	u := e.getUser(tn, id)
	if strings.Join(u.Departments, "|") != "R&D|Ops" || u.ManagerID == nil || *u.ManagerID != mgr || u.HireDate == nil || !u.ProfileComplete() {
		t.Errorf("stored: %+v", u)
	}
	if len(u.Overrides) != 0 || string(u.Imported["source"]) != `"manual"` || string(u.Imported["givenName"]) != `"Nina"` {
		t.Errorf("imported snapshot / overrides: ov=%v imp=%v", u.Overrides, u.Imported)
	}
	msg := e.mail.wait(t, 1)
	login := e.s.tenantLoginURL(tn.Slug)
	inviteLink := e.s.tenantURL(tn.Slug) + "/invite/"
	if msg.To != email || !strings.Contains(msg.Subject, "hat dich zu TeamGuess ("+tn.Name+") eingeladen") ||
		!strings.Contains(msg.Text, inviteLink) || !strings.Contains(msg.HTML, inviteLink) || strings.Contains(msg.Text, "first=1") {
		t.Errorf("mail: %+v", msg)
	}
	if r.body["loginUrl"] == nil || !strings.HasPrefix(r.body["loginUrl"].(string), login) {
		t.Errorf("loginUrl: %v", r.body["loginUrl"])
	}
	// the invited person can start the email login (existing flow)
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email}); r.code != 200 {
		t.Errorf("email start: %d %v", r.code, r.body)
	}
	e.mail.wait(t, 2)

	// email uniqueness (case-insensitive) → 409
	if r := e.do("POST", "/api/admin/users", personBody("Nina", email, "employee", false), sess.cookies...); r.code != 409 || r.body["error"] != "email_exists" {
		t.Errorf("duplicate: %d %v", r.code, r.body)
	}

	// without email: placeholder, hidden everywhere, no invitation possible
	r = e.do("POST", "/api/admin/users", personBody("Otto", "", "employee", false), sess.cookies...)
	if r.code != 201 || r.body["invited"] != false || r.body["user"].(map[string]any)["email"] != "" {
		t.Fatalf("no email: %d %v", r.code, r.body)
	}
	otto := uuid.MustParse(r.body["user"].(map[string]any)["id"].(string))
	if ou := e.getUser(tn, otto); store.HasMailbox(ou.Email) || !strings.HasSuffix(ou.Email, "@"+store.NoEmailDomain) {
		t.Errorf("placeholder: %q", ou.Email)
	}
	list := e.do("GET", "/api/admin/users?q=otto", nil, sess.cookies...)
	if users, _ := list.body["users"].([]any); len(users) != 1 || users[0].(map[string]any)["email"] != "" {
		t.Errorf("list: %v", list.body)
	}
	if p := e.do("GET", "/api/admin/users/"+otto.String()+"/profile", nil, sess.cookies...); p.body["profile"].(map[string]any)["email"] != "" {
		t.Errorf("profile email: %v", p.body)
	}
	if r := e.do("POST", "/api/admin/users/"+otto.String()+"/invite", nil, sess.cookies...); r.code != 400 || r.body["error"] != "no_email" {
		t.Errorf("invite placeholder: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+otto.String()+"/send-reset", nil, sess.cookies...); r.code != 400 || r.body["error"] != "no_email" {
		t.Errorf("reset placeholder: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": e.getUser(tn, otto).Email}); r.code != 400 {
		t.Errorf("placeholder login: %d %v", r.code, r.body)
	}

	// resend: English on request, max. 5 per hour and person
	n := e.mail.count()
	r = e.do("POST", "/api/admin/users/"+id.String()+"/invite", map[string]any{"lang": "en"}, sess.cookies...)
	if r.code != 200 || r.body["invited"] != true {
		t.Fatalf("resend: %d %v", r.code, r.body)
	}
	if m := e.mail.wait(t, n+1); !strings.Contains(m.Subject, "invited you to TeamGuess") || !strings.Contains(m.Text, inviteLink) {
		t.Errorf("resend mail: %+v", m)
	}
	for i := 0; i < 3; i++ {
		e.do("POST", "/api/admin/users/"+id.String()+"/invite", nil, sess.cookies...)
	}
	if r := e.do("POST", "/api/admin/users/"+id.String()+"/invite", nil, sess.cookies...); r.code != 429 {
		t.Errorf("rate limit: %d %v", r.code, r.body)
	}
	// employee can't be invited
	emp := e.user(tn, "emp-"+uuid.NewString()[:6]+"@corp.test", store.RoleEmployee)
	if r := e.do("POST", "/api/admin/users/"+emp.String()+"/invite", nil, sess.cookies...); r.code != 400 || r.body["error"] != "invite_not_possible" {
		t.Errorf("invite employee: %d %v", r.code, r.body)
	}

	// SMTP not configured: person is created anyway, the UI gets the login link
	e.s.Mailer = nil
	r = e.do("POST", "/api/admin/users", personBody("Paul", "paul-"+uuid.NewString()[:6]+"@corp.test", "player", true), sess.cookies...)
	if r.code != 201 || r.body["invited"] != false || r.body["inviteError"] != "smtp_not_configured" || r.body["loginUrl"] == nil {
		t.Errorf("no smtp: %d %v", r.code, r.body)
	}
}

// TestAdminCreateUserAccess: SSO tenant → 400, moderator → 403, super admin may add admins in a selected tenant.
func TestAdminCreateUserAccess(t *testing.T) {
	e := newManualEnv(t)
	slug := "sso-" + uuid.NewString()[:8]
	sso, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: slug, Slug: slug, Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, sso.ID) })
	ssoAdmin := e.user(sso, "a-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	if r := e.do("POST", "/api/admin/users", personBody("X", "", "employee", false), e.sessionFor(sso, ssoAdmin, store.RoleTenantAdmin).cookies...); r.code != 400 || r.body["error"] != "sso_tenant" {
		t.Errorf("sso tenant: %d %v", r.code, r.body)
	}

	tn := e.tenant(store.TenantActive, false)
	mod := e.user(tn, "mod-"+uuid.NewString()[:6]+"@corp.test", store.RoleModerator)
	if r := e.do("POST", "/api/admin/users", personBody("X", "", "employee", false), e.sessionFor(tn, mod, store.RoleModerator).cookies...); r.code != 403 {
		t.Errorf("moderator: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+mod.String()+"/invite", nil, e.sessionFor(tn, mod, store.RoleModerator).cookies...); r.code != 403 {
		t.Errorf("moderator invite: %d %v", r.code, r.body)
	}

	// super admin (own tenant) adds a tenant admin to the selected tenant
	home := e.tenant(store.TenantActive, false)
	sa := e.user(home, "sa-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	r := e.do("POST", "/api/admin/users?tenant="+tn.ID.String(), personBody("Ada", "ada-"+uuid.NewString()[:6]+"@corp.test", "tenant_admin", false),
		e.sessionFor(home, sa, store.RoleSuperAdmin).cookies...)
	if r.code != 201 || r.body["user"].(map[string]any)["role"] != "tenant_admin" || r.body["user"].(map[string]any)["tenantId"] != tn.ID.String() {
		t.Errorf("super admin create: %d %v", r.code, r.body)
	}
}

// TestAdminCreateUserPlanLimits: object limit and the role's seat (free: 5 players, 0 moderators, 50 objects).
func TestAdminCreateUserPlanLimits(t *testing.T) {
	e := newManualEnv(t)
	tn, sess := e.planTenant("free")
	path := "/api/admin/users?tenant=" + tn.ID.String()
	if r := e.do("POST", path, personBody("Mo", "", "moderator", false), sess.cookies...); true {
		wantPlanLimit(t, r, "moderators", 0)
	}
	e.users(tn, store.RolePlayer, 5)
	wantPlanLimit(t, e.do("POST", path, personBody("Pia", "", "player", false), sess.cookies...), "players", 5)
	// an employee still fits …
	if r := e.do("POST", path, personBody("Eve", "", "employee", false), sess.cookies...); r.code != 201 {
		t.Fatalf("employee: %d %v", r.code, r.body)
	}
	// … until the object limit is reached
	e.users(tn, store.RoleEmployee, 50-e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND role<>'super_admin'`, tn.ID))
	wantPlanLimit(t, e.do("POST", path, personBody("Max", "", "employee", false), sess.cookies...), "objects", 50)
}
