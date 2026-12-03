package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/store"
)

const testBase = "teamguess.test"

func TestClassifyHost(t *testing.T) {
	cases := []struct {
		base, host, mode, slug string
		known                  bool
	}{
		{"", "teamguess.example.com", hostSingle, "", false},
		{testBase, "teamguess.test", hostLanding, "", true},
		{testBase, "TeamGuess.Test:443", hostLanding, "", true},
		{testBase, "www.teamguess.test", hostLanding, "", true},
		{testBase, "admin.teamguess.test", hostAdmin, "", true},
		{testBase, "admin.teamguess.test:1337", hostAdmin, "", true},
		{testBase, "Demo.TeamGuess.test", hostTenant, "demo", true},
		{testBase, "test.teamguess.test.", hostTenant, "test", true},
		{testBase, "api.teamguess.test", hostLanding, "", true},  // reserved
		{testBase, "help.teamguess.test", hostLanding, "", true}, // reserved
		{testBase, "a.b.teamguess.test", hostLanding, "", false}, // nested
		{testBase, "-x.teamguess.test", hostLanding, "", false},
		{testBase, "10.42.0.7:8080", hostLanding, "", false},
		{testBase, "evilteamguess.test", hostLanding, "", false},
		{"lvh.me", "demo.lvh.me:1337", hostTenant, "demo", true},
	}
	for _, c := range cases {
		mode, slug, known := classifyHost(c.base, c.host)
		if mode != c.mode || slug != c.slug || known != c.known {
			t.Errorf("classifyHost(%q, %q) = %s/%q/%v, want %s/%q/%v", c.base, c.host, mode, slug, known, c.mode, c.slug, c.known)
		}
	}
}

func TestRequestHostForwarded(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/auth/config", nil)
	r.Host = "teamguess-api:8080"
	if h := requestHost(r); h != "teamguess-api:8080" {
		t.Errorf("Host fallback: %q", h)
	}
	r.Header.Set("X-Forwarded-Host", "Demo.TeamGuess.test, proxy.internal")
	if h := requestHost(r); h != "demo.teamguess.test" {
		t.Errorf("X-Forwarded-Host: %q", h)
	}
}

func TestReservedSubdomainSlugs(t *testing.T) {
	for _, s := range []string{"www", "admin", "api", "app", "mail", "static", "assets", "cdn", "status", "help", "local", "login"} {
		if !reservedSlugs[s] {
			t.Errorf("%q must be reserved", s)
		}
	}
	for _, s := range []string{"ab", "acme", "a-b", "x1"} {
		if !slugRe.MatchString(s) {
			t.Errorf("%q must be a valid slug", s)
		}
	}
	for _, s := range []string{"a", "ab-", "-ab", "Ab", "a.b", strings.Repeat("a", 41)} {
		if slugRe.MatchString(s) {
			t.Errorf("%q must be invalid", s)
		}
	}
}

func TestSubdomainOrigin(t *testing.T) {
	s := &Server{Cfg: config.Config{PublicURL: "https://" + testBase, BaseDomain: testBase}}
	for _, o := range []string{"https://teamguess.test", "https://demo.teamguess.test", "https://admin.teamguess.test/", "https://Demo.TeamGuess.test"} {
		if !s.allowedOrigin(o) {
			t.Errorf("%s must be allowed", o)
		}
	}
	for _, o := range []string{"http://demo.teamguess.test", "https://evil.test", "https://a.b.teamguess.test", "https://evilteamguess.test",
		"https://demo.teamguess.test:8443", "https://demo.teamguess.test.evil.test", "null"} {
		if s.allowedOrigin(o) {
			t.Errorf("%s must be rejected", o)
		}
	}
	// local development with lvh.me: scheme and port from PUBLIC_URL
	local := &Server{Cfg: config.Config{PublicURL: "http://lvh.me:1337", BaseDomain: "lvh.me"}}
	if !local.allowedOrigin("http://demo.lvh.me:1337") || local.allowedOrigin("http://demo.lvh.me:3000") {
		t.Error("lvh.me origins")
	}
	// single mode: only PUBLIC_URL
	single := &Server{Cfg: config.Config{PublicURL: "https://teamguess.example.com"}}
	if !single.allowedOrigin("https://teamguess.example.com") || single.allowedOrigin("https://demo.teamguess.example.com") {
		t.Error("single mode origins")
	}
}

