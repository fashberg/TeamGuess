package api

// Easier login with the same security (manual sign-in: family tenants, company tenants with authMode "manual").
// Admin roles (tenant_admin, super_admin, elevated sessions) keep their rules: password + mandatory TOTP or a
// passkey, standard sessions (auth.MaxSessionAge) – nothing here relaxes them.
//
// Security level of an account (GET /api/me/security, /api/me → security):
//
//	none   – no password (signs in with an email code/link)
//	weak   – weak password: every password login also needs an email code (POST /auth/local/login → 202
//	         {codeRequired, challenge} → POST /auth/local/login/code)
//	medium – medium password (also legacy passwords without a stored class until their next login)
//	strong – strong password
//	secure – password + TOTP, or at least one passkey
//
// Sessions (auth.Principal.AuthLevel):
//   - email-only (invite link "play now", email code without a password) → 7 days absolute (auth.EmailSessionAge);
//   - a real credential (medium/strong password, weak password + email code, password + TOTP, passkey) → sliding
//     auth.LongSessionTTL without an absolute limit.
//
// Setting the first password or registering a passkey in an email-only session needs a fresh proof (login ≤ 10 min
// ago, or an email code via /api/me/reauth/*) – a stolen 7-day cookie must not turn into permanent access. A
// medium/strong password or a passkey upgrades the current session to the long level.

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// Proof of a finished login (finishLocalLogin): what the sign-in demonstrated.
const (
	proofStandard = ""      // standard session rules (admins, legacy fallbacks)
	proofEmail    = "email" // control of the email address only
	proofFull     = "full"  // a real credential (see the package comment)
)

const (
	reauthWindow      = 10 * time.Minute // fresh login / confirmed email code → may set the first password, add passkeys
	strengthChecksPer = 120              // password strength checks per user/IP and 15 minutes
)

// sessionLevel: the session level a login of this account gets (manual tenants, non-admins only).
func sessionLevel(t store.Tenant, effRole string, elevated bool, proof string) string {
	if !t.Settings.IsManual() || store.IsAdminRole(effRole) || elevated {
		return ""
	}
	switch proof {
	case proofEmail:
		return auth.LevelEmail
	case proofFull:
		return auth.LevelLong
	}
	return ""
}

// adminPrincipal: admin rules apply to this session (real role, elevation, visiting super admin).
func adminPrincipal(p auth.Principal) bool {
	return store.IsAdminRole(realRoleOf(p)) || p.SuperAdmin || p.Visitor != nil
}

// upgradeEligible: may the current session be upgraded to the long level (manual tenant, own non-admin account)?
func upgradeEligible(t store.Tenant, p auth.Principal) bool {
	return t.Settings.IsManual() && !adminPrincipal(p) && p.Impersonation == nil
}

// effectiveStrength: the stored class; legacy passwords (NULL) count as medium.
func effectiveStrength(c store.LocalCredential) string {
	if c.PasswordStrength == nil || *c.PasswordStrength == "" {
		return auth.StrengthMedium
	}
	return *c.PasswordStrength
}

// securityState: the account's credentials as the security card shows them.
type securityState struct {
	Level            string  `json:"level"` // none | weak | medium | strong | secure
	HasPassword      bool    `json:"hasPassword"`
	PasswordStrength *string `json:"passwordStrength"` // null without a password
	PasskeyCount     int     `json:"passkeyCount"`
	TOTP             bool    `json:"totp"`
}

func (s *Server) securityOf(ctx context.Context, userID uuid.UUID) (securityState, error) {
	var st securityState
	cred, err := store.GetCredential(ctx, s.DB.Sys, userID)
	switch {
	case err == nil:
		st.HasPassword = true
		strength := effectiveStrength(cred)
		st.PasswordStrength = &strength
		st.TOTP = cred.TOTPEnabled && cred.TOTPSecretEnc != nil
	case !errors.Is(err, store.ErrNotFound):
		return st, err
	}
	if st.PasskeyCount, err = store.CountPasskeys(ctx, s.DB.Sys, userID); err != nil {
		return st, err
	}
	switch {
	case st.PasskeyCount > 0 || (st.HasPassword && st.TOTP):
		st.Level = "secure"
	case st.HasPassword:
		st.Level = *st.PasswordStrength
	default:
		st.Level = "none"
	}
	return st, nil
}

