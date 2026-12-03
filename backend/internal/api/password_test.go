package api

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// Change own password: old password + TOTP if set, policy, other sessions are ended.
func TestChangeOwnPassword(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	email := "pw." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RoleEmployee)
	hash, _ := bcrypt.GenerateFromPassword([]byte("altes-passwort-1"), bcrypt.MinCost)
	if err := store.SetPassword(ctx, e.s.DB.Sys, uid, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	var kicked []string
	e.s.Sessions.OnDestroyUser = func(_ context.Context, id uuid.UUID, except string) {
		if id == uid {
			kicked = append(kicked, except)
		}
	}
	cur := e.session(tn, uid, store.RoleEmployee, email)
	other := e.session(tn, uid, store.RoleEmployee, email)

	cases := []struct {
		body map[string]string
		code int
		err  string
	}{
		{map[string]string{"current": "falsch-falsch", "new": "neues-passwort-1"}, 401, "invalid_password"},
		{map[string]string{"current": "altes-passwort-1", "new": "kurz"}, 400, "password_too_short"},
		{map[string]string{"current": "altes-passwort-1", "new": "1234567890"}, 400, "password_too_common"},
	}
	for _, c := range cases {
		if r := e.do("POST", "/api/me/password", c.body, cur); r.code != c.code || r.body["error"] != c.err {
			t.Fatalf("%v: %d %v", c.body, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "altes-passwort-1", "new": "neues-passwort-1"}, cur); r.code != 200 {
		t.Fatalf("change: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/me", nil, cur); r.code != 200 {
		t.Fatalf("aktuelle Session beendet: %d", r.code)
	}
	if r := e.do("GET", "/api/me", nil, other); r.code != 401 {
		t.Fatalf("andere Session noch gültig: %d", r.code)
	}
	if len(kicked) != 1 || kicked[0] != auth.Ref(cur.Value) {
		t.Fatalf("WebSocket-Hook: %v", kicked)
	}
	cred, _ := store.GetCredential(ctx, e.s.DB.Sys, uid)
	if bcrypt.CompareHashAndPassword([]byte(cred.PasswordHash), []byte("neues-passwort-1")) != nil {
		t.Fatal("neues Passwort nicht gespeichert")
	}

	// with TOTP: code is mandatory
	sec := auth.NewTOTPSecret()
	enc, _ := e.s.Box.Encrypt(sec)
	if err := store.EnableTOTP(ctx, e.s.DB.Sys, uid, enc); err != nil {
		t.Fatal(err)
	}
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "neues-passwort-1", "new": "drittes-passwort"}, cur); r.code != 401 || r.body["error"] != "invalid_code" {
		t.Fatalf("ohne Code: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "neues-passwort-1", "new": "drittes-passwort",
		"code": auth.TOTPCode(sec, time.Now())}, cur); r.code != 200 {
		t.Fatalf("mit Code: %d %v", r.code, r.body)
	}
	cred, _ = store.GetCredential(ctx, e.s.DB.Sys, uid)
	if !cred.TOTPEnabled {
		t.Fatal("TOTP wurde entfernt")
	}
	// Rate limit: 10 attempts per 15 minutes (previously 6)
	for i := 0; i < 4; i++ {
		e.do("POST", "/api/me/password", map[string]string{"current": "x", "new": "y"}, cur)
	}
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "x", "new": "y"}, cur); r.code != 429 {
		t.Fatalf("rate limit: %d %v", r.code, r.body)
	}
	_ = store.ResetLoginFailures(ctx, e.s.DB.Sys, uid)
	e.s.RDB.Del(ctx, "pwchange:"+uid.String())

	// manual tenant, account without a password and an older session: email code first (login_levels.go)
	npEmail := "nopw." + uuid.NewString()[:6] + "@corp.test"
	npID := e.user(tn, npEmail, store.RoleEmployee)
	np := e.sessionP(auth.Principal{UserID: npID, TenantID: tn.ID, Role: store.RoleEmployee, Email: npEmail,
		LoginAt: time.Now().Add(-time.Hour).Unix()})
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "x", "new": "neues-passwort-1"}, np); r.code != 403 || r.body["error"] != "reauth_required" {
		t.Fatalf("no password, old session: %d %v", r.code, r.body)
	}

	// pure SSO account without local password (Entra tenant): managed by the IdP (sso_managed.go)
	sslug := "sso-" + uuid.NewString()[:8]
	stn, err := store.CreateTenant(ctx, e.s.DB.Sys, store.TenantInput{Name: "SSO " + sslug, Slug: sslug, Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, stn.ID) })
	ssoEmail := "sso." + uuid.NewString()[:6] + "@corp.test"
	ssoID := e.user(stn, ssoEmail, store.RoleEmployee)
	sso := e.session(stn, ssoID, store.RoleEmployee, ssoEmail)
	if r := e.do("POST", "/api/me/password", map[string]string{"current": "x", "new": "neues-passwort-1"}, sso); r.code != 403 || r.body["error"] != errSSOManaged {
		t.Fatalf("sso: %d %v", r.code, r.body)
	}
}

// Admin pick lists: super admins for any tenant, org admins only for their own.
func TestAdminProfileOptions(t *testing.T) {
	e := newManualEnv(t)
	a, b := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	taEmail := "ta." + uuid.NewString()[:6] + "@corp.test"
	ta := e.session(a, e.user(a, taEmail, store.RoleTenantAdmin), store.RoleTenantAdmin, taEmail)
	saEmail := "sa." + uuid.NewString()[:6] + "@corp.test"
	sa := e.session(a, e.user(a, saEmail, store.RoleSuperAdmin), store.RoleSuperAdmin, saEmail)
	if r := e.do("GET", "/api/admin/profile-options?tenant="+b.ID.String(), nil, ta); r.code != 403 {
		t.Fatalf("org admin fremder Mandant: %d", r.code)
	}
	if r := e.do("GET", "/api/admin/profile-options", nil, ta); r.code != 200 || r.body["departments"] == nil {
		t.Fatalf("org admin eigener Mandant: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/profile-options?tenant="+b.ID.String(), nil, sa); r.code != 200 || r.body["locations"] == nil {
		t.Fatalf("super admin: %d %v", r.code, r.body)
	}
}