func TestURLBuilding(t *testing.T) {
	single := &Server{Cfg: config.Config{PublicURL: "https://teamguess.example.com"}}
	if got := single.tenantURL("acme"); got != "https://teamguess.example.com" {
		t.Errorf("single tenantURL: %s", got)
	}
	if got := single.tenantLoginURL("acme"); got != "https://teamguess.example.com/login/acme" {
		t.Errorf("single tenantLoginURL: %s", got)
	}
	r := httptest.NewRequest("GET", "/api/auth/entra/start", nil)
	r.Header.Set("X-Forwarded-Host", "demo.teamguess.test")
	if got := single.requestOrigin(r); got != "https://teamguess.example.com" {
		t.Errorf("single requestOrigin: %s", got)
	}

	sub := &Server{Cfg: config.Config{PublicURL: "https://" + testBase, BaseDomain: testBase}}
	if got := sub.tenantURL("demo"); got != "https://demo.teamguess.test" {
		t.Errorf("tenantURL: %s", got)
	}
	if got := sub.tenantLoginURL("demo"); got != "https://demo.teamguess.test/" {
		t.Errorf("tenantLoginURL: %s", got)
	}
	if got := sub.hostURL("admin"); got != "https://admin.teamguess.test" {
		t.Errorf("admin URL: %s", got)
	}
	// request origin: hosts of the base domain only (classification without DB: tenant lookup is skipped for
	// hosts that aren't tenant hosts, and for tenant hosts the origin doesn't depend on the lookup)
	for host, want := range map[string]string{
		"admin.teamguess.test": "https://admin.teamguess.test",
		"teamguess.test":       "https://teamguess.test",
		"10.0.0.1:8080":        "https://teamguess.test",
		"evil.test":            "https://teamguess.test",
	} {
		r := httptest.NewRequest("GET", "/api/auth/entra/start", nil)
		r.Header.Set("X-Forwarded-Host", host)
		if got := sub.requestOrigin(r); got != want {
			t.Errorf("requestOrigin(%s) = %s, want %s", host, got, want)
		}
	}
	r = httptest.NewRequest("GET", "/api/auth/entra/start", nil)
	r = r.WithContext(context.WithValue(r.Context(), hostCtxKey{}, hostInfo{Mode: hostTenant, Host: "demo.teamguess.test", Known: true, Slug: "demo"}))
	if got := sub.entraRedirect(r); got != "https://demo.teamguess.test/api/auth/entra/callback" {
		t.Errorf("entraRedirect: %s", got)
	}

	local := &Server{Cfg: config.Config{PublicURL: "http://lvh.me:1337", BaseDomain: "lvh.me"}}
	if got := local.tenantLoginURL("demo"); got != "http://demo.lvh.me:1337/" {
		t.Errorf("local tenantLoginURL: %s", got)
	}
}

// ---- DB tests ----

// subEnv: manualEnv in subdomain mode.
func newSubEnv(t *testing.T) *manualEnv {
	e := newManualEnv(t)
	e.s.Cfg.PublicURL = "https://" + testBase
	e.s.Cfg.BaseDomain = testBase
	e.s.Entra = auth.NewEntra("", "", "", e.s.RDB)
	return e
}

// hdo: JSON request on a given host (X-Forwarded-Host as set by ingress-nginx / the Next.js proxy).
func (e *manualEnv) hdo(method, path, host string, body any, cookies ...*http.Cookie) mtResp {
	e.t.Helper()
	raw := ""
	if body != nil {
		raw = mustJSON(body)
	}
	w := e.raw(method, path, raw, map[string]string{"Content-Type": "application/json", "X-Forwarded-Host": host}, cookies...)
	out := mtResp{code: w.Code, cookies: w.Result().Cookies(), body: map[string]any{}}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	return out
}

