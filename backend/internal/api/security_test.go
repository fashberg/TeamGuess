package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// session creates a session directly (without the login flow).
func (e *manualEnv) session(tn store.Tenant, uid uuid.UUID, role, email string) *http.Cookie {
	e.t.Helper()
	w := httptest.NewRecorder()
	if err := e.s.Sessions.Create(context.Background(), w, auth.Principal{UserID: uid, TenantID: tn.ID, Role: role, Email: email}); err != nil {
		e.t.Fatal(err)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	e.t.Fatal("kein Cookie")
	return nil
}

// raw: request with arbitrary headers, returns the recorder.
func (e *manualEnv) raw(method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = e.ip
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func TestSMTPSettings(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	// Back up and restore the existing setting of the development DB
	prev, prevErr := store.GetPlatformSetting(ctx, e.s.DB.Sys, smtpSettingKey)
	t.Cleanup(func() {
		if prevErr == nil {
			_ = store.SetPlatformSetting(ctx, e.s.DB.Sys, smtpSettingKey, prev)
		} else {
			_, _ = e.s.DB.Sys.Exec(ctx, `DELETE FROM platform_settings WHERE key=$1`, smtpSettingKey)
		}
	})
	_, _ = e.s.DB.Sys.Exec(ctx, `DELETE FROM platform_settings WHERE key=$1`, smtpSettingKey)
	dyn := mailer.NewDynamic(config.SMTP{}, false, e.s.LoadSMTP)
	e.s.Mailer = dyn

	tn := e.tenant(store.TenantActive, false)
	adminEmail := "ta." + uuid.NewString()[:6] + "@corp.test"
	ta := e.session(tn, e.user(tn, adminEmail, store.RoleTenantAdmin), store.RoleTenantAdmin, adminEmail)
	superEmail := "sa." + uuid.NewString()[:6] + "@corp.test"
	sa := e.session(tn, e.user(tn, superEmail, store.RoleSuperAdmin), store.RoleSuperAdmin, superEmail)

	for _, c := range []struct{ m, p string }{{"GET", "/api/admin/smtp"}, {"PUT", "/api/admin/smtp"}, {"POST", "/api/admin/smtp/test"}} {
		if r := e.do(c.m, c.p, map[string]any{"host": "x"}, ta); r.code != 403 {
			t.Errorf("tenant admin %s %s: %d", c.m, c.p, r.code)
		}
	}
	if r := e.do("GET", "/api/admin/smtp", nil, sa); r.code != 200 || r.body["source"] != "none" {
		t.Fatalf("get empty: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/smtp", map[string]any{"enabled": true, "host": "localhost", "port": 70000, "from": "a@b.de"}, sa); r.code != 400 ||
		r.body["error"] != "invalid_smtp" || r.body["field"] != "port" {
		t.Errorf("invalid port: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/smtp", map[string]any{"enabled": true, "host": "localhost", "from": "kaputt"}, sa); r.body["field"] != "from" {
		t.Errorf("invalid from: %v", r.body)
	}
	const pw = "geheimes-smtp-passwort"
	// user name without password (none stored yet) → password is required
	noPw := map[string]any{"enabled": true, "host": "localhost", "port": 1025, "user": "mailer", "from": "TeamGuess <noreply@teamguess.local>", "tls": "none"}
	if r := e.do("PUT", "/api/admin/smtp", noPw, sa); r.code != 400 || r.body["field"] != "password" {
		t.Errorf("user without password: %d %v", r.code, r.body)
	}
	in := map[string]any{"enabled": true, "host": "localhost", "port": 1025, "user": "mailer", "password": pw,
		"from": "TeamGuess <noreply@teamguess.local>", "tls": "none"}
	w := e.raw("PUT", "/api/admin/smtp", mustJSON(in), map[string]string{"Content-Type": "application/json"}, sa)
	if w.Code != 200 || strings.Contains(w.Body.String(), pw) || strings.Contains(w.Body.String(), "passwordEnc") {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	w = e.raw("GET", "/api/admin/smtp", "", nil, sa)
	var got struct {
		Settings smtpView `json:"settings"`
		Source   string   `json:"source"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.Source != "db" || !got.Settings.HasPassword || got.Settings.Port != 1025 || got.Settings.TLS != "none" ||
		strings.Contains(w.Body.String(), pw) {
		t.Errorf("get: %s", w.Body)
	}
	raw, _ := store.GetPlatformSetting(ctx, e.s.DB.Sys, smtpSettingKey)
	if strings.Contains(string(raw), pw) {
		t.Error("Passwort im Klartext gespeichert")
	}
	if cfg, ok, err := e.s.LoadSMTP(ctx); err != nil || !ok || cfg.Password != pw {
		t.Errorf("LoadSMTP: %v %v %q", ok, err, cfg.Password)
	}
	// Without a password field it is kept; "" with a user name is rejected; an empty user name = no login (password dropped)
	delete(in, "password")
	if r := e.do("PUT", "/api/admin/smtp", in, sa); r.code != 200 || r.body["settings"].(map[string]any)["hasPassword"] != true {
		t.Errorf("keep password: %v", r.body)
	}
	in["password"] = ""
	if r := e.do("PUT", "/api/admin/smtp", in, sa); r.code != 400 || r.body["field"] != "password" {
		t.Errorf("empty password with user: %d %v", r.code, r.body)
	}
	delete(in, "password")
	in["user"] = ""
	if r := e.do("PUT", "/api/admin/smtp", in, sa); r.code != 200 || r.body["settings"].(map[string]any)["hasPassword"] != false {
		t.Errorf("no user → no login: %v", r.body)
	}
	// Test send (Mailpit on localhost:1025, if available)
	r := e.do("POST", "/api/admin/smtp/test", map[string]string{"to": "smtp-test@teamguess.local"}, sa)
	if r.code != 200 || r.body["source"] != "db" {
		t.Fatalf("test: %d %v", r.code, r.body)
	}
	if r.body["ok"] != true && !strings.Contains(r.body["error"].(string), "verbinden") {
		t.Errorf("test send: %v", r.body)
	}
	// Disabled → env (empty here) → none
	in["enabled"] = false
	if r := e.do("PUT", "/api/admin/smtp", in, sa); r.body["source"] != "none" {
		t.Errorf("disabled: %v", r.body)
	}
	if r := e.do("POST", "/api/admin/smtp/test", nil, sa); r.body["ok"] != false {
		t.Errorf("test without config: %v", r.body)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCSRFAndHeaders(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "csrf." + uuid.NewString()[:6] + "@corp.test"
	sess := e.session(tn, e.user(tn, email, store.RolePlayer), store.RolePlayer, email)
	jsonHdr := func(extra map[string]string) map[string]string {
		h := map[string]string{"Content-Type": "application/json"}
		for k, v := range extra {
			h[k] = v
		}
		return h
	}
	body := `{"theme":"dark"}`
	if w := e.raw("PUT", "/api/settings", body, jsonHdr(map[string]string{"Sec-Fetch-Site": "cross-site"}), sess); w.Code != 403 {
		t.Errorf("cross-site: %d", w.Code)
	}
	if w := e.raw("PUT", "/api/settings", body, jsonHdr(map[string]string{"Origin": "https://evil.test"}), sess); w.Code != 403 {
		t.Errorf("foreign origin: %d", w.Code)
	}
	if w := e.raw("PUT", "/api/settings", body, map[string]string{"Content-Type": "text/plain"}, sess); w.Code != 415 {
		t.Errorf("text/plain: %d", w.Code)
	}
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "same-origin"}, {"Origin": "http://app.test"}, {}} {
		if w := e.raw("PUT", "/api/settings", body, jsonHdr(h), sess); w.Code == 403 || w.Code == 415 {
			t.Errorf("allowed %v: %d %s", h, w.Code, w.Body)
		}
	}
	w := e.raw("GET", "/api/me", "", nil, sess)
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("headers: %v", w.Header())
	}
}

func TestGatedAssets(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "asset." + uuid.NewString()[:6] + "@corp.test"
	sess := e.session(tn, e.user(tn, email, store.RoleEmployee), store.RoleEmployee, email)
	for _, p := range []string{"/api/media/audio/correct.mp3", "/api/about/sbom"} {
		if w := e.raw("GET", p, "", nil); w.Code != 401 {
			t.Errorf("%s ohne Login: %d", p, w.Code)
		}
	}
	w := e.raw("GET", "/api/media/audio/correct.mp3", "", map[string]string{"Range": "bytes=0-99"}, sess)
	if w.Code != 206 || w.Header().Get("Content-Type") != "audio/mpeg" || w.Body.Len() != 100 ||
		!strings.HasPrefix(w.Header().Get("Cache-Control"), "private") {
		t.Errorf("audio: %d %v", w.Code, w.Header())
	}
	if w := e.raw("GET", "/api/media/audio/..%2Fsbom.json", "", nil, sess); w.Code != 404 {
		t.Errorf("traversal: %d", w.Code)
	}
	w = e.raw("GET", "/api/about/sbom", "", nil, sess)
	var sb struct {
		Npm []any `json:"npm"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sb) != nil || len(sb.Npm) == 0 {
		t.Errorf("sbom: %d", w.Code)
	}
}

func TestDisabledAccountLosesSession(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "off." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RolePlayer)
	sess := e.session(tn, uid, store.RolePlayer, email)
	if r := e.do("GET", "/api/settings", nil, sess); r.code != 200 {
		t.Fatalf("before: %d", r.code)
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET account_enabled=false WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	e.s.userMu.Lock()
	delete(e.s.activeCache, uid) // otherwise the lockout only applies after 30 s
	e.s.userMu.Unlock()
	if r := e.do("GET", "/api/settings", nil, sess); r.code != 401 || r.body["error"] != "account_disabled" {
		t.Errorf("disabled: %d %v", r.code, r.body)
	}
	if n, _ := e.s.RDB.Exists(context.Background(), "sess:"+sess.Value).Result(); n != 0 {
		t.Error("Session nicht gelöscht")
	}
}

func TestSessionAbsoluteLifetime(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "old." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RolePlayer)
	w := httptest.NewRecorder()
	old := time.Now().Add(-auth.MaxSessionAge - time.Hour).Unix()
	if err := e.s.Sessions.Create(context.Background(), w, auth.Principal{UserID: uid, TenantID: tn.ID, Role: store.RolePlayer, LoginAt: old}); err != nil {
		t.Fatal(err)
	}
	if r := e.do("GET", "/api/settings", nil, w.Result().Cookies()[0]); r.code != 401 {
		t.Errorf("abgelaufene Session: %d", r.code)
	}
}

// TestLocalLoginChooseTenantNeedsPassword: tenant selection only after a correct password.
func TestLocalLoginChooseTenantNeedsPassword(t *testing.T) {
	e := newManualEnv(t)
	email := "multi." + uuid.NewString()[:6] + "@corp.test"
	hash, _ := bcrypt.GenerateFromPassword([]byte("richtig-richtig"), bcrypt.MinCost)
	var tenants []store.Tenant
	for i := 0; i < 2; i++ {
		tn := e.tenant(store.TenantActive, false)
		uid := e.user(tn, email, store.RolePlayer)
		if err := store.SetPassword(context.Background(), e.s.DB.Sys, uid, string(hash), ""); err != nil {
			t.Fatal(err)
		}
		tenants = append(tenants, tn)
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "falsch-falsch"}); r.code != 401 {
		t.Errorf("wrong password must not reveal tenants: %d %v", r.code, r.body)
	}
	r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "richtig-richtig"})
	if r.code != 409 || r.body["error"] != "choose_tenant" || len(r.body["tenants"].([]any)) != 2 {
		t.Errorf("choose_tenant: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "richtig-richtig", "tenant": tenants[0].Slug}); r.body["ok"] != true {
		t.Errorf("login: %d %v", r.code, r.body)
	}
}

func TestDiscoverDomainOnly(t *testing.T) {
	e := newManualEnv(t)
	e.s.Entra = auth.NewEntra("", "", "", e.s.RDB)
	tn := e.tenant(store.TenantActive, false, "disc-"+uuid.NewString()[:6]+".test")
	email := "known@elsewhere-" + uuid.NewString()[:6] + ".test"
	e.user(tn, email, store.RolePlayer)
	if r := e.do("POST", "/api/auth/discover", map[string]string{"email": email}); len(r.body["tenants"].([]any)) != 0 {
		t.Errorf("discover verrät bekannte Adresse: %v", r.body)
	}
	if r := e.do("POST", "/api/auth/discover", map[string]string{"email": "x@" + tn.EmailDomains[0]}); len(r.body["tenants"].([]any)) != 1 {
		t.Errorf("domain: %v", r.body)
	}
}

func TestSSOSaveSuperOnly(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "ssota." + uuid.NewString()[:6] + "@corp.test"
	ta := e.session(tn, e.user(tn, email, store.RoleTenantAdmin), store.RoleTenantAdmin, email)
	for _, body := range []map[string]any{
		{"entraTenantId": uuid.NewString(), "graphClientId": "x", "graphClientSecret": "y"},
		{"allowSelfSignup": true},
	} {
		if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String()+"/sso", body, ta); r.code != 403 || r.body["error"] != "super_admin_only" {
			t.Errorf("%v: %d %v", body, r.code, r.body)
		}
	}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String()+"/sso", map[string]any{}, ta); r.code != 200 {
		t.Errorf("unchanged: %d %v", r.code, r.body)
	}
}

