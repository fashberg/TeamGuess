package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// storedSession reads the stored principal and the remaining Redis TTL of a session cookie.
func (e *manualEnv) storedSession(c *http.Cookie) (auth.Principal, time.Duration) {
	e.t.Helper()
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	p, err := e.s.Sessions.Load(context.Background(), r)
	if err != nil {
		e.t.Fatalf("session: %v", err)
	}
	ttl, _ := e.s.RDB.TTL(context.Background(), "sess:"+c.Value).Result()
	return p, ttl
}

// setPassword stores a password with the given class ("" = legacy).
func (e *manualEnv) setPassword(uid uuid.UUID, pw, strength string) {
	e.t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err := store.SetPassword(context.Background(), e.s.DB.Sys, uid, string(hash), strength); err != nil {
		e.t.Fatal(err)
	}
}

func (e *manualEnv) strengthOf(uid uuid.UUID) string {
	e.t.Helper()
	c, err := store.GetCredential(context.Background(), e.s.DB.Sys, uid)
	if err != nil {
		e.t.Fatal(err)
	}
	if c.PasswordStrength == nil {
		return ""
	}
	return *c.PasswordStrength
}

func expiresAt(t *testing.T, v any) time.Time {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("sessionExpiresAt: %v", v)
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func lastPIN(t *testing.T, e *manualEnv, n int) string {
	t.Helper()
	m := e.mail.wait(t, n)
	sub := mtPinRe.FindStringSubmatch(m.Text)
	if sub == nil {
		t.Fatalf("no code in mail: %s", m.Text)
	}
	return sub[1]
}

func TestSessionLevels(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	email := "lvl." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RolePlayer)
	base := auth.Principal{UserID: uid, TenantID: tn.ID, Role: store.RolePlayer, Email: email}

	// email session: 7 days absolute from the login, never renewed beyond
	p := base
	p.AuthLevel, p.LoginAt = auth.LevelEmail, time.Now().Add(-6*24*time.Hour).Unix()
	c := e.sessionP(p)
	sp, ttl := e.storedSession(c)
	if ttl > 24*time.Hour+time.Minute || ttl < 23*time.Hour {
		t.Errorf("email session ttl after 6 days: %v", ttl)
	}
	if want := time.Unix(p.LoginAt, 0).Add(auth.EmailSessionAge); sp.SessionExpiresAt() == nil || !sp.SessionExpiresAt().Equal(want) {
		t.Errorf("expiry: %v, want %v", sp.SessionExpiresAt(), want)
	}
	if r := e.do("GET", "/api/me", nil, c); r.code != 200 || r.body["security"] == nil {
		t.Fatalf("me: %d %v", r.code, r.body["security"])
	} else if sec := r.body["security"].(map[string]any); sec["level"] != "none" ||
		!expiresAt(t, sec["sessionExpiresAt"]).Equal(time.Unix(p.LoginAt, 0).Add(auth.EmailSessionAge)) {
		t.Errorf("me security: %v", sec)
	}
	p.LoginAt = time.Now().Add(-auth.EmailSessionAge - time.Minute).Unix()
	if r := e.do("GET", "/api/me", nil, e.sessionP(p)); r.code != 401 {
		t.Errorf("email session after 7 days: %d", r.code)
	}
	// a forged/old email session without ExpiresAt still ends 7 days after the login
	p.ExpiresAt = 0
	p.LoginAt = time.Now().Add(-8 * 24 * time.Hour).Unix()
	if r := e.do("GET", "/api/me", nil, e.sessionP(p)); r.code != 401 {
		t.Errorf("email session without expiry: %d", r.code)
	}

	// long session: no absolute limit, sliding one year, cookie renewed after a week
	p = base
	p.AuthLevel, p.LoginAt = auth.LevelLong, time.Now().Add(-400*24*time.Hour).Unix()
	c = e.sessionP(p)
	if _, ttl := e.storedSession(c); ttl < 364*24*time.Hour {
		t.Errorf("long ttl: %v", ttl)
	}
	if r := e.do("GET", "/api/me", nil, c); r.code != 200 || r.body["security"].(map[string]any)["sessionExpiresAt"] != nil {
		t.Errorf("long session after 400 days: %d %v", r.code, r.body["security"])
	}
	raw, _ := e.s.RDB.Get(context.Background(), "sess:"+c.Value).Result()
	e.s.RDB.Set(context.Background(), "sess:"+c.Value, strings.Replace(raw, `"cookieAt":`, `"cookieAt":1,"x":`, 1), time.Hour)
	if r := e.do("GET", "/api/me", nil, c); r.code != 200 || len(r.cookies) == 0 || r.cookies[0].MaxAge < 364*24*3600 {
		t.Errorf("cookie not renewed: %d %v", r.code, r.cookies)
	}
	// the person's session index outlives a shorter session created later
	e.sessionP(base)
	if ttl, _ := e.s.RDB.TTL(context.Background(), "usess:"+uid.String()).Result(); ttl < 364*24*time.Hour {
		t.Errorf("index ttl shortened: %v", ttl)
	}

	// standard sessions unchanged (30 days absolute)
	p = base
	p.LoginAt = time.Now().Add(-auth.MaxSessionAge - time.Hour).Unix()
	if r := e.do("GET", "/api/me", nil, e.sessionP(p)); r.code != 401 {
		t.Errorf("standard session after 30 days: %d", r.code)
	}

	// promoted to admin during a long session: the standard absolute lifetime applies
	adm := e.user(tn, "lvladm."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	p = auth.Principal{UserID: adm, TenantID: tn.ID, Role: store.RoleTenantAdmin, AuthLevel: auth.LevelLong,
		LoginAt: time.Now().Add(-40 * 24 * time.Hour).Unix()}
	if r := e.do("GET", "/api/me", nil, e.sessionP(p)); r.code != 401 {
		t.Errorf("admin long session after 40 days: %d", r.code)
	}
}

// TestInviteAcceptModes: personal invitation → "play now" (email-only session) or a password (long session).
func TestInviteAcceptModes(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	adminID := e.user(tn, "adm-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	admin := e.sessionFor(tn, adminID, store.RoleTenantAdmin)
	invite := func(name string) (uuid.UUID, string, string) {
		email := name + "-" + uuid.NewString()[:6] + "@corp.test"
		r := e.do("POST", "/api/admin/users", personBody(name, email, "player", true), admin.cookies...)
		if r.code != 201 || r.body["invited"] != true {
			t.Fatalf("create: %d %v", r.code, r.body)
		}
		return uuid.MustParse(r.body["user"].(map[string]any)["id"].(string)), email, e.inviteToken(e.mail.count())
	}

	// play now
	uid, email, tok := invite("paul")
	if r := e.do("GET", "/api/auth/invite/"+tok, nil); r.code != 200 || r.body["playAvailable"] != true {
		t.Fatalf("get: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/invite/"+tok, map[string]string{"mode": "nonsense"}); r.code != 400 {
		t.Errorf("bad mode: %d %v", r.code, r.body)
	}
	r := e.do("POST", "/api/auth/invite/"+tok, map[string]string{"mode": "play"})
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("play: %d %v", r.code, r.body)
	}
	if at := expiresAt(t, r.body["sessionExpiresAt"]); at.Sub(time.Now()) < 6*24*time.Hour || at.Sub(time.Now()) > 7*24*time.Hour+time.Minute {
		t.Errorf("play expiry: %v", at)
	}
	play := mtSession(t, r)
	if p, _ := e.storedSession(play); p.AuthLevel != auth.LevelEmail {
		t.Errorf("play level: %q", p.AuthLevel)
	}
	if _, err := store.GetCredential(ctx, e.s.DB.Sys, uid); err == nil {
		t.Error("play set a password")
	}
	if v, _ := store.VerifiedEmail(ctx, e.s.DB.Sys, uid); !strings.EqualFold(v, email) {
		t.Errorf("email not verified: %q", v)
	}
	if r := e.do("POST", "/api/auth/invite/"+tok, map[string]string{"mode": "play"}); r.code != 410 {
		t.Errorf("single use: %d %v", r.code, r.body)
	}
	sec := e.do("GET", "/api/me/security", nil, play)
	if sec.body["level"] != "none" || sec.body["sessionLevel"] != "email" || sec.body["reauthRequired"] != false ||
		sec.body["hasPassword"] != false || sec.body["passkeyCount"] != float64(0) {
		t.Errorf("security after play: %v", sec.body)
	}
	// fresh session: may set the first password; a strong one upgrades the session
	if r := e.do("POST", "/api/me/password/check", map[string]string{"password": "paul12345678"}, play); r.code != 200 || r.body["strength"] != "weak" {
		t.Errorf("check with name: %d %v", r.code, r.body)
	}
	r = e.do("PUT", "/api/me/password", map[string]string{"password": "korrekt Pferd Batterie"}, play)
	if r.code != 200 || r.body["strength"] != "strong" || r.body["level"] != "strong" || r.body["sessionExpiresAt"] != nil {
		t.Fatalf("set password: %d %v", r.code, r.body)
	}
	if p, ttl := e.storedSession(play); p.AuthLevel != auth.LevelLong || ttl < 364*24*time.Hour {
		t.Errorf("not upgraded: %q %v", p.AuthLevel, ttl)
	}
	if e.strengthOf(uid) != "strong" {
		t.Errorf("stored class: %q", e.strengthOf(uid))
	}

	// password (weak): the link proves the address → long session; stored class weak
	uid2, email2, tok2 := invite("wanda")
	r = e.do("POST", "/api/auth/invite/"+tok2, map[string]string{"mode": "password", "password": "hallo12345"})
	if r.code != 200 || r.body["sessionExpiresAt"] != nil {
		t.Fatalf("weak password accept: %d %v", r.code, r.body)
	}
	if p, _ := e.storedSession(mtSession(t, r)); p.AuthLevel != auth.LevelLong {
		t.Errorf("weak invite level: %q", p.AuthLevel)
	}
	if e.strengthOf(uid2) != "weak" {
		t.Errorf("weak class: %q", e.strengthOf(uid2))
	}
	// login with the weak password needs an email code every time
	mails := e.mail.count()
	r = e.do("POST", "/api/auth/local/login", map[string]string{"login": email2, "password": "hallo12345", "tenant": tn.Slug})
	if r.code != 202 || r.body["codeRequired"] != true || r.body["challenge"] == nil {
		t.Fatalf("weak login: %d %v", r.code, r.body)
	}
	for _, c := range r.cookies {
		if c.Name == auth.CookieName && c.Value != "" {
			t.Fatal("session before the code")
		}
	}
	challenge := r.body["challenge"].(string)
	pin := lastPIN(t, e, mails+1)
	if m := e.mail.wait(t, mails+1); m.To != email2 || strings.Contains(m.Text, "token=") {
		t.Errorf("code mail: %+v", m)
	}
	wrong := "000000"
	if pin == wrong {
		wrong = "111111"
	}
	if r := e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": challenge, "pin": wrong}); r.code != 401 ||
		r.body["attemptsLeft"] != float64(4) {
		t.Errorf("wrong code: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": "nope", "pin": pin}); r.code != 410 {
		t.Errorf("unknown challenge: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": challenge, "pin": pin})
	if r.code != 200 || r.body["ok"] != true || r.body["sessionExpiresAt"] != nil {
		t.Fatalf("code login: %d %v", r.code, r.body)
	}
	if p, _ := e.storedSession(mtSession(t, r)); p.AuthLevel != auth.LevelLong {
		t.Errorf("weak+code level: %q", p.AuthLevel)
	}
	if r := e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": challenge, "pin": pin}); r.code != 410 {
		t.Errorf("code reuse: %d %v", r.code, r.body)
	}
	// attempts per challenge are limited
	r = e.do("POST", "/api/auth/local/login", map[string]string{"login": email2, "password": "hallo12345", "tenant": tn.Slug})
	challenge = r.body["challenge"].(string)
	pin = lastPIN(t, e, e.mail.count())
	wrong = "000000"
	if pin == wrong {
		wrong = "111111"
	}
	for i := 0; i < emailMaxTries; i++ {
		e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": challenge, "pin": wrong})
	}
	if r := e.do("POST", "/api/auth/local/login/code", map[string]string{"challenge": challenge, "pin": pin}); r.code == 200 {
		t.Errorf("code accepted after %d wrong attempts", emailMaxTries)
	}
	// wrong codes count toward the account lockout (like wrong TOTP codes)
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email2, "password": "hallo12345", "tenant": tn.Slug}); r.code != 423 {
		t.Errorf("not locked after wrong codes: %d %v", r.code, r.body)
	}
	_ = store.ResetLoginFailures(ctx, e.s.DB.Sys, uid2)
	// wrong password: same generic answer as always (no code, no hint about the class)
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email2, "password": "falsch-falsch", "tenant": tn.Slug}); r.code != 401 ||
		r.body["error"] != "invalid_credentials" {
		t.Errorf("wrong password: %d %v", r.code, r.body)
	}

	// medium/strong password: password alone, long session
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "korrekt Pferd Batterie", "tenant": tn.Slug}); r.code != 200 ||
		r.body["ok"] != true {
		t.Fatalf("strong login: %d %v", r.code, r.body)
	} else if p, _ := e.storedSession(mtSession(t, r)); p.AuthLevel != auth.LevelLong {
		t.Errorf("strong level: %q", p.AuthLevel)
	}

	// admin invitations: no "play now"
	adm2 := e.user(tn, "adm2-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	if r := e.do("POST", "/api/admin/users/"+adm2.String()+"/invite", nil, admin.cookies...); r.code != 200 {
		t.Fatalf("invite admin: %d %v", r.code, r.body)
	}
	admTok := e.inviteToken(e.mail.count())
	if r := e.do("GET", "/api/auth/invite/"+admTok, nil); r.body["playAvailable"] != false {
		t.Errorf("admin invite: %v", r.body)
	}
	if r := e.do("POST", "/api/auth/invite/"+admTok, map[string]string{"mode": "play"}); r.code != 400 || r.body["error"] != "password_required" {
		t.Errorf("admin play: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/auth/invite/"+admTok, nil); r.code != 200 {
		t.Errorf("refused play used up the admin invite: %d %v", r.code, r.body)
	}
}