func TestTenantHostSessionEnforcement(t *testing.T) {
	e := newSubEnv(t)
	a, b := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	email := "host." + uuid.NewString()[:6] + "@corp.test"
	sess := e.session(a, e.user(a, email, store.RolePlayer), store.RolePlayer, email)
	cases := map[string]int{
		a.Slug + "." + testBase: 200,
		b.Slug + "." + testBase: 401, // foreign tenant host
		"nope-x." + testBase:    401, // unknown tenant
		testBase:                401, // landing
		"www." + testBase:       401,
		"admin." + testBase:     401, // players never on the admin host
		"10.0.0.1:8080":         401, // foreign host = landing
		strings.ToUpper(a.Slug) + "." + testBase + ":443": 200,
	}
	for host, want := range cases {
		if r := e.hdo("GET", "/api/me", host, nil, sess); r.code != want {
			t.Errorf("/api/me on %s: %d, want %d (%v)", host, r.code, want, r.body)
		}
	}
	// single mode: no host restriction
	e.s.Cfg.BaseDomain = ""
	if r := e.hdo("GET", "/api/me", b.Slug+"."+testBase, nil, sess); r.code != 200 {
		t.Errorf("single mode: %d", r.code)
	}
}

func TestAdminHostSessions(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "adm." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RoleSuperAdmin)
	sess := e.session(tn, uid, store.RoleSuperAdmin, email)
	if r := e.hdo("GET", "/api/admin/overview", "admin."+testBase, nil, sess); r.code != 200 {
		t.Errorf("super admin on admin host: %d %v", r.code, r.body)
	}
	// the admin host is the platform console: tenant admins work on their tenant host
	ta := e.user(tn, "ta."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	if r := e.hdo("GET", "/api/me", "admin."+testBase, nil, e.session(tn, ta, store.RoleTenantAdmin, "")); r.code != 401 {
		t.Errorf("tenant admin on admin host: %d", r.code)
	}
	// demoted → the admin host no longer accepts the session (role checked fresh)
	if err := store.SetUserRole(context.Background(), e.s.DB.Sys, uid, store.RoleTenantAdmin); err != nil {
		t.Fatal(err)
	}
	if r := e.hdo("GET", "/api/me", "admin."+testBase, nil, sess); r.code != 401 {
		t.Errorf("demoted admin on admin host: %d", r.code)
	}
}