// meSecurity: /api/me → security {level, sessionExpiresAt} (manual tenants, own accounts; nil otherwise).
func (s *Server) meSecurity(ctx context.Context, t store.Tenant, p auth.Principal) map[string]any {
	if !t.Settings.IsManual() || p.Visitor != nil || p.Impersonation != nil {
		return nil
	}
	st, err := s.securityOf(ctx, p.UserID)
	if err != nil {
		slog.WarnContext(ctx, "security state failed", "err", err)
		return nil
	}
	return map[string]any{"level": st.Level, "sessionExpiresAt": p.SessionExpiresAt()}
}

// strengthContext: words a password of this account must not lean on (name, email, tenant).
func (s *Server) strengthContext(ctx context.Context, tenantID, userID uuid.UUID) []string {
	var out []string
	if t, err := s.tenant(ctx, tenantID); err == nil {
		out = append(out, t.Name, t.Slug)
	}
	_ = s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		u, err := store.GetUser(ctx, tx, userID)
		if err == nil {
			out = append(out, u.DisplayName, u.Email)
			for _, n := range []*string{u.GivenName, u.Surname} {
				if n != nil {
					out = append(out, *n)
				}
			}
		}
		return nil
	})
	return out
}

// hashPassword: bcrypt hash and strength class of a new password (policy checked by the caller).
func (s *Server) hashPassword(ctx context.Context, tenantID, userID uuid.UUID, pw string) (hash, strength string, err error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	if err != nil {
		return "", "", err
	}
	return string(h), auth.PasswordStrength(pw, s.strengthContext(ctx, tenantID, userID)...), nil
}

// recentlyAuthed: the session's login is at most reauthWindow old, or an email code was confirmed in it lately.
func (s *Server) recentlyAuthed(r *http.Request, p auth.Principal) bool {
	if p.LoginAt > 0 && time.Since(time.Unix(p.LoginAt, 0)) <= reauthWindow {
		return true
	}
	ref := s.Sessions.CurrentRef(r)
	if ref == "" {
		return false
	}
	n, err := s.RDB.Exists(r.Context(), "reauth:"+ref).Result()
	return err == nil && n > 0
}

// upgradeSession lifts the current session to the long level (after a medium/strong password or a passkey).
func (s *Server) upgradeSession(w http.ResponseWriter, r *http.Request, t store.Tenant, p auth.Principal) auth.Principal {
	if !upgradeEligible(t, p) || p.AuthLevel == auth.LevelLong {
		return p
	}
	np, err := s.Sessions.Upgrade(r.Context(), w, r, auth.LevelLong)
	if err != nil {
		slog.WarnContext(r.Context(), "session upgrade failed", "err", err)
		return p
	}
	slog.InfoContext(r.Context(), "session upgraded", "tenant", t.ID, "user", p.UserID, "from", p.AuthLevel)
	return np
}

// ---- weak password: email code as second step of the password login ----

type loginCodeChallenge struct {
	UserID   uuid.UUID `json:"userId"`
	TenantID uuid.UUID `json:"tenantId"`
	Role     string    `json:"role"`
	Email    string    `json:"email"`
	PinMAC   string    `json:"pinMac"`
}

func loginCodeKey(challenge string) string { return "lcode:" + hashToken(challenge) }

