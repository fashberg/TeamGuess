package api

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

var inviteLinkRe = regexp.MustCompile(`/invite/([A-Za-z0-9_-]{40,})`)

// inviteToken extracts the personal invite token from the n-th captured mail.
func (e *manualEnv) inviteToken(n int) string {
	e.t.Helper()
	m := e.mail.wait(e.t, n)
	sub := inviteLinkRe.FindStringSubmatch(m.Text)
	if sub == nil || !strings.Contains(m.HTML, "/invite/"+sub[1]) {
		e.t.Fatalf("no invite link in mail: %s", m.Text)
	}
	return sub[1]
}

// TestPlayerInviteLink: an admin invitation mails a personal one-time link; accepting it sets the password and
// starts the session without any email code. Resend invalidates the old link, links are single use and expire.
func TestPlayerInviteLink(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	adminID := e.user(tn, "adm-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := e.sessionFor(tn, adminID, store.RoleTenantAdmin)

	email := "ina-" + uuid.NewString()[:6] + "@corp.test"
	r := e.do("POST", "/api/admin/users", personBody("Ina", email, "player", true), sess.cookies...)
	if r.code != 201 || r.body["invited"] != true {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	id := uuid.MustParse(r.body["user"].(map[string]any)["id"].(string))
	first := e.inviteToken(1)
	if !strings.Contains(e.mail.wait(t, 1).Text, e.s.tenantURL(tn.Slug)+"/invite/"+first) {
		t.Errorf("link base: %s", e.mail.wait(t, 1).Text)
	}
	// stored hashed only, valid for 14 days
	var plain, hashed int
	var days float64
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT count(*) FILTER (WHERE token_hash=$2), count(*) FILTER (WHERE token_hash=$3),
		coalesce(max(extract(epoch FROM expires_at-created_at)/86400),0) FROM invitations WHERE user_id=$1`, id, first, hashToken(first)).
		Scan(&plain, &hashed, &days)
	if plain != 0 || hashed != 1 || days < 13.9 || days > 14.1 {
		t.Errorf("stored invitation: plain=%d hashed=%d days=%.2f", plain, hashed, days)
	}
	if r := e.do("GET", "/api/auth/invite/"+first, nil); r.code != 200 || r.body["email"] != email || r.body["tenantName"] != tn.Name ||
		r.body["displayName"] != "Ina Neu" || r.body["totpRequired"] != false {
		t.Errorf("get invite: %d %v", r.code, r.body)
	}

	// resend → new token, the old one is invalid
	if r := e.do("POST", "/api/admin/users/"+id.String()+"/invite", nil, sess.cookies...); r.code != 200 || r.body["invited"] != true {
		t.Fatalf("resend: %d %v", r.code, r.body)
	}
	second := e.inviteToken(2)
	if second == first {
		t.Fatal("resend reused the token")
	}
	if r := e.do("GET", "/api/auth/invite/"+first, nil); r.code != 404 || r.body["error"] != "invite_invalid" {
		t.Errorf("old token after resend: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/invite/"+first, map[string]string{"password": "ein-gutes-passwort"}); r.code != 404 {
		t.Errorf("accept old token: %d %v", r.code, r.body)
	}

	// password policy still applies
	if r := e.do("POST", "/api/auth/invite/"+second, map[string]string{"password": "kurz"}); r.code != 400 || r.body["error"] != "password_too_short" {
		t.Errorf("short password: %d %v", r.code, r.body)
	}
	// accept: password set + session, no email code involved
	mails := e.mail.count()
	r = e.do("POST", "/api/auth/invite/"+second, map[string]string{"password": "ein-gutes-passwort"})
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("accept: %d %v", r.code, r.body)
	}
	cookie := mtSession(t, r)
	if me := e.do("GET", "/api/me", nil, cookie); me.code != 200 {
		t.Errorf("/me after accept: %d %v", me.code, me.body)
	}
	if e.mail.count() != mails {
		t.Errorf("accepting sent %d mail(s)", e.mail.count()-mails)
	}
	var firstLogin bool
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT first_login_at IS NOT NULL FROM users WHERE id=$1`, id).Scan(&firstLogin)
	if !firstLogin {
		t.Error("first login not marked")
	}
	if r := e.do("POST", "/api/auth/local/login", map[string]string{"login": email, "password": "ein-gutes-passwort", "tenant": tn.Slug}); r.code != 200 || r.body["ok"] != true {
		t.Errorf("password login afterwards: %d %v", r.code, r.body)
	}

	// single use
	for _, m := range []string{"GET", "POST"} {
		r := e.do(m, "/api/auth/invite/"+second, map[string]string{"password": "noch-ein-passwort"})
		if r.code != 410 || r.body["error"] != "invite_used" || r.body["loginUrl"] != e.s.tenantLoginURL(tn.Slug) {
			t.Errorf("%s used token: %d %v", m, r.code, r.body)
		}
	}

	// expired
	email2 := "eva-" + uuid.NewString()[:6] + "@corp.test"
	r = e.do("POST", "/api/admin/users", personBody("Eva", email2, "player", true), sess.cookies...)
	if r.code != 201 || r.body["invited"] != true {
		t.Fatalf("create 2: %d %v", r.code, r.body)
	}
	expired := e.inviteToken(e.mail.count())
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE invitations SET expires_at=now()-interval '1 hour' WHERE token_hash=$1`, hashToken(expired)); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"GET", "POST"} {
		if r := e.do(m, "/api/auth/invite/"+expired, map[string]string{"password": "ein-gutes-passwort"}); r.code != 410 || r.body["error"] != "invite_expired" {
			t.Errorf("%s expired: %d %v", m, r.code, r.body)
		}
	}
	if r := e.do("GET", "/api/auth/invite/nonsense-token", nil); r.code != 404 || r.body["error"] != "invite_invalid" {
		t.Errorf("unknown token: %d %v", r.code, r.body)
	}

	// admin roles keep the mandatory TOTP setup
	admEmail := "adm2-" + uuid.NewString()[:6] + "@corp.test"
	adm2 := e.user(tn, admEmail, store.RoleTenantAdmin)
	if r := e.do("POST", "/api/admin/users/"+adm2.String()+"/invite", nil, sess.cookies...); r.code != 200 || r.body["invited"] != true {
		t.Fatalf("invite admin: %d %v", r.code, r.body)
	}
	admTok := e.inviteToken(e.mail.count())
	if r := e.do("GET", "/api/auth/invite/"+admTok, nil); r.body["totpRequired"] != true {
		t.Errorf("admin invite: %v", r.body)
	}
	if r := e.do("POST", "/api/auth/invite/"+admTok, map[string]string{"password": "ein-gutes-passwort"}); r.code != 200 || r.body["stage"] != "enroll" {
		t.Errorf("admin accept: %d %v", r.code, r.body)
	}
}

// TestPlayerInviteHost: subdomain mode – the link only works on its own tenant host; a rejected attempt doesn't
// use up the token.
func TestPlayerInviteHost(t *testing.T) {
	e := newSubEnv(t)
	a, b := e.tenant(store.TenantActive, false), e.tenant(store.TenantActive, false)
	adminID := e.user(a, "adm-"+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	sess := e.session(a, adminID, store.RoleTenantAdmin, "adm@corp.test")
	hostA, hostB := a.Slug+"."+testBase, b.Slug+"."+testBase
	email := "sub-" + uuid.NewString()[:6] + "@corp.test"
	if r := e.hdo("POST", "/api/admin/users", hostA, personBody("Sub", email, "player", true), sess); r.code != 201 || r.body["invited"] != true {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	tok := e.inviteToken(1)
	if m := e.mail.wait(t, 1); !strings.Contains(m.Text, "https://"+hostA+"/invite/"+tok) {
		t.Errorf("subdomain link: %s", m.Text)
	}
	if r := e.hdo("GET", "/api/auth/invite/"+tok, hostB, nil); r.code != 403 || r.body["error"] != "wrong_host" {
		t.Errorf("get on foreign host: %d %v", r.code, r.body)
	}
	if r := e.hdo("POST", "/api/auth/invite/"+tok, hostB, map[string]string{"password": "ein-gutes-passwort"}); r.code != 403 || r.body["error"] != "wrong_host" {
		t.Errorf("accept on foreign host: %d %v", r.code, r.body)
	}
	if r := e.hdo("POST", "/api/auth/invite/"+tok, testBase, map[string]string{"password": "ein-gutes-passwort"}); r.code != 403 {
		t.Errorf("accept on landing: %d %v", r.code, r.body)
	}
	r := e.hdo("POST", "/api/auth/invite/"+tok, hostA, map[string]string{"password": "ein-gutes-passwort"})
	if r.code != 200 || r.body["ok"] != true {
		t.Fatalf("accept on own host: %d %v", r.code, r.body)
	}
	if me := e.hdo("GET", "/api/me", hostA, nil, mtSession(t, r)); me.code != 200 {
		t.Errorf("/me: %d", me.code)
	}
}