func TestSubdomainLoginRestrictions(t *testing.T) {
	e := newSubEnv(t)
	tn, other := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig-richtig"), bcrypt.MinCost)
	mk := func(role string) string {
		email := role + "." + uuid.NewString()[:6] + "@corp.test"
		if err := store.SetPassword(context.Background(), e.s.DB.Sys, e.user(tn, email, role), string(hash), ""); err != nil {
			t.Fatal(err)
		}
		return email
	}
	player, moderator, tenantAdmin, admin := mk(store.RolePlayer), mk(store.RoleModerator), mk(store.RoleTenantAdmin), mk(store.RoleSuperAdmin)
	login := func(host, email, tenant string) mtResp {
		return e.hdo("POST", "/api/auth/local/login", host, map[string]string{"login": email, "password": "richtig-richtig", "tenant": tenant})
	}
	adminHost := "admin." + testBase
	for _, email := range []string{player, moderator, tenantAdmin} { // platform console: super admins only
		if r := login(adminHost, email, ""); r.code != 403 || r.body["error"] != "admin_only" {
			t.Errorf("admin host, non-admin %s: %d %v", email, r.code, r.body)
		}
	}
	if r := login(adminHost, admin, ""); r.code != 200 || r.body["stage"] != "enroll" {
		t.Errorf("admin host, admin: %d %v", r.code, r.body)
	}
	if r := login(adminHost, admin, "x"); r.code != 401 { // wrong tenant filter → no account
		t.Errorf("admin host, foreign tenant filter: %d", r.code)
	}
	if r := login(adminHost, "nobody@corp.test", ""); r.code != 401 { // wrong credentials stay 401
		t.Errorf("admin host, unknown: %d", r.code)
	}
	// tenant host: own tenant ok (players without TOTP are signed in directly), other tenants rejected
	if r := login(tn.Slug+"."+testBase, player, ""); r.code != 200 || r.body["ok"] != true {
		t.Errorf("own tenant host: %d %v", r.code, r.body)
	} else if c := mtSession(t, r); c.Domain != "" {
		t.Errorf("session cookie must be host-only, got Domain=%q", c.Domain)
	}
	if r := login(other.Slug+"."+testBase, player, ""); r.code != 401 {
		t.Errorf("foreign tenant host: %d %v", r.code, r.body)
	}
	if r := login(other.Slug+"."+testBase, player, tn.Slug); r.code != 401 {
		t.Errorf("foreign tenant host with explicit tenant: %d %v", r.code, r.body)
	}
	if r := login(testBase, player, tn.Slug); r.code != 403 || r.body["error"] != "wrong_host" {
		t.Errorf("landing host: %d %v", r.code, r.body)
	}
	// manual email login: only the host's tenant
	if r := e.hdo("POST", "/api/auth/email/start", other.Slug+"."+testBase, map[string]string{"tenant": tn.Slug, "email": player}); r.code != 404 {
		t.Errorf("email start on foreign tenant host: %d %v", r.code, r.body)
	}
	if r := e.hdo("GET", "/api/auth/tenant/"+tn.Slug, other.Slug+"."+testBase, nil); r.code != 404 {
		t.Errorf("tenant info on foreign tenant host: %d", r.code)
	}
	if r := e.hdo("GET", "/api/auth/tenant/"+tn.Slug, tn.Slug+"."+testBase, nil); r.code != 200 {
		t.Errorf("tenant info on own host: %d", r.code)
	}
}

func TestAuthConfigHost(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	host := func(h string) map[string]any {
		r := e.hdo("GET", "/api/auth/config", h, nil)
		if r.code != 200 {
			t.Fatalf("config %s: %d", h, r.code)
		}
		m, _ := r.body["host"].(map[string]any)
		return m
	}
	if h := host(tn.Slug + "." + testBase); h["mode"] != "tenant" || h["unknownTenant"] != false || h["baseDomain"] != testBase ||
		h["tenant"].(map[string]any)["slug"] != tn.Slug || h["tenant"].(map[string]any)["name"] != tn.Name {
		t.Errorf("tenant host: %v", h)
	}
	if h := host("unknown-zz." + testBase); h["mode"] != "tenant" || h["unknownTenant"] != true || h["tenant"] != nil {
		t.Errorf("unknown tenant: %v", h)
	}
	if h := host("admin." + testBase); h["mode"] != "admin" || h["tenant"] != nil {
		t.Errorf("admin host: %v", h)
	}
	if h := host(testBase); h["mode"] != "landing" {
		t.Errorf("landing: %v", h)
	}
	e.s.Cfg.BaseDomain = ""
	if h := host("whatever.test"); h["mode"] != "single" || h["baseDomain"] != "" || h["unknownTenant"] != false {
		t.Errorf("single: %v", h)
	}
	// single tenant (env TENANT): /login goes straight to that tenant; ignored in subdomain mode
	defer func() { e.s.Cfg.SingleTenant = "" }()
	e.s.Cfg.SingleTenant = tn.Slug
	r := e.hdo("GET", "/api/auth/config", "whatever.test", nil)
	if dt, _ := r.body["defaultTenant"].(map[string]any); dt == nil || dt["slug"] != tn.Slug {
		t.Errorf("single tenant: %v", r.body)
	}
	e.s.Cfg.BaseDomain = testBase
	if r := e.hdo("GET", "/api/auth/config", tn.Slug+"."+testBase, nil); r.body["defaultTenant"] != nil {
		t.Errorf("defaultTenant in subdomain mode: %v", r.body)
	}
}