// startLoginCode mails a code after a correct weak password and answers 202 {codeRequired, challenge}. false: no
// code can be sent (demo tenant, no mailbox, mail not configured) – the caller signs in with standard rules
// (no behaviour change compared to before the strength classes).
func (s *Server) startLoginCode(w http.ResponseWriter, r *http.Request, acc store.LocalAccount) bool {
	ctx := r.Context()
	t, err := s.tenant(ctx, acc.TenantID)
	if err != nil || t.Settings.Demo || !store.HasMailbox(acc.Email) || s.Mailer == nil || !s.Mailer.Configured() {
		slog.WarnContext(ctx, "weak password login without email code (no mail possible)", "tenant", acc.TenantID, "user", acc.UserID)
		return false
	}
	if s.limit(ctx, "emrl:"+emailKey(t.ID, acc.Email), 5, time.Hour) { // shared with /auth/email/start
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return true
	}
	challenge, pin := auth.RandomToken(24), NewPIN()
	ch := loginCodeChallenge{UserID: acc.UserID, TenantID: acc.TenantID, Role: acc.Role, Email: acc.Email,
		PinMAC: s.pinMAC(t.ID, "lcode:"+challenge, pin)}
	b, _ := json.Marshal(ch)
	if err := s.RDB.Set(ctx, loginCodeKey(challenge), b, emailCodeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return true
	}
	accept := r.Header.Get("Accept-Language")
	logCtx := logs.Detach(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(logCtx, 45*time.Second)
		defer cancel()
		uid := acc.UserID
		msg := mailer.LoginCode{Lang: s.mailLang(ctx, accept, t, &uid, ""), TenantName: t.Name, PIN: pin,
			Minutes: int(emailCodeTTL.Minutes()), Purpose: mailer.CodeLogin}.Message(acc.Email)
		if err := s.Mailer.Send(ctx, msg); err != nil {
			slog.WarnContext(ctx, "login code mail failed", "tenant", t.Slug, "user", uid, "err", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"codeRequired": true, "challenge": challenge,
		"expiresIn": int(emailCodeTTL.Seconds()), "codeLength": 6})
	return true
}

// localLoginCode: POST /api/auth/local/login/code {challenge, pin} → session (long level). Errors: 410 code_expired
// (unknown/expired challenge), 401 {invalid_code, attemptsLeft}, 429 too_many_attempts (challenge discarded).
func (s *Server) localLoginCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge string `json:"challenge"`
		PIN       string `json:"pin"`
	}
	if err := decode(r, &in); err != nil || in.Challenge == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	ctx := r.Context()
	if s.limit(ctx, "lcode:ip:"+clientIP(r), 30, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	key := loginCodeKey(in.Challenge)
	raw, err := s.RDB.Get(ctx, key).Bytes()
	var ch loginCodeChallenge
	if err != nil || json.Unmarshal(raw, &ch) != nil {
		writeErr(w, http.StatusGone, "code_expired")
		return
	}
	n, _ := s.RDB.Incr(ctx, key+":tries").Result()
	if n == 1 {
		s.RDB.Expire(ctx, key+":tries", emailCodeTTL)
	}
	if n > emailMaxTries {
		s.RDB.Del(ctx, key, key+":tries")
		logLoginFailed(r, "password+email_code", "too_many_attempts", "tenant", ch.TenantID, "user", ch.UserID)
		writeErr(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	pin := normalizePIN(in.PIN)
	if pin == "" || !hmac.Equal([]byte(s.pinMAC(ch.TenantID, "lcode:"+in.Challenge, pin)), []byte(ch.PinMAC)) {
		left := emailMaxTries - n
		if left <= 0 {
			s.RDB.Del(ctx, key, key+":tries")
		}
		_ = store.RecordLoginFailure(ctx, s.DB.Sys, ch.UserID) // counts toward the account lockout like a wrong TOTP
		logLoginFailed(r, "password+email_code", "invalid_code", "tenant", ch.TenantID, "user", ch.UserID)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_code", "attemptsLeft": left})
		return
	}
	s.RDB.Del(ctx, key, key+":tries") // single use
	// state may have changed within the 15 minutes: account disabled, password reset/removed, lockout
	cred, err := store.GetCredential(ctx, s.DB.Sys, ch.UserID)
	if err != nil {
		writeErr(w, http.StatusGone, "code_expired")
		return
	}
	if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
		writeErr(w, http.StatusLocked, "locked")
		return
	}
	var u store.User
	if err := s.DB.InTenant(ctx, ch.TenantID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(ctx, tx, ch.UserID)
		return e
	}); err != nil || !u.AccountEnabled || u.DeletedAt != nil {
		writeErr(w, http.StatusGone, "code_expired")
		return
	}
	s.finishLocalLogin(w, r, ch.TenantID, u.ID, u.Role, u.Email, "", "password+email_code", proofFull)
}

