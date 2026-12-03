package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// ssoTestTenant: a company tenant with Entra SSO (authMode "" = entra).
func (e *manualEnv) ssoTestTenant() store.Tenant {
	e.t.Helper()
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "SSO", Slug: "sso-" + uuid.NewString()[:8],
		Status: store.TenantActive}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { e.exec(`DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

func (e *manualEnv) setTestPassword(uid uuid.UUID, pw string) {
	e.t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, uid, string(hash), auth.StrengthStrong); err != nil {
		e.t.Fatal(err)
	}
}

// TestSSOManagedCredentials: in SSO tenants, non-admin accounts can't set up a password, passkeys or TOTP (403
// sso_managed); admins and manual tenants keep their local credentials.
func TestSSOManagedCredentials(t *testing.T) {
	e := newSubEnv(t)
	sso := e.ssoTestTenant()
	host := sso.Slug + "." + testBase
	email := "sso." + uuid.NewString()[:6] + "@corp.test"
	pl := e.user(sso, email, store.RolePlayer)
	e.setTestPassword(pl, "alt-und-vergessen-42") // leftover credential (e.g. a demoted admin)
	sess := e.session(sso, pl, store.RolePlayer, email)

	sec := e.hdo("GET", "/api/me/security", host, nil, sess)
	if sec.code != 200 || sec.body["ssoManaged"] != true || sec.body["passkeys"] != false {
		t.Fatalf("security of an SSO account: %d %v", sec.code, sec.body)
	}
	pid := uuid.NewString()
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/me/password"}, {"PUT", "/api/me/password"}, {"POST", "/api/me/password/check"},
		{"POST", "/api/me/totp/setup"}, {"POST", "/api/me/totp/enable"}, {"POST", "/api/me/totp/disable"},
		{"POST", "/api/me/passkeys/register/start"}, {"POST", "/api/me/passkeys/register/finish"},
		{"PUT", "/api/me/passkeys/" + pid}, {"DELETE", "/api/me/passkeys/" + pid},
	} {
		body := map[string]string{"current": "alt-und-vergessen-42", "password": "ein-ganz-neues-passwort", "code": "123456", "name": "x"}
		if r := e.hdo(c.method, c.path, host, body, sess); r.code != 403 || r.body["error"] != errSSOManaged {
			t.Errorf("%s %s: %d %v", c.method, c.path, r.code, r.body)
		}
	}
	if r := e.hdo("GET", "/api/me/passkeys", host, nil, sess); r.code != 200 {
		t.Errorf("listing passkeys: %d %v", r.code, r.body)
	}
	// the leftover password doesn't sign in either
	if r := e.hdo("POST", "/api/auth/local/login", host, map[string]string{"login": email, "password": "alt-und-vergessen-42"}); r.code != 401 {
		t.Errorf("password login of an SSO account: %d %v", r.code, r.body)
	}

	// tenant admin in the SSO tenant: local password + passkeys as before
	aEmail := "ssoa." + uuid.NewString()[:6] + "@corp.test"
	adm := e.user(sso, aEmail, store.RoleTenantAdmin)
	e.setTestPassword(adm, "admin-passwort-lang-genug")
	asess := e.session(sso, adm, store.RoleTenantAdmin, aEmail)
	if r := e.hdo("GET", "/api/me/security", host, nil, asess); r.body["ssoManaged"] != false || r.body["passkeys"] != true {
		t.Errorf("security of an SSO tenant admin: %v", r.body)
	}
	if r := e.hdo("POST", "/api/me/totp/setup", host, nil, asess); r.code != 200 {
		t.Errorf("admin totp setup: %d %v", r.code, r.body)
	}
	if r := e.hdo("POST", "/api/me/password", host, map[string]string{"current": "admin-passwort-lang-genug",
		"password": "ein-ganz-neues-admin-passwort"}, asess); r.code != 200 {
		t.Errorf("admin password change: %d %v", r.code, r.body)
	}

	// SUPER_ADMIN_EMAILS with a proven address count as super admins
	e.s.Cfg.SuperAdmins = []string{email}
	if err := store.MarkEmailVerified(context.Background(), e.s.DB.Sys, pl, email); err != nil {
		t.Fatal(err)
	}
	if r := e.hdo("GET", "/api/me/security", host, nil, sess); r.body["ssoManaged"] != false {
		t.Errorf("elevated super admin: %v", r.body)
	}
	e.s.Cfg.SuperAdmins = nil

	// manual tenant: unchanged
	mt := e.tenant(store.TenantActive, false)
	mEmail := "m." + uuid.NewString()[:6] + "@corp.test"
	mu := e.user(mt, mEmail, store.RolePlayer)
	msess := e.session(mt, mu, store.RolePlayer, mEmail)
	mhost := mt.Slug + "." + testBase
	if r := e.hdo("GET", "/api/me/security", mhost, nil, msess); r.body["ssoManaged"] != false || r.body["passkeys"] != true {
		t.Errorf("security in a manual tenant: %v", r.body)
	}
	if r := e.hdo("POST", "/api/me/password/check", mhost, map[string]string{"password": "abc"}, msess); r.code != 200 {
		t.Errorf("password check in a manual tenant: %d %v", r.code, r.body)
	}
}

// TestSSOLocalLoginBypass: leftover passkeys/passwords of non-admins (demoted admin, tenant switched from manual to
// Entra) don't open a local login in an SSO tenant.
func TestSSOLocalLoginBypass(t *testing.T) {
	e := newSubEnv(t)
	ctx := context.Background()
	sso := e.ssoTestTenant()
	host := sso.Slug + "." + testBase
	email := "byp." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(sso, email, store.RoleTenantAdmin)
	e.setTestPassword(uid, "admin-passwort-lang-genug")
	a := newSoftAuthenticator(t)
	if r := e.registerPasskey(a, host, "Key", e.session(sso, uid, store.RoleTenantAdmin, email)); r.code != 200 {
		t.Fatalf("admin registers a passkey: %d %v", r.code, r.body)
	}
	if r := e.passkeyLogin(a, host); r.code != 200 {
		t.Fatalf("admin passkey login: %d %v", r.code, r.body)
	}
	// demoted: passkey and password no longer sign in
	if err := store.SetUserRole(ctx, e.s.DB.Sys, uid, store.RoleModerator); err != nil {
		t.Fatal(err)
	}
	if r := e.passkeyLogin(a, host); r.code == 200 {
		t.Errorf("passkey login after demotion: %d %v", r.code, r.body)
	}
	if r := e.hdo("POST", "/api/auth/local/login", host, map[string]string{"login": email, "password": "admin-passwort-lang-genug"}); r.code == 200 {
		t.Errorf("password login after demotion: %d %v", r.code, r.body)
	}

	// an invitation link for a non-admin account doesn't sign in either (finishLocalLogin)
	pl := e.user(sso, "inv."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	token := auth.RandomToken(32)
	if err := store.CreateInvitation(ctx, e.s.DB.Sys, sso.ID, pl, store.RolePlayer, hashToken(token), time.Now().Add(time.Hour), uid); err != nil {
		t.Fatal(err)
	}
	r := e.hdo("POST", "/api/auth/invite/"+token, host, map[string]string{"mode": "password", "password": "ein-ganz-neues-passwort"})
	if r.code != http.StatusForbidden || r.body["error"] != "sso_required" {
		t.Errorf("invitation of an SSO account: %d %v", r.code, r.body)
	}
}