func TestSubdomainLinksAndSwitch(t *testing.T) {
	e := newSubEnv(t)
	a, b := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	email := "sw." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(a, email, store.RolePlayer)
	e.user(b, email, store.RolePlayer)
	sess := e.session(a, uid, store.RolePlayer, email)
	hostA := a.Slug + "." + testBase
	r := e.hdo("GET", "/api/me/accounts", hostA, nil, sess)
	accs, _ := r.body["accounts"].([]any)
	if r.code != 200 || len(accs) != 2 {
		t.Fatalf("accounts: %d %v", r.code, r.body)
	}
	for _, x := range accs {
		acc := x.(map[string]any)
		if acc["url"] != "https://"+acc["tenantSlug"].(string)+"."+testBase {
			t.Errorf("account url: %v", acc)
		}
	}
	r = e.hdo("POST", "/api/me/switch", hostA, map[string]string{"tenantId": b.ID.String()}, sess)
	if r.code != 200 || r.body["url"] != "https://"+b.Slug+"."+testBase+"/" {
		t.Errorf("switch: %d %v", r.code, r.body)
	}
	if r := e.hdo("GET", "/api/me/referral", hostA, nil, sess); r.code != 200 ||
		!strings.HasPrefix(r.body["link"].(string), "https://"+a.Slug+"."+testBase+"/?ref=") {
		t.Errorf("referral link: %d %v", r.code, r.body)
	}
	// single mode: unchanged links
	e.s.Cfg.BaseDomain, e.s.Cfg.PublicURL = "", "http://app.test"
	if r := e.hdo("GET", "/api/me/referral", hostA, nil, sess); r.code != 200 ||
		!strings.HasPrefix(r.body["link"].(string), "http://app.test/login/"+a.Slug+"?ref=") {
		t.Errorf("single referral link: %d %v", r.code, r.body)
	}
}

func TestReservedSlugOnCreate(t *testing.T) {
	e := newManualEnv(t)
	home := e.tenant(store.TenantActive, false)
	email := "sa." + uuid.NewString()[:6] + "@corp.test"
	sess := e.session(home, e.user(home, email, store.RoleSuperAdmin), store.RoleSuperAdmin, email)
	if r := e.do("POST", "/api/admin/tenants", map[string]any{"name": "Help Desk", "slug": "help", "edition": "company"}, sess); r.code != 400 || r.body["error"] != "slug_reserved" {
		t.Errorf("reserved slug: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/tenants/"+home.ID.String(), map[string]any{"name": home.Name, "slug": "admin"}, sess); r.code != 400 ||
		r.body["error"] != "slug_immutable" {
		t.Errorf("rename (slugs are immutable): %d %v", r.code, r.body)
	}
	// derived from the name → suffix instead of an error; response contains url/loginUrl
	r := e.do("POST", "/api/admin/tenants", map[string]any{"name": "Status", "edition": "company"}, sess)
	if slug, _ := r.body["slug"].(string); r.code != 201 || !strings.HasPrefix(slug, "status-") {
		t.Fatalf("derived slug: %d %v", r.code, r.body)
	}
	id, _ := uuid.Parse(r.body["id"].(string))
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, id) })
	slug := r.body["slug"].(string)
	if r.body["url"] != "http://app.test" || r.body["loginUrl"] != "http://app.test/login/"+slug {
		t.Errorf("single mode urls: %v", r.body)
	}
	e.s.Cfg.BaseDomain, e.s.Cfg.PublicURL = testBase, "https://"+testBase
	list := e.hdo("GET", "/api/admin/tenants", "admin."+testBase, nil, sess) // super admin on the admin host
	found := false
	for _, x := range list.body["tenants"].([]any) {
		row := x.(map[string]any)
		if row["slug"] == slug {
			found = true
			if row["url"] != "https://"+slug+"."+testBase || row["loginUrl"] != "https://"+slug+"."+testBase+"/" {
				t.Errorf("subdomain urls: %v", row)
			}
		}
	}
	if !found {
		t.Error("created tenant not listed")
	}
}