// TestLegacyPasswordClassification: passwords without a class are classified at the next successful login.
func TestLegacyPasswordClassification(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	weakEmail := "legw." + uuid.NewString()[:6] + "@corp.test"
	weak := e.user(tn, weakEmail, store.RolePlayer)
	e.setPassword(weak, "qwertz12345", "")
	strongEmail := "legs." + uuid.NewString()[:6] + "@corp.test"
	strong := e.user(tn, strongEmail, store.RolePlayer)
	e.setPassword(strong, "x7#Kp!2vQz9@Lm", "")

	// until then: medium (no behaviour change)
	if r := e.do("GET", "/api/me/security", nil, e.session(tn, weak, store.RolePlayer, weakEmail)); r.body["passwordStrength"] != "medium" ||
		r.body["level"] != "medium" {
		t.Errorf("legacy security: %v", r.body)
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": weakEmail, "password": "falsch-falsch", "tenant": tn.Slug}); r.code != 401 {
		t.Errorf("wrong password: %d", r.code)
	}
	if e.strengthOf(weak) != "" {
		t.Error("classified without a correct password")
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": weakEmail, "password": "qwertz12345", "tenant": tn.Slug}); r.code != 202 ||
		r.body["codeRequired"] != true {
		t.Errorf("legacy weak login: %d %v", r.code, r.body)
	}
	if e.strengthOf(weak) != "weak" {
		t.Errorf("legacy weak class: %q", e.strengthOf(weak))
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": strongEmail, "password": "x7#Kp!2vQz9@Lm", "tenant": tn.Slug}); r.code != 200 {
		t.Errorf("legacy strong login: %d %v", r.code, r.body)
	}
	if e.strengthOf(strong) != "strong" {
		t.Errorf("legacy strong class: %q", e.strengthOf(strong))
	}
}

// TestLoginLevelsAdminAndTOTPUnchanged: admins keep password + TOTP and standard sessions; a weak password with TOTP
// needs no email code.
func TestLoginLevelsAdminAndTOTPUnchanged(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)

	admEmail := "ladm." + uuid.NewString()[:6] + "@corp.test"
	adm := e.user(tn, admEmail, store.RoleTenantAdmin)
	e.setPassword(adm, "hallo12345", "weak")
	r := e.do("POST", "/api/auth/local/login", map[string]string{"login": admEmail, "password": "hallo12345", "tenant": tn.Slug})
	if r.code != 200 || r.body["stage"] != "enroll" || r.body["codeRequired"] != nil {
		t.Fatalf("admin weak login: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/auth/local/totp", map[string]string{"challenge": r.body["challenge"].(string),
		"code": auth.TOTPCode(r.body["secret"].(string), time.Now())})
	if r.code != 200 {
		t.Fatalf("admin totp: %d %v", r.code, r.body)
	}
	if p, _ := e.storedSession(mtSession(t, r)); p.AuthLevel != "" {
		t.Errorf("admin session level: %q", p.AuthLevel)
	}
	if r.body["sessionExpiresAt"] == nil {
		t.Error("admin session without absolute end")
	}

	// player with TOTP and a weak password: password + TOTP (MFA), no email code, long session
	plEmail := "ltotp." + uuid.NewString()[:6] + "@corp.test"
	pl := e.user(tn, plEmail, store.RolePlayer)
	e.setPassword(pl, "hallo12345", "weak")
	sec := auth.NewTOTPSecret()
	enc, _ := e.s.Box.Encrypt(sec)
	if err := store.EnableTOTP(ctx, e.s.DB.Sys, pl, enc); err != nil {
		t.Fatal(err)
	}
	mails := e.mail.count()
	r = e.do("POST", "/api/auth/local/login", map[string]string{"login": plEmail, "password": "hallo12345", "tenant": tn.Slug})
	if r.code != 200 || r.body["stage"] != "totp" {
		t.Fatalf("totp player login: %d %v", r.code, r.body)
	}
	r = e.do("POST", "/api/auth/local/totp", map[string]string{"challenge": r.body["challenge"].(string), "code": auth.TOTPCode(sec, time.Now())})
	if p, _ := e.storedSession(mtSession(t, r)); p.AuthLevel != auth.LevelLong {
		t.Errorf("totp player level: %q", p.AuthLevel)
	}
	if e.mail.count() != mails {
		t.Error("email code sent despite TOTP")
	}
	if r := e.do("GET", "/api/me/security", nil, mtSession(t, r)); r.body["level"] != "secure" || r.body["totp"] != true {
		t.Errorf("totp security: %v", r.body)
	}

	// an email session can never be created for an admin through the login paths
	e.mail.mu.Lock()
	e.mail.msgs = nil
	e.mail.mu.Unlock()
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": admEmail})
	pin := lastPIN(t, e, 1)
	v := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": admEmail, "pin": pin})
	if v.code != 200 || v.body["playAvailable"] != false {
		t.Fatalf("admin verify: %d %v", v.code, v.body)
	}
	if r := e.do("POST", "/api/auth/email/password", map[string]string{"setup": v.body["setup"].(string), "mode": "play"}); r.code != 400 ||
		r.body["error"] != "password_required" {
		t.Errorf("admin play: %d %v", r.code, r.body)
	}
}

// TestGeneralInviteNeedsVerification: self-registration / general invite links continue only after the email code;
// then "play now" or a password.
func TestGeneralInviteNeedsVerification(t *testing.T) {
	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, true, "corp.test")
	email := "new." + uuid.NewString()[:6] + "@corp.test"

	// no setup token without the code
	if r := e.do("POST", "/api/auth/email/password", map[string]string{"setup": "forged", "mode": "play"}); r.code != 410 ||
		r.body["error"] != "setup_expired" {
		t.Errorf("forged setup: %d %v", r.code, r.body)
	}
	e.do("POST", "/api/auth/email/start", map[string]string{"tenant": tn.Slug, "email": email})
	pin := lastPIN(t, e, 1)
	v := e.do("POST", "/api/auth/email/verify", map[string]string{"tenant": tn.Slug, "email": email, "pin": pin})
	if v.code != 200 || v.body["playAvailable"] != true || v.body["hasPassword"] != false {
		t.Fatalf("verify: %d %v", v.code, v.body)
	}
	setup := v.body["setup"].(string)
	if r := e.do("POST", "/api/auth/password/check", map[string]string{"password": "korrekt Pferd Batterie", "setup": setup}); r.code != 200 ||
		r.body["strength"] != "strong" || r.body["policy"] != nil {
		t.Errorf("public check: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/password/check", map[string]string{"password": "kurz"}); r.body["strength"] != "weak" ||
		r.body["policy"] != "password_too_short" {
		t.Errorf("public check short: %v", r.body)
	}
	r := e.do("POST", "/api/auth/email/password", map[string]string{"setup": setup, "mode": "play"})
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("play: %d %v", r.code, r.body)
	}
	sess := mtSession(t, r)
	if p, _ := e.storedSession(sess); p.AuthLevel != auth.LevelEmail {
		t.Errorf("level: %q", p.AuthLevel)
	}
	if r := e.do("POST", "/api/auth/email/password", map[string]string{"setup": setup, "mode": "play"}); r.code != 410 {
		t.Errorf("setup reuse: %d", r.code)
	}

	// an older email session must confirm an email code before setting the first password
	var uid uuid.UUID
	if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT id FROM users WHERE tenant_id=$1 AND lower(email)=$2`, tn.ID, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	old := e.sessionP(auth.Principal{UserID: uid, TenantID: tn.ID, Role: store.RolePlayer, Email: email, AuthLevel: auth.LevelEmail,
		LoginAt: time.Now().Add(-2 * 24 * time.Hour).Unix()})
	if r := e.do("GET", "/api/me/security", nil, old); r.body["reauthRequired"] != true {
		t.Errorf("reauthRequired: %v", r.body)
	}
	if r := e.do("PUT", "/api/me/password", map[string]string{"password": "korrekt Pferd Batterie"}, old); r.code != 403 || r.body["error"] != "reauth_required" {
		t.Fatalf("old session: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/passkeys/register/start", nil, old); r.code != 403 || r.body["error"] != "reauth_required" {
		t.Errorf("passkey in old email session: %d %v", r.code, r.body)
	}
	n := e.mail.count()
	if r := e.do("POST", "/api/me/reauth/start", nil, old); r.code != 200 {
		t.Fatalf("reauth start: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/reauth/verify", map[string]string{"pin": "12345"}, old); r.code != 401 {
		t.Errorf("reauth bad pin: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/reauth/verify", map[string]string{"pin": lastPIN(t, e, n+1)}, sess); r.code != 410 {
		t.Errorf("code of another session: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/me/reauth/verify", map[string]string{"pin": lastPIN(t, e, n+1)}, old); r.code != 200 {
		t.Fatalf("reauth verify: %d %v", r.code, r.body)
	}
	// a weak password is stored but keeps the email session
	r = e.do("PUT", "/api/me/password", map[string]string{"password": "hallo12345"}, old)
	if r.code != 200 || r.body["strength"] != "weak" || r.body["sessionExpiresAt"] == nil {
		t.Fatalf("weak set: %d %v", r.code, r.body)
	}
	if p, _ := e.storedSession(old); p.AuthLevel != auth.LevelEmail {
		t.Errorf("weak password upgraded the session: %q", p.AuthLevel)
	}

	// sign out everywhere
	if r := e.do("POST", "/api/me/logout-everywhere", nil, old); r.code != 200 {
		t.Fatalf("logout everywhere: %d %v", r.code, r.body)
	}
	for _, c := range []*http.Cookie{old, sess} {
		if r := e.do("GET", "/api/me", nil, c); r.code != 401 {
			t.Errorf("session survived: %d", r.code)
		}
	}
}

// TestPasskeyUpgradesEmailSession: a passkey registered in a fresh email session upgrades it.
func TestPasskeyUpgradesEmailSession(t *testing.T) {
	e := newSubEnv(t)
	tn := e.tenant(store.TenantActive, false)
	host := tn.Slug + "." + testBase
	email := "pkup." + uuid.NewString()[:6] + "@corp.test"
	uid := e.user(tn, email, store.RolePlayer)
	sess := e.sessionP(auth.Principal{UserID: uid, TenantID: tn.ID, Role: store.RolePlayer, Email: email, AuthLevel: auth.LevelEmail})
	r := e.registerPasskey(newSoftAuthenticator(t), host, "Phone", sess)
	if r.code != 200 || r.body["sessionExpiresAt"] != nil {
		t.Fatalf("register: %d %v", r.code, r.body)
	}
	if p, _ := e.storedSession(sess); p.AuthLevel != auth.LevelLong {
		t.Errorf("not upgraded: %q", p.AuthLevel)
	}
	if r := e.hdo("GET", "/api/me/security", host, nil, sess); r.body["level"] != "secure" || r.body["passkeyCount"] != float64(1) {
		t.Errorf("security: %v", r.body)
	}
}
