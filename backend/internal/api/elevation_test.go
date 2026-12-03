package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// sessionP: a session cookie for an arbitrary principal (elevated, visitor …).
func (e *manualEnv) sessionP(p auth.Principal) *http.Cookie {
	e.t.Helper()
	w := httptest.NewRecorder()
	if p.LoginAt == 0 {
		p.LoginAt = time.Now().Unix()
	}
	if err := e.s.Sessions.Create(context.Background(), w, p); err != nil {
		e.t.Fatal(err)
	}
	return mtSession(e.t, mtResp{cookies: w.Result().Cookies()})
}

func meRole(r mtResp) string {
	u, _ := r.body["user"].(map[string]any)
	s, _ := u["role"].(string)
	return s
}

func strList(v any) []string {
	out := []string{}
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// Impersonation matrix: tenant admins may impersonate employees/players/moderators of their own tenant, super admins
// (also elevated ones) additionally tenant admins; nobody impersonates super admins. Ending restores the elevation.
func TestImpersonationRoleMatrix(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	e.tenant(store.TenantActive, false) // a second tenant: super admin rights are checked via the tenant list (≥ 2)
	mail := func(p string) string { return p + "." + uuid.NewString()[:6] + "@corp.test" }
	admin := e.user(tn, mail("ta"), store.RoleTenantAdmin)
	admin2 := e.user(tn, mail("ta2"), store.RoleTenantAdmin)
	mod := e.user(tn, mail("mod"), store.RoleModerator)
	player := e.user(tn, mail("pl"), store.RolePlayer)
	emp := e.user(tn, mail("emp"), store.RoleEmployee)
	sa := e.user(tn, mail("sa"), store.RoleSuperAdmin)
	imp := func(sess *http.Cookie, target uuid.UUID) mtResp {
		return e.do("POST", "/api/admin/users/"+target.String()+"/impersonate", nil, sess)
	}
	end := func(sess *http.Cookie) {
		if r := e.do("POST", "/api/me/impersonation/end", nil, sess); r.code != 200 {
			t.Fatalf("end: %d %v", r.code, r.body)
		}
	}

	ta := mtSession(t, *e.sessionFor(tn, admin, store.RoleTenantAdmin))
	if me := e.do("GET", "/api/me", nil, ta); !slices.Equal(strList(me.body["canImpersonate"]),
		[]string{store.RoleEmployee, store.RolePlayer, store.RoleModerator}) || me.body["adminConsoleUrl"] != nil || me.body["visitor"] != false {
		t.Fatalf("tenant admin me: %v %v %v", me.body["canImpersonate"], me.body["adminConsoleUrl"], me.body["visitor"])
	}
	for _, target := range []uuid.UUID{mod, player, emp} {
		if r := imp(ta, target); r.code != 200 {
			t.Fatalf("tenant admin → %s: %d %v", e.role(tn, target), r.code, r.body)
		}
		if me := e.do("GET", "/api/me", nil, ta); len(strList(me.body["canImpersonate"])) != 0 {
			t.Errorf("canImpersonate while impersonating: %v", me.body["canImpersonate"])
		}
		end(ta)
	}
	for _, target := range []uuid.UUID{admin2, sa} {
		if r := imp(ta, target); r.code != 403 || r.body["error"] != "cannot_impersonate_role" {
			t.Errorf("tenant admin → %s: %d %v", e.role(tn, target), r.code, r.body)
		}
	}
	// moderators can't impersonate at all
	if r := imp(mtSession(t, *e.sessionFor(tn, mod, store.RoleModerator)), player); r.code != 403 {
		t.Errorf("moderator impersonates: %d", r.code)
	}

	// super admin elevated by session (DB role tenant_admin): may impersonate tenant admins, never super admins
	el := e.sessionP(auth.Principal{UserID: admin2, TenantID: tn.ID, Role: store.RoleTenantAdmin, SuperAdmin: true})
	_ = e.s.setAdminMode(context.Background(), admin2, true)
	if me := e.do("GET", "/api/me", nil, el); meRole(me) != store.RoleSuperAdmin ||
		!slices.Contains(strList(me.body["canImpersonate"]), store.RoleTenantAdmin) {
		t.Fatalf("elevated me: %v %v", me.body["user"], me.body["canImpersonate"])
	}
	if r := imp(el, sa); r.code != 403 || r.body["error"] != "cannot_impersonate_role" {
		t.Errorf("super admin → super admin: %d %v", r.code, r.body)
	}
	if r := imp(el, admin); r.code != 200 {
		t.Fatalf("super admin → tenant admin: %d %v", r.code, r.body)
	}
	if me := e.do("GET", "/api/me", nil, el); me.body["user"].(map[string]any)["id"] != admin.String() || meRole(me) == store.RoleSuperAdmin {
		t.Fatalf("me as impersonated tenant admin: %v", me.body["user"])
	}
	end(el)
	if me := e.do("GET", "/api/me", nil, el); me.body["user"].(map[string]any)["id"] != admin2.String() || meRole(me) != store.RoleSuperAdmin {
		t.Fatalf("elevation not restored: %v", me.body["user"])
	}
	if r := e.do("GET", "/api/admin/tenants", nil, el); r.code != 200 || len(r.body["tenants"].([]any)) < 2 {
		t.Errorf("elevated session lost super admin rights: %d", r.code)
	}
	if e.role(tn, admin2) != store.RoleTenantAdmin {
		t.Errorf("elevation must not touch users.role: %s", e.role(tn, admin2))
	}
}

// SUPER_ADMIN_EMAILS elevates a login only when the address was proven (email code here); a typed-in address or an
// address changed by an admin never elevates. Elevated password logins need TOTP like admins.
func TestSuperAdminElevationRequiresProof(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "boss." + uuid.NewString()[:6] + "@corp.test"
	e.s.Cfg.SuperAdmins = []string{email}
	uid := e.user(tn, email, store.RolePlayer) // e.g. created by a tenant admin who typed the address
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig-richtig"), bcrypt.MinCost)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, uid, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	login := func(pw string) mtResp {
		return e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": pw, "tenant": tn.Slug})
	}
	// 1. unverified address: plain player login, no elevation
	r := login("richtig-richtig")
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("unverified login: %d %v", r.code, r.body)
	}
	if me := e.do("GET", "/api/me", nil, mtSession(t, r)); meRole(me) != store.RolePlayer || me.body["adminConsoleUrl"] != nil {
		t.Fatalf("unverified login elevated: %v", me.body["user"])
	}
	// 2. email code proves the address → elevated; TOTP becomes mandatory (enroll)
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	pin := mtPinRe.FindStringSubmatch(e.mail.wait(t, 1).Text)[1]
	v := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin})
	if v.code != 200 {
		t.Fatalf("verify: %d %v", v.code, v.body)
	}
	ch := e.do("POST", "/api/auth/email/password", map[string]string{"setup": v.body["setup"].(string), "password": "neues-passwort-1"})
	if ch.code != 200 || ch.body["stage"] != "enroll" {
		t.Fatalf("elevated email login must enroll TOTP: %d %v", ch.code, ch.body)
	}
	secret := ch.body["secret"].(string)
	r = e.do("POST", "/api/auth/local/totp", map[string]string{"challenge": ch.body["challenge"].(string), "code": auth.TOTPCode(secret, time.Now())})
	sess := mtSession(t, r)
	if me := e.do("GET", "/api/me", nil, sess); meRole(me) != store.RoleSuperAdmin {
		t.Fatalf("proven address not elevated: %v", me.body["user"])
	}
	if r := e.do("GET", "/api/admin/tenants", nil, sess); r.code != 200 {
		t.Errorf("elevated: admin tenants %d", r.code)
	}
	if e.role(tn, uid) != store.RolePlayer {
		t.Errorf("users.role changed: %s", e.role(tn, uid))
	}
	// 3. later password logins stay elevated (with TOTP)
	r = login("neues-passwort-1")
	if r.body["stage"] != "totp" {
		t.Fatalf("elevated password login without TOTP: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/auth/local/totp", map[string]string{"challenge": r.body["challenge"].(string),
		"code": auth.TOTPCode(secret, time.Now().Add(30*time.Second))})
	if me := e.do("GET", "/api/me", nil, mtSession(t, r)); meRole(me) != store.RoleSuperAdmin {
		t.Fatalf("password login after proof: %v", me.body["user"])
	}
	// 4. an admin changes another (proven) account's address to the super admin's → no elevation
	other := "other." + uuid.NewString()[:6] + "@corp.test"
	oid := e.user(tn, other, store.RolePlayer)
	if err := store.MarkEmailVerified(context.Background(), e.s.DB.Sys, oid, other); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET email=$2 WHERE id=$1`, oid, strings.ToUpper(email)+"x")
	e.s.Cfg.SuperAdmins = []string{email, strings.ToLower(email) + "x"}
	if e.s.superElevated(context.Background(), oid) {
		t.Error("changed address must not elevate")
	}
	// marking only works for the current address (an invitation sent to the old address proves nothing)
	if err := store.MarkEmailVerified(context.Background(), e.s.DB.Sys, oid, other); err != nil {
		t.Fatal(err)
	}
	if v, _ := store.VerifiedEmail(context.Background(), e.s.DB.Sys, oid); v != "" {
		t.Errorf("verified email after change: %q", v)
	}
}

// Entering a tenant (subdomain mode): own account → elevated session for it; no account → visitor with access to
// /api/me and /api/admin/* only, invisible for plans; visitors may impersonate and get their visit back.
func TestEnterTenant(t *testing.T) {
	e := newSubEnv(t)
	home, withAcc, noAcc := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	saEmail := "sa." + uuid.NewString()[:6] + "@corp.test"
	sa := e.user(home, saEmail, store.RoleSuperAdmin)
	own := e.user(withAcc, strings.ToUpper(saEmail), store.RolePlayer)
	player := e.user(noAcc, "pl."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	ta := e.user(noAcc, "ta."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	adminHost := "admin." + testBase
	sess := e.session(home, sa, store.RoleSuperAdmin, saEmail)
	enter := func(tn store.Tenant) string {
		r := e.hdo("POST", "/api/admin/tenants/"+tn.ID.String()+"/enter", adminHost, nil, sess)
		u, _ := r.body["url"].(string)
		prefix := "https://" + tn.Slug + "." + testBase + "/api/auth/enter/"
		if r.code != 200 || !strings.HasPrefix(u, prefix) {
			t.Fatalf("enter: %d %v", r.code, r.body)
		}
		return strings.TrimPrefix(u, "https://"+tn.Slug+"."+testBase)
	}
	if me := e.hdo("GET", "/api/me", adminHost, nil, sess); me.body["adminConsoleUrl"] != "https://"+adminHost {
		t.Errorf("adminConsoleUrl: %v", me.body["adminConsoleUrl"])
	}
	// only super admins
	taSess := e.session(noAcc, ta, store.RoleTenantAdmin, "")
	_ = e.s.setAdminMode(context.Background(), ta, true)
	if r := e.hdo("POST", "/api/admin/tenants/"+noAcc.ID.String()+"/enter", noAcc.Slug+"."+testBase, nil, taSess); r.code != 403 {
		t.Errorf("tenant admin enters: %d", r.code)
	}

	// own account in the tenant
	path := enter(withAcc)
	if c := e.hdo("GET", path, noAcc.Slug+"."+testBase, nil); c.code != 403 || c.body["error"] != "wrong_host" {
		t.Errorf("claim on a foreign host: %d %v", c.code, c.body)
	}
	path = enter(withAcc)
	c := e.hdo("GET", path, withAcc.Slug+"."+testBase, nil)
	if c.code != 303 {
		t.Fatalf("claim: %d", c.code)
	}
	if again := e.hdo("GET", path, withAcc.Slug+"."+testBase, nil); len(again.cookies) != 0 {
		t.Error("handoff token must be single use")
	}
	ownSess := mtSession(t, c)
	me := e.hdo("GET", "/api/me", withAcc.Slug+"."+testBase, nil, ownSess)
	if me.code != 200 || me.body["user"].(map[string]any)["id"] != own.String() || meRole(me) != store.RoleSuperAdmin || me.body["visitor"] != false {
		t.Fatalf("own account session: %d %v", me.code, me.body["user"])
	}
	if r := e.hdo("GET", "/api/admin/users", withAcc.Slug+"."+testBase, nil, ownSess); r.code != 200 {
		t.Errorf("admin as elevated own account: %d %v", r.code, r.body)
	}
	if e.role(withAcc, own) != store.RolePlayer {
		t.Errorf("users.role changed: %s", e.role(withAcc, own))
	}

	// visitor
	objects := e.planObjects(noAcc)
	c = e.hdo("GET", enter(noAcc), noAcc.Slug+"."+testBase, nil)
	vis := mtSession(t, c)
	host := noAcc.Slug + "." + testBase
	me = e.hdo("GET", "/api/me", host, nil, vis)
	if me.code != 200 || me.body["visitor"] != true || meRole(me) != store.RoleSuperAdmin || me.body["user"].(map[string]any)["id"] != sa.String() ||
		me.body["tenant"].(map[string]any)["id"] != noAcc.ID.String() {
		t.Fatalf("visitor me: %d %v", me.code, me.body)
	}
	if r := e.hdo("GET", "/api/admin/users", host, nil, vis); r.code != 200 {
		t.Errorf("visitor admin users: %d %v", r.code, r.body)
	}
	for _, p := range []string{"/api/leaderboard", "/api/me/profile", "/api/game/next", "/api/settings", "/api/people", "/api/me/passkeys"} {
		if r := e.hdo("GET", p, host, nil, vis); r.code != 403 || r.body["error"] != "visitor" {
			t.Errorf("visitor %s: %d %v", p, r.code, r.body)
		}
	}
	if n := e.planObjects(noAcc); n != objects {
		t.Errorf("visitor counted as plan object: %d → %d", objects, n)
	}
	// the visit can't be used on the admin host or another tenant's host
	if r := e.hdo("GET", "/api/me", adminHost, nil, vis); r.code != 401 {
		t.Errorf("visitor session on admin host: %d", r.code)
	}
	// visitors impersonate tenant admins; ending restores the visit
	if r := e.hdo("POST", "/api/admin/users/"+ta.String()+"/impersonate", host, nil, vis); r.code != 200 || r.body["url"] != "/" {
		t.Fatalf("visitor impersonates: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", host, nil, vis); me.body["user"].(map[string]any)["id"] != ta.String() || me.body["visitor"] != false {
		t.Fatalf("impersonated me: %v", me.body["user"])
	}
	if r := e.hdo("POST", "/api/me/impersonation/end", host, nil, vis); r.code != 200 {
		t.Fatalf("end: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", host, nil, vis); me.body["visitor"] != true || meRole(me) != store.RoleSuperAdmin {
		t.Fatalf("visit not restored: %v %v", me.body["visitor"], me.body["user"])
	}
	_ = player

	// single mode: not available
	e.s.Cfg.BaseDomain = ""
	if r := e.do("POST", "/api/admin/tenants/"+noAcc.ID.String()+"/enter", nil, sess); r.code != 400 || r.body["error"] != "not_subdomain" {
		t.Errorf("single mode enter: %d %v", r.code, r.body)
	}
}

// Game routes don't exist on the admin host.
func TestAdminHostNoGame(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "adm." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RoleSuperAdmin)
	sess := e.session(tn, uid, store.RoleSuperAdmin, email)
	for _, p := range []string{"/api/game/next", "/api/leaderboard", "/api/family/tree"} {
		if r := e.hdo("GET", p, "admin."+testBase, nil, sess); r.code != 403 || r.body["error"] != "admin_host" {
			t.Errorf("%s on admin host: %d %v", p, r.code, r.body)
		}
	}
	if r := e.hdo("GET", "/api/me", "admin."+testBase, nil, sess); r.code != 200 {
		t.Errorf("/api/me on admin host: %d", r.code)
	}
}

// One person, several accounts with the same email: the super admin signs in with their passkey on any tenant host
// (own account there, elevated, or a visit); an account there with the proven email is elevated by itself.
func TestSuperAdminSignsInOnAnyTenantHost(t *testing.T) {
	e := newSubEnv(t)
	home, own, none := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	email := "boss." + uuid.NewString()[:6] + "@corp.test"
	sa := e.user(home, email, store.RoleSuperAdmin)
	mine := e.user(own, strings.ToUpper(email), store.RoleTenantAdmin)
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig-richtig"), bcrypt.MinCost)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, sa, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	a := newSoftAuthenticator(t)
	if r := e.registerPasskey(a, "admin."+testBase, "Key", e.session(home, sa, store.RoleSuperAdmin, email)); r.code != 200 {
		t.Fatalf("register: %d %v", r.code, r.body)
	}
	// tenant with an own account → that account, elevated
	r := e.passkeyLogin(a, own.Slug+"."+testBase)
	if r.code != 200 {
		t.Fatalf("passkey on own tenant: %d %v", r.code, r.body)
	}
	me := e.hdo("GET", "/api/me", own.Slug+"."+testBase, nil, mtSession(t, r))
	if u, _ := me.body["user"].(map[string]any); me.code != 200 || u["id"] != mine.String() || me.body["visitor"] == true {
		t.Fatalf("own account: %d %v", me.code, me.body["user"])
	}
	if !slices.Contains(strList(me.body["canImpersonate"]), store.RoleTenantAdmin) {
		t.Errorf("not elevated: %v", me.body["canImpersonate"])
	}
	// tenant without an account → visit
	r = e.passkeyLogin(a, none.Slug+"."+testBase)
	if r.code != 200 {
		t.Fatalf("passkey on foreign tenant: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", none.Slug+"."+testBase, nil, mtSession(t, r)); me.body["visitor"] != true {
		t.Fatalf("visit: %v", me.body)
	}
	// the tenant account itself: not elevated before its email is proven, elevated after
	if e.s.superElevated(context.Background(), mine) {
		t.Fatal("unproven account elevated")
	}
	if err := store.MarkEmailVerified(context.Background(), e.s.DB.Sys, mine, email); err != nil {
		t.Fatal(err)
	}
	if !e.s.superElevated(context.Background(), mine) {
		t.Error("proven account of the super admin not elevated")
	}
	// a non-super passkey still can't sign in on another tenant's host
	b := newSoftAuthenticator(t)
	pl := e.user(own, "pl."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, pl, string(hash), ""); err != nil {
		t.Fatal(err)
	}
	if r := e.registerPasskey(b, own.Slug+"."+testBase, "Key", e.session(own, pl, store.RolePlayer, "")); r.code != 200 {
		t.Fatalf("register player: %d %v", r.code, r.body)
	}
	if r := e.passkeyLogin(b, none.Slug+"."+testBase); r.code != 403 || r.body["error"] != "wrong_host" {
		t.Errorf("player passkey on foreign tenant: %d %v", r.code, r.body)
	}
}