func TestModeratorPermissions(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	modEmail := "mod." + uuid.NewString()[:6] + "@corp.test"
	modID := e.user(tn, modEmail, store.RoleModerator)
	mod := e.session(tn, modID, store.RoleModerator, modEmail)
	for _, path := range []string{"/api/admin/overview", "/api/admin/questions", "/api/admin/company-questions",
		"/api/admin/company-questions/options"} {
		if r := e.do("GET", path, nil, mod); r.code != 200 {
			t.Errorf("moderator GET %s: %d %v", path, r.code, r.body)
		}
	}
	forbidden := []struct{ method, path string }{
		{"GET", "/api/admin/users"}, {"GET", "/api/admin/tenants"}, {"GET", "/api/admin/game-settings"},
		{"GET", "/api/admin/sso/info"}, {"GET", "/api/admin/ai"}, {"GET", "/api/admin/appearance"},
		{"GET", "/api/admin/privacy"}, {"GET", "/api/admin/smtp"}, {"GET", "/api/admin/specials"},
		{"GET", "/api/admin/autogen"}, {"GET", "/api/admin/flags"}, {"GET", "/api/admin/import/template.xlsx"},
		{"PATCH", "/api/admin/users/" + modID.String()}, {"PUT", "/api/admin/tenants/" + tn.ID.String()},
	}
	for _, f := range forbidden {
		if r := e.do(f.method, f.path, map[string]string{"role": "tenant_admin"}, mod); r.code != 403 || r.body["error"] != "forbidden" {
			t.Errorf("moderator %s %s: %d %v", f.method, f.path, r.code, r.body)
		}
	}
	// moderators play like players
	if !store.CanPlay(store.RoleModerator) || store.IsAdminRole(store.RoleModerator) || !store.IsStaffRole(store.RoleModerator) {
		t.Error("role helpers")
	}

	// tenant admin assigns/removes the moderator role
	admEmail := "tadm." + uuid.NewString()[:6] + "@corp.test"
	adm := e.session(tn, e.user(tn, admEmail, store.RoleTenantAdmin), store.RoleTenantAdmin, admEmail)
	pEmail := "pl." + uuid.NewString()[:6] + "@corp.test"
	pid := e.user(tn, pEmail, store.RolePlayer)
	if r := e.do("PATCH", "/api/admin/users/"+pid.String(), map[string]string{"role": "moderator"}, adm); r.code != 200 {
		t.Fatalf("assign moderator: %d %v", r.code, r.body)
	}
	if got := e.role(tn, pid); got != store.RoleModerator {
		t.Errorf("role after assign: %s", got)
	}
	if r := e.do("GET", "/api/admin/users?role=moderator", nil, adm); r.code != 200 || r.body["total"].(float64) < 2 {
		t.Errorf("filter moderators: %d %v", r.code, r.body)
	}
	if r := e.do("PATCH", "/api/admin/users/"+pid.String(), map[string]string{"role": "player"}, adm); r.code != 200 || e.role(tn, pid) != store.RolePlayer {
		t.Errorf("remove moderator: %d %v", r.code, r.body)
	}
	// moderators can't change roles (not even their own to admin)
	if r := e.do("PATCH", "/api/admin/users/"+pid.String(), map[string]string{"role": "moderator"}, mod); r.code != 403 {
		t.Errorf("moderator changes role: %d", r.code)
	}
	// /api/me reports the role
	if r := e.do("GET", "/api/me", nil, mod); r.code != 200 || r.body["user"].(map[string]any)["role"] != "moderator" {
		t.Errorf("/api/me role: %d %v", r.code, r.body["user"])
	}
}
