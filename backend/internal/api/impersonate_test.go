package api

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// Single mode: the super admin's session turns into the target's and is restored at the end; account-security
// routes are blocked meanwhile; never another super admin, never in a foreign tenant without being super admin.
func TestImpersonateInPlace(t *testing.T) {
	e := newManualEnv(t)
	home, other := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	saEmail := "sa." + uuid.NewString()[:6] + "@corp.test"
	sa := e.user(home, saEmail, store.RoleSuperAdmin)
	target := e.user(other, "anna."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	otherSA := e.user(other, "sa2."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	admin := e.user(other, "ta."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := mtSession(t, *e.sessionFor(home, sa, store.RoleSuperAdmin))

	homeAdmin := e.user(home, "ta0."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	if r := e.do("POST", "/api/admin/users/"+target.String()+"/impersonate?tenant="+other.ID.String(), nil,
		mtSession(t, *e.sessionFor(home, homeAdmin, store.RoleTenantAdmin))); r.code != 403 {
		t.Fatalf("tenant admin impersonates in a foreign tenant: %d", r.code)
	}
	if r := e.do("POST", "/api/admin/users/"+admin.String()+"/impersonate?tenant="+other.ID.String(), nil,
		mtSession(t, *e.sessionFor(other, admin, store.RoleTenantAdmin))); r.code != 400 || r.body["error"] != "cannot_impersonate_self" {
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/admin/users/"+otherSA.String()+"/impersonate?tenant="+other.ID.String(), nil, sess); r.code != 403 {
		t.Fatalf("super admin target: %d", r.code)
	}
	r := e.do("POST", "/api/admin/users/"+target.String()+"/impersonate?tenant="+other.ID.String(), nil, sess)
	if r.code != 200 || r.body["url"] != "/" {
		t.Fatalf("impersonate: %d %v", r.code, r.body)
	}
	me := e.do("GET", "/api/me", nil, sess)
	if me.code != 200 || me.body["user"].(map[string]any)["id"] != target.String() || me.body["impersonation"] == nil {
		t.Fatalf("me while impersonating: %d %v", me.code, me.body["user"])
	}
	if r := e.do("POST", "/api/me/password", map[string]any{"password": "x"}, sess); r.code != 403 || r.body["error"] != "impersonating" {
		t.Fatalf("password while impersonating: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/admin/users", nil, sess); r.code != 403 {
		t.Fatalf("admin area as player: %d", r.code)
	}
	if r := e.do("POST", "/api/me/impersonation/end", nil, sess); r.code != 200 || r.body["url"] != "/admin/users" {
		t.Fatalf("end: %d %v", r.code, r.body)
	}
	me = e.do("GET", "/api/me", nil, sess)
	if me.body["user"].(map[string]any)["id"] != sa.String() || me.body["impersonation"] != nil {
		t.Fatalf("me after end: %v %v", me.body["user"], me.body["impersonation"])
	}
	if r := e.do("POST", "/api/me/impersonation/end", nil, sess); r.code != 400 {
		t.Fatalf("end without impersonation: %d", r.code)
	}
}

// Subdomain mode: from the admin host a one-time handoff creates a separate session on the target tenant's host;
// ending destroys it and returns to the admin host (whose session stays untouched).
func TestImpersonateHandoff(t *testing.T) {
	e := newSubEnv(t)
	home, other := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	sa := e.user(home, "sa."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	target := e.user(other, "ben."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	sess := mtSession(t, *e.sessionFor(home, sa, store.RoleSuperAdmin))
	adminHost, tenantHost := "admin."+testBase, other.Slug+"."+testBase

	r := e.hdo("POST", "/api/admin/users/"+target.String()+"/impersonate?tenant="+other.ID.String(), adminHost, nil, sess)
	u, _ := r.body["url"].(string)
	prefix := "https://" + tenantHost + "/api/auth/impersonate/"
	if r.code != 200 || !strings.HasPrefix(u, prefix) {
		t.Fatalf("impersonate: %d %v", r.code, r.body)
	}
	path := strings.TrimPrefix(u, "https://"+tenantHost)
	if c := e.hdo("GET", path, home.Slug+"."+testBase, nil); c.code != 403 {
		t.Fatalf("claim on a foreign host: %d", c.code)
	}
	// the token is single use: the wrong-host attempt consumed it → start again
	r = e.hdo("POST", "/api/admin/users/"+target.String()+"/impersonate?tenant="+other.ID.String(), adminHost, nil, sess)
	path = strings.TrimPrefix(r.body["url"].(string), "https://"+tenantHost)
	c := e.hdo("GET", path, tenantHost, nil)
	if c.code != 303 {
		t.Fatalf("claim: %d", c.code)
	}
	imp := mtSession(t, c)
	if again := e.hdo("GET", path, tenantHost, nil); again.code != 303 || len(again.cookies) != 0 {
		t.Fatalf("second claim must not create a session: %d %v", again.code, again.cookies)
	}
	me := e.hdo("GET", "/api/me", tenantHost, nil, imp)
	if me.code != 200 || me.body["user"].(map[string]any)["id"] != target.String() {
		t.Fatalf("me on tenant host: %d %v", me.code, me.body)
	}
	end := e.hdo("POST", "/api/me/impersonation/end", tenantHost, nil, imp)
	if end.code != 200 || end.body["url"] != "https://"+adminHost+"/admin/users" {
		t.Fatalf("end: %d %v", end.code, end.body)
	}
	if r := e.hdo("GET", "/api/me", tenantHost, nil, imp); r.code != 401 {
		t.Fatalf("impersonation session after end: %d", r.code)
	}
	if r := e.hdo("GET", "/api/me", adminHost, nil, sess); r.code != 200 || r.body["user"].(map[string]any)["id"] != sa.String() {
		t.Fatalf("admin host session: %d %v", r.code, r.body["user"])
	}
}