// ---- password strength (live meter) ----

// strengthResponse: {strength, policy} – policy is the error code the password would get when set ("" = fine).
func strengthResponse(pw string, words []string) map[string]any {
	policy := validPassword(pw)
	return map[string]any{"strength": auth.PasswordStrength(pw, words...), "policy": nilIfEmpty(policy),
		"minLength": minPasswordLen}
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// myPasswordCheck: POST /api/me/password/check {password} → {strength, policy, minLength}. Never logged/stored.
func (s *Server) myPasswordCheck(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if s.refuseSSOManaged(w, r) { // no password for SSO-managed accounts (sso_managed.go)
		return
	}
	if s.limit(r.Context(), "pwcheck:u:"+p.UserID.String(), strengthChecksPer, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var words []string
	if p.Visitor == nil {
		words = s.strengthContext(r.Context(), p.TenantID, p.UserID)
	}
	writeJSON(w, 200, strengthResponse(in.Password, words))
}

// authPasswordCheck: POST /api/auth/password/check {password, invite?, setup?} → {strength, policy, minLength} – the
// meter on the invite page and after the email code (no session yet). A valid invite token / setup token adds the
// account's name, email and tenant as context words; invalid tokens are ignored silently (no oracle).
func (s *Server) authPasswordCheck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Invite   string `json:"invite"`
		Setup    string `json:"setup"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	ctx := r.Context()
	if s.limit(ctx, "pwcheck:ip:"+clientIP(r), strengthChecksPer, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var words []string
	switch {
	case in.Invite != "":
		if inv, err := store.GetInvitation(ctx, s.DB.Sys, hashToken(in.Invite)); err == nil && inv.AcceptedAt == nil &&
			inv.ExpiresAt.After(time.Now()) {
			words = s.strengthContext(ctx, inv.TenantID, inv.UserID)
		}
	case in.Setup != "":
		var st emailSetup
		if raw, err := s.RDB.Get(ctx, "emsetup:"+hashToken(in.Setup)).Bytes(); err == nil && json.Unmarshal(raw, &st) == nil {
			words = s.strengthContext(ctx, st.TenantID, st.UserID)
		}
	}
	writeJSON(w, 200, strengthResponse(in.Password, words))
}

// ---- re-authentication by email code (profile: first password / passkey in an email-only session) ----

type reauthPending struct {
	PinMAC string `json:"pinMac"`
}

// myReauthStart: POST /api/me/reauth/start → mails a code to the account's address; {ok, expiresIn, codeLength}.
func (s *Server) myReauthStart(w http.ResponseWriter, r *http.Request) {
	p, t, ctx := principal(r), tenantFrom(r.Context()), r.Context()
	ref := s.Sessions.CurrentRef(r)
	if p.Visitor != nil || !t.Settings.IsManual() || ref == "" {
		writeErr(w, http.StatusForbidden, "not_available")
		return
	}
	if t.Settings.Demo {
		writeErr(w, http.StatusForbidden, errDemoNoMail)
		return
	}
	u, err := s.myUser(ctx, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !store.HasMailbox(u.Email) {
		writeErr(w, 400, "no_email")
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "mail_not_configured")
		return
	}
	if s.limit(ctx, "emrl:"+emailKey(t.ID, u.Email), 5, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	pin := NewPIN()
	b, _ := json.Marshal(reauthPending{PinMAC: s.pinMAC(t.ID, "reauth:"+ref, pin)})
	key := "reauthcode:" + ref
	if err := s.RDB.Set(ctx, key, b, emailCodeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.RDB.Del(ctx, key+":tries")
	msg := mailer.LoginCode{Lang: s.mailLang(ctx, r.Header.Get("Accept-Language"), t, &u.ID, ""), TenantName: t.Name, PIN: pin,
		Minutes: int(emailCodeTTL.Minutes()), Purpose: mailer.CodeConfirm}.Message(u.Email)
	if err := s.Mailer.Send(ctx, msg); err != nil {
		slog.WarnContext(ctx, "reauth code mail failed", "tenant", t.Slug, "user", u.ID, "err", err)
		writeErr(w, http.StatusBadGateway, "mail_failed")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "expiresIn": int(emailCodeTTL.Seconds()), "codeLength": 6})
}

// myReauthVerify: POST /api/me/reauth/verify {pin} → {ok, validFor} – for the next 10 minutes this session may set
// the first password and register passkeys. Errors like /auth/email/verify (410 code_expired, 401 invalid_code with
// attemptsLeft, 429 too_many_attempts).
func (s *Server) myReauthVerify(w http.ResponseWriter, r *http.Request) {
	p, t, ctx := principal(r), tenantFrom(r.Context()), r.Context()
	var in struct {
		PIN string `json:"pin"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	ref := s.Sessions.CurrentRef(r)
	key := "reauthcode:" + ref
	raw, err := s.RDB.Get(ctx, key).Bytes()
	var pend reauthPending
	if ref == "" || err != nil || json.Unmarshal(raw, &pend) != nil {
		writeErr(w, http.StatusGone, "code_expired")
		return
	}
	n, _ := s.RDB.Incr(ctx, key+":tries").Result()
	if n == 1 {
		s.RDB.Expire(ctx, key+":tries", emailCodeTTL)
	}
	if n > emailMaxTries {
		s.RDB.Del(ctx, key, key+":tries")
		writeErr(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	pin := normalizePIN(in.PIN)
	if pin == "" || !hmac.Equal([]byte(s.pinMAC(t.ID, "reauth:"+ref, pin)), []byte(pend.PinMAC)) {
		left := emailMaxTries - n
		if left <= 0 {
			s.RDB.Del(ctx, key, key+":tries")
		}
		slog.InfoContext(ctx, "reauth code invalid", "user", p.UserID)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_code", "attemptsLeft": left})
		return
	}
	s.RDB.Del(ctx, key, key+":tries")
	if err := s.RDB.Set(ctx, "reauth:"+ref, 1, reauthWindow).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "validFor": int(reauthWindow.Seconds())})
}

// myLogoutEverywhere: POST /api/me/logout-everywhere → ends all sessions of the account incl. the current one.
func (s *Server) myLogoutEverywhere(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Visitor != nil {
		writeErr(w, http.StatusForbidden, "not_available")
		return
	}
	s.Sessions.DestroyUser(r.Context(), p.UserID)
	s.Sessions.Destroy(r.Context(), w, r)
	slog.InfoContext(r.Context(), "audit: signed out everywhere", "tenant", p.TenantID, "user", p.UserID, "by", p.UserID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// errPasswordRequired: "play now" (no password) is refused for accounts under admin rules.
const errPasswordRequired = "password_required"

// normalizeMode: "" → "password" (older clients), otherwise "play" | "password"; ok=false for anything else.
func normalizeMode(m string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "", "password":
		return "password", true
	case "play":
		return "play", true
	}
	return "", false
}