func TestTenantAIProviderSuperOnly(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "aita." + uuid.NewString()[:6] + "@corp.test"
	ta := e.session(tn, e.user(tn, email, store.RoleTenantAdmin), store.RoleTenantAdmin, email)
	for _, body := range []map[string]any{
		{"override": true, "provider": "local", "endpoint": "http://169.254.169.254/v1"},
		{"apiKey": "sk-x"},
	} {
		if r := e.do("PUT", "/api/admin/ai?scope=tenant", body, ta); r.code != 403 || r.body["error"] != "provider_super_only" {
			t.Errorf("%v: %d %v", body, r.code, r.body)
		}
	}
	if r := e.do("PUT", "/api/admin/ai?scope=tenant", map[string]any{"enabled": true, "strictness": "high"}, ta); r.code != 200 {
		t.Errorf("policy: %d %v", r.code, r.body)
	}
}

func TestVerifiedLogin(t *testing.T) {
	tn := store.Tenant{EmailDomains: []string{"corp.test"}}
	cases := []struct {
		c    auth.Claims
		want string
	}{
		{auth.Claims{PreferredUsername: "Anna@Corp.test"}, "anna@corp.test"},
		{auth.Claims{PreferredUsername: "anna@evil.test", Email: "boss@corp.test"}, ""}, // email without xms_edov
		{auth.Claims{PreferredUsername: "anna@evil.test", Email: "boss@corp.test", XmsEdov: true}, "boss@corp.test"},
		{auth.Claims{Email: "boss@other.test", XmsEdov: true}, ""},
	}
	for _, c := range cases {
		if got := verifiedLogin(tn, c.c); got != c.want {
			t.Errorf("%+v: %q, want %q", c.c, got, c.want)
		}
	}
	var cl auth.Claims
	_ = json.Unmarshal([]byte(`{"xms_edov":"1"}`), &cl)
	if !cl.XmsEdov {
		t.Error("xms_edov als String")
	}
}

func TestValidPassword(t *testing.T) {
	for pw, want := range map[string]string{"kurz": "password_too_short", "Password123": "password_too_common",
		"aaaaaaaaaaaa": "password_too_common", strings.Repeat("x", 40) + strings.Repeat("y", 40): "password_too_long",
		"pferd-batterie-heftklammer": ""} {
		if got := validPassword(pw); got != want {
			t.Errorf("%q: %q, want %q", pw, got, want)
		}
	}
}
