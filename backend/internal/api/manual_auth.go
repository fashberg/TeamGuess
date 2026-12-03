package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Login for tenants with authMode "manual" (without Entra):
//
//	1. POST /auth/email/start    {tenant, email}       → email with 6-digit code + link (response always the same)
//	2. POST /auth/email/verify   {tenant, email, pin} | {token} → setup token (30 min)
//	3. POST /auth/email/password {setup, mode?, password?, code?} → session:
//	   mode "password" (default): set the password (admins without TOTP: challenge "enroll" → /auth/local/totp);
//	   mode "play": no password, email-only session of 7 days (not for admins – login_levels.go)
//
// Afterwards: login with email + password (+ TOTP if set up) via /auth/local/login.
// The same flow serves as "forgot password" (account already has a password → reset;
// an existing TOTP is kept and must be confirmed when setting the new password).

const (
	emailCodeTTL     = 15 * time.Minute
	emailSetupTTL    = 30 * time.Minute
	emailMaxTries    = 5
	minPasswordLen   = 10
	maxPasswordBytes = 72 // bcrypt limit
)

var errMailNotConfigured = errors.New("mail not configured")

// emailPending: pending code. An entry (never sent) is created even for non-permitted addresses
// – so /verify behaves identically and doesn't reveal whether the person exists.
type emailPending struct {
	PinMAC    string     `json:"pinMac"`
	TokenHash string     `json:"tokenHash,omitempty"`
	Allowed   bool       `json:"allowed"`
	UserID    *uuid.UUID `json:"userId,omitempty"` // nil = new person (allowNewUsers)
	RefCode   string     `json:"refCode,omitempty"`
}

type emailLink struct {
	TenantID uuid.UUID `json:"tenantId"`
	Email    string    `json:"email"`
}

type emailSetup struct {
	UserID      uuid.UUID `json:"userId"`
	TenantID    uuid.UUID `json:"tenantId"`
	Email       string    `json:"email"`
	RefCode     string    `json:"refCode,omitempty"`
	HasPassword bool      `json:"hasPassword"`
	TOTPEnabled bool      `json:"totpEnabled"`
	Verified    string    `json:"verified,omitempty"` // the address the code went to (proven; elevation.go)
	Role        string    `json:"role,omitempty"`     // the account's role at verification (play availability)
}

func emailKey(tenantID uuid.UUID, email string) string {
	return "emcode:" + tenantID.String() + ":" + hashToken(strings.ToLower(email))
}

// pinMAC: HMAC over tenant, email and PIN (key from ENCRYPTION_KEY) – the PIN is never stored in plain text in Redis.
// errDemoNoMail: demo tenants never send mail – no login codes, resets, invitations or notifications.
const errDemoNoMail = "demo_no_mail"

func (s *Server) pinMAC(tenantID uuid.UUID, email, pin string) string {
	key := sha256.Sum256([]byte("teamguess-email-pin:" + s.Cfg.EncryptionKey))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(tenantID.String() + "\x00" + strings.ToLower(email) + "\x00" + pin))
	return hex.EncodeToString(m.Sum(nil))
}

// NewPIN: 6 digits from crypto/rand (uniformly distributed).
func NewPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// normalizePIN accepts pasted codes with spaces/hyphens ("123 456", "123-456").
func normalizePIN(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if !strings.ContainsRune(" -\t ", r) {
			return ""
		}
	}
	if b.Len() != 6 {
		return ""
	}
	return b.String()
}

// manualTenant loads a tenant by slug and checks that it is in "manual" mode and not suspended.
func (s *Server) manualTenant(w http.ResponseWriter, r *http.Request, slug string) (store.Tenant, bool) {
	if s.host(r).Mode == hostLanding { // subdomain mode: no logins on the landing page
		writeErr(w, http.StatusForbidden, "wrong_host")
		return store.Tenant{}, false
	}
	slug, ok := s.hostSlug(r, slug) // tenant host: only that tenant
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return store.Tenant{}, false
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, strings.ToLower(strings.TrimSpace(slug)))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return t, false
	}
	if !t.Settings.IsManual() {
		writeErr(w, http.StatusBadRequest, "not_manual_tenant")
		return t, false
	}
	if !t.Open() {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return t, false
	}
	return t, true
}

// limit increments a fixed-window counter and reports whether max is exceeded.
func (s *Server) limit(ctx context.Context, key string, max int64, window time.Duration) bool {
	n, err := s.RDB.Incr(ctx, key).Result()
	if err != nil {
		return false
	}
	if n == 1 {
		s.RDB.Expire(ctx, key, window)
	}
	return n > max
}

// emailAllowed: may this address receive a code? reason explains a refusal (for the log only – the client
// always gets the same answer).
//   - existing, active account: always (it's on the list)
//   - account deleted by its owner (still within the restore window): always – verifying restores it
//   - new person: see signupAllowed
func (s *Server) emailAllowed(ctx context.Context, t store.Tenant, email, refCode string) (allowed bool, userID *uuid.UUID, ref, reason string, err error) {
	err = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		u, e := store.GetUserByEmail(ctx, tx, t.ID, email)
		if e == nil {
			if u.AccountEnabled || selfDeleted(u) { // self-deleted: re-registering restores it (account_delete.go)
				allowed, userID = true, &u.ID
			} else {
				reason = "account_disabled"
			}
			if refCode != "" && validInviter(ctx, tx, t, refCode, u.ID) {
				ref = refCode
			}
			return nil
		}
		if !errors.Is(e, store.ErrNotFound) {
			return e
		}
		if refCode != "" && validInviter(ctx, tx, t, refCode, uuid.Nil) {
			ref = refCode
		}
		allowed, reason = signupAllowed(t, email, ref)
		if !allowed && refCode != "" && ref == "" {
			reason = "invalid_invite"
		}
		return nil
	})
	return allowed, userID, ref, reason, err
}

// signupAllowed: may a new person register with this address?
//   - with a valid invite (ref; in closed beta only the admin invite link counts, see validInviter): always,
//     regardless of allowNewUsers – only a configured domain filter still applies (family tenants have none)
//   - without an invite: only with allowNewUsers, a matching domain and an active tenant
func signupAllowed(t store.Tenant, email, ref string) (bool, string) {
	if ref != "" {
		if t.IsFamily() || len(t.EmailDomains) == 0 || signupDomainOK(t, email) {
			return true, ""
		}
		return false, "domain_mismatch"
	}
	switch {
	case !t.Settings.AllowNewUsers:
		return false, "signup_disabled"
	case !signupDomainOK(t, email):
		return false, "domain_mismatch"
	case t.Status != store.TenantActive:
		return false, "invite_required"
	}
	return true, ""
}

// signupDomainOK: self-registration domain check – family tenants have no domain filter (any address may
// register, but only with an invite since family tenants are never "active").
func signupDomainOK(t store.Tenant, email string) bool {
	return t.IsFamily() || slices.Contains(t.EmailDomains, directory.EmailDomain(email))
}

// validInviter: invite code belongs to an active person eligible to play in this tenant (RLS), or it is the
// tenant's admin invite link (unlocks the same way, but never credits referral points – see game.OnLogin).
// In closed beta only the admin invite link counts.
func validInviter(ctx context.Context, tx pgx.Tx, t store.Tenant, code string, self uuid.UUID) bool {
	if store.IsTenantInviteCode(ctx, tx, code) {
		return true
	}
	if !t.PlayersInvite() {
		return false
	}
	inviter, err := store.ReferrerByCode(ctx, tx, code)
	if err != nil || inviter == self {
		return false
	}
	inv, err := store.GetUser(ctx, tx, inviter)
	return err == nil && inv.AccountEnabled && !inv.UserOptOut && !inv.AdminOptOut && store.CanPlay(inv.Role)
}

// mailLang: the person's language (settings), otherwise the client's preference or Accept-Language, default German.
func (s *Server) mailLang(ctx context.Context, acceptLang string, t store.Tenant, userID *uuid.UUID, want string) string {
	if userID != nil {
		var st store.UserSettings
		if s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var e error
			st, e = store.GetSettings(ctx, tx, *userID, t.ID)
			return e
		}) == nil && (st.Locale == "de" || st.Locale == "en") {
			return st.Locale
		}
	}
	if want == "de" || want == "en" {
		return want
	}
	if strings.HasPrefix(strings.ToLower(acceptLang), "en") {
		return "en"
	}
	return "de"
}

// issueEmailCode creates code + link token (replaces an older code) and returns both for the email.
func (s *Server) issueEmailCode(ctx context.Context, t store.Tenant, email string, p emailPending) (pin, token string, err error) {
	pin, token = NewPIN(), auth.RandomToken(32)
	p.PinMAC = s.pinMAC(t.ID, email, pin)
	key := emailKey(t.ID, email)
	if p.Allowed {
		p.TokenHash = hashToken(token)
		lb, _ := json.Marshal(emailLink{TenantID: t.ID, Email: email})
		if err = s.RDB.Set(ctx, "emlink:"+p.TokenHash, lb, emailCodeTTL).Err(); err != nil {
			return
		}
	}
	b, _ := json.Marshal(p)
	if err = s.RDB.Set(ctx, key, b, emailCodeTTL).Err(); err != nil {
		return
	}
	s.RDB.Del(ctx, key+":tries")
	return pin, token, nil
}

func (s *Server) loginCodeMail(t store.Tenant, email, lang, pin, token string, reset bool) mailer.Message {
	link := s.tenantURL(t.Slug) + "/login/verify?token=" + url.QueryEscape(token) + "&tenant=" + url.QueryEscape(t.Slug)
	return mailer.LoginCode{Lang: lang, TenantName: t.Name, PIN: pin, Link: link, Minutes: int(emailCodeTTL.Minutes()), Reset: reset}.Message(email)
}

func (s *Server) hasPassword(ctx context.Context, userID *uuid.UUID) bool {
	if userID == nil {
		return false
	}
	_, err := store.GetCredential(ctx, s.DB.Sys, *userID)
	return err == nil
}

// emailStart: POST /api/auth/email/start
func (s *Server) emailStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tenant string `json:"tenant"`
		Email  string `json:"email"`
		Lang   string `json:"lang"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !directory.ValidEmail(email) || !store.HasMailbox(email) { // never for guest/no-email placeholders
		writeErr(w, 400, "invalid_email")
		return
	}
	t, ok := s.manualTenant(w, r, in.Tenant)
	if !ok {
		return
	}
	if t.Settings.Demo { // demo tenants never send mail (anyone can enter them)
		writeErr(w, http.StatusForbidden, errDemoNoMail)
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "mail_not_configured")
		return
	}
	if s.limit(r.Context(), "emrl:ip:"+r.RemoteAddr, 30, time.Hour) ||
		s.limit(r.Context(), "emrl:"+emailKey(t.ID, email), 5, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	refCode := ""
	if c, err := r.Cookie(refCookie); err == nil && refCodeRe.MatchString(c.Value) {
		refCode = c.Value
	}
	allowed, userID, ref, reason, err := s.emailAllowed(r.Context(), t, email, refCode)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !allowed {
		slog.InfoContext(r.Context(), "login code not sent", "tenant", t.Slug, "reason", reason, "invite", refCode != "")
	}
	pin, token, err := s.issueEmailCode(r.Context(), t, email, emailPending{Allowed: allowed, UserID: userID, RefCode: ref})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if allowed {
		// Prepare and send asynchronously: same response time for permitted and unknown addresses
		accept := r.Header.Get("Accept-Language")
		logCtx := logs.Detach(r.Context()) // request info (IP, tenant) for the log entry, without the request's cancellation
		go func() {
			ctx, cancel := context.WithTimeout(logCtx, 45*time.Second)
			defer cancel()
			msg := s.loginCodeMail(t, email, s.mailLang(ctx, accept, t, userID, in.Lang), pin, token, s.hasPassword(ctx, userID))
			if err := s.Mailer.Send(ctx, msg); err != nil {
				slog.WarnContext(ctx, "login code mail failed", "tenant", t.Slug, "err", err)
			}
		}()
	}
	writeJSON(w, 200, map[string]any{"ok": true, "expiresIn": int(emailCodeTTL.Seconds()), "codeLength": 6})
}

// emailVerify: POST /api/auth/email/verify – via PIN ({tenant, email, pin}) or link ({token}).
func (s *Server) emailVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tenant string `json:"tenant"`
		Email  string `json:"email"`
		PIN    string `json:"pin"`
		Token  string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	ctx := r.Context()
	var t store.Tenant
	var email string
	var p emailPending
	if in.Token != "" {
		th := hashToken(in.Token)
		raw, err := s.RDB.GetDel(ctx, "emlink:"+th).Bytes() // link is valid only once
		var l emailLink
		if err != nil || json.Unmarshal(raw, &l) != nil {
			writeErr(w, http.StatusGone, "code_expired")
			return
		}
		if t, err = store.GetTenant(ctx, s.DB.Sys, l.TenantID); err != nil || !t.Settings.IsManual() || !t.Open() {
			writeErr(w, http.StatusGone, "code_expired")
			return
		}
		email = l.Email
		raw, err = s.RDB.Get(ctx, emailKey(t.ID, email)).Bytes()
		if err != nil || json.Unmarshal(raw, &p) != nil || !p.Allowed ||
			!hmac.Equal([]byte(p.TokenHash), []byte(th)) { // older links are invalid after a new code
			writeErr(w, http.StatusGone, "code_expired")
			return
		}
	} else {
		var ok bool
		if t, ok = s.manualTenant(w, r, in.Tenant); !ok {
			return
		}
		email = strings.ToLower(strings.TrimSpace(in.Email))
		key := emailKey(t.ID, email)
		raw, err := s.RDB.Get(ctx, key).Bytes()
		if err != nil || json.Unmarshal(raw, &p) != nil {
			writeErr(w, http.StatusGone, "code_expired")
			return
		}
		n, _ := s.RDB.Incr(ctx, key+":tries").Result()
		if n == 1 {
			s.RDB.Expire(ctx, key+":tries", emailCodeTTL)
		}
		if n > emailMaxTries {
			s.RDB.Del(ctx, key, key+":tries", "emlink:"+p.TokenHash)
			logLoginFailed(r, "email_code", "too_many_attempts", "tenant", t.ID, "domain", emailDomain(email))
			writeErr(w, http.StatusTooManyRequests, "too_many_attempts")
			return
		}
		pin := normalizePIN(in.PIN)
		match := hmac.Equal([]byte(s.pinMAC(t.ID, email, pin)), []byte(p.PinMAC))
		if pin == "" || !match || !p.Allowed {
			left := emailMaxTries - n
			logLoginFailed(r, "email_code", "invalid_code", "tenant", t.ID, "domain", emailDomain(email), "user", p.UserID)
			if left <= 0 {
				s.RDB.Del(ctx, key, key+":tries", "emlink:"+p.TokenHash)
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_code", "attemptsLeft": left})
			return
		}
	}
	// Code used up
	key := emailKey(t.ID, email)
	s.RDB.Del(ctx, key, key+":tries", "emlink:"+p.TokenHash)

	setup, err := s.emailAccount(ctx, t, email, p)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusGone, "code_expired") // disabled / no longer permitted in the meantime
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	setup.Verified = email
	token := auth.RandomToken(32)
	b, _ := json.Marshal(setup)
	if err := s.RDB.Set(ctx, "emsetup:"+hashToken(token), b, emailSetupTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"setup": token, "email": email, "tenant": t.Slug, "hasPassword": setup.HasPassword,
		"totpRequired": setup.HasPassword && setup.TOTPEnabled, "passwordMinLength": minPasswordLen,
		"playAvailable": s.setupPlayAvailable(ctx, setup)})
}

// emailAccount: load or create the account after successful verification (new person as employee). A self-deleted
// account with this address is restored instead (account_delete.go).
func (s *Server) emailAccount(ctx context.Context, t store.Tenant, email string, p emailPending) (emailSetup, error) {
	var out emailSetup
	restored := false
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUserByEmail(ctx, tx, t.ID, email)
		if err == nil && selfDeleted(u) {
			if err := restoreSelfDeleted(ctx, tx, t, u); err != nil {
				return err
			}
			restored = true
			if u, err = store.GetUser(ctx, tx, u.ID); err != nil {
				return err
			}
		} else if errors.Is(err, store.ErrNotFound) && p.UserID == nil {
			// Check permission again (settings may have changed)
			if ok, _ := signupAllowed(t, email, p.RefCode); !ok {
				return store.ErrNotFound
			}
			local := email[:strings.Index(email, "@")]
			role := s.roleFor(email, store.RoleEmployee)
			if err := plans.CheckNewUser(ctx, tx, t, role); err != nil { // plan: no more people records
				return err
			}
			id, err := store.CreateUser(ctx, tx, t.ID, nil, email, local, role)
			if err != nil {
				return err
			}
			slog.InfoContext(ctx, "self signup", "tenant", t.Slug, "user", id)
			u, err = store.GetUser(ctx, tx, id)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if !u.AccountEnabled {
			return store.ErrNotFound
		}
		out = emailSetup{UserID: u.ID, TenantID: t.ID, Email: u.Email, RefCode: p.RefCode, Role: u.Role}
		return nil
	})
	if err != nil {
		return out, err
	}
	if restored {
		s.afterSelfRestore(ctx, t, out.UserID)
	}
	if cred, err := store.GetCredential(ctx, s.DB.Sys, out.UserID); err == nil {
		out.HasPassword = true
		out.TOTPEnabled = cred.TOTPEnabled && cred.TOTPSecretEnc != nil
	}
	return out, nil
}

// setupPlayAvailable: may the verified account continue without a password (email-only session)? Not under admin
// rules: admin role, an address in SUPER_ADMIN_EMAILS (the login would be elevated) or an already elevated account.
func (s *Server) setupPlayAvailable(ctx context.Context, st emailSetup) bool {
	if store.IsAdminRole(st.Role) || s.isSuperAdminEmail(st.Verified) || s.isSuperAdminEmail(st.Email) || s.superElevated(ctx, st.UserID) {
		return false
	}
	// the verified address belongs to a super admin account elsewhere → this login would be elevated
	exists, err := store.SuperAdminEmailExists(ctx, s.DB.Sys, st.Verified)
	return err == nil && !exists
}

// commonPasswords: small blocklist of common passwords with at least 10 characters (compared in lowercase).
var commonPasswords = map[string]bool{
	"1234567890": true, "0123456789": true, "12345678910": true, "123456789a": true, "1234567890a": true,
	"0987654321": true, "1111111111": true, "qwertyuiop": true, "qwertzuiop": true, "asdfghjkl1": true,
	"1q2w3e4r5t": true, "1qaz2wsx3edc": true, "qwerty1234": true, "qwertz1234": true, "qwerty12345": true,
	"password12": true, "password123": true, "password1234": true, "password!!": true, "passwort12": true,
	"passwort123": true, "passwort1234": true, "passwort!!": true, "iloveyou12": true, "iloveyou123": true,
	"abcdefghij": true, "abcdefg123": true, "abc1234567": true, "administrator": true, "admin12345": true,
	"admin123456": true, "welcome123": true, "willkommen1": true, "willkommen123": true, "letmein123": true,
	"sommer2024!": true, "sommer2025!": true, "sommer2026!": true, "winter2024!": true, "winter2025!": true,
	"winter2026!": true, "teamguess123": true, "teamguess1234": true, "changeme123": true, "geheim1234": true,
}

// validPassword checks the password policy (min. 10 characters, max. 72 bytes due to bcrypt, no
// common passwords, not just one repeated character).
func validPassword(pw string) string {
	switch {
	case utf8.RuneCountInString(pw) < minPasswordLen:
		return "password_too_short"
	case len(pw) > maxPasswordBytes:
		return "password_too_long"
	case commonPasswords[strings.ToLower(pw)] || strings.Count(pw, pw[:1]) == len(pw):
		return "password_too_common"
	}
	return ""
}

// checkTOTP checks a code against the stored secret (incl. reuse protection).
func (s *Server) checkTOTP(ctx context.Context, userID uuid.UUID, secret, code string) bool {
	step, ok := auth.VerifyTOTP(secret, code, time.Now())
	if !ok {
		return false
	}
	set, _ := s.RDB.SetNX(ctx, fmt.Sprintf("totp:used:%s:%d", userID, step), 1, 2*time.Minute).Result()
	return set
}

func (s *Server) storedTOTPSecret(ctx context.Context, userID uuid.UUID) (string, bool) {
	cred, err := store.GetCredential(ctx, s.DB.Sys, userID)
	if err != nil || !cred.TOTPEnabled || cred.TOTPSecretEnc == nil {
		return "", false
	}
	sec, err := s.Box.Decrypt(*cred.TOTPSecretEnc)
	return sec, err == nil
}

// emailPassword: POST /api/auth/email/password {setup, mode?, password?, code?}
//   - mode "password" (default): set or reset the password → long session (email code + password).
//   - mode "play": keep the account as it is (no password set; an existing one stays) → email-only session (7 days).
//     400 password_required under admin rules (the setup token stays valid for a password).
//
// An account with TOTP must confirm a code in both modes (an email code never replaces the second factor).
func (s *Server) emailPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Setup    string `json:"setup"`
		Mode     string `json:"mode"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decode(r, &in); err != nil || in.Setup == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	mode, ok := normalizeMode(in.Mode)
	if !ok {
		writeErr(w, 400, "bad_request")
		return
	}
	ctx := r.Context()
	key := "emsetup:" + hashToken(in.Setup)
	raw, err := s.RDB.Get(ctx, key).Bytes()
	var st emailSetup
	if err != nil || json.Unmarshal(raw, &st) != nil {
		writeErr(w, http.StatusGone, "setup_expired")
		return
	}
	if mode == "password" {
		if code := validPassword(in.Password); code != "" {
			writeErr(w, 400, code)
			return
		}
	}
	if mode == "play" && !s.setupPlayAvailable(ctx, st) {
		writeErr(w, 400, errPasswordRequired)
		return
	}
	if st.HasPassword && st.TOTPEnabled {
		// A reset via email doesn't replace the second factor: an existing TOTP must be confirmed.
		if s.limit(ctx, key+":tries", emailMaxTries, emailSetupTTL) {
			s.RDB.Del(ctx, key)
			writeErr(w, http.StatusGone, "setup_expired")
			return
		}
		sec, ok := s.storedTOTPSecret(ctx, st.UserID)
		if strings.TrimSpace(in.Code) == "" {
			writeErr(w, 400, "totp_required")
			return
		}
		if !ok || !s.checkTOTP(ctx, st.UserID, sec, strings.TrimSpace(in.Code)) {
			logLoginFailed(r, "email", "invalid_totp", "tenant", st.TenantID, "user", st.UserID)
			writeErr(w, http.StatusUnauthorized, "invalid_code")
			return
		}
	}
	var u store.User
	if err := s.DB.InTenant(ctx, st.TenantID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(ctx, tx, st.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !u.AccountEnabled {
		writeErr(w, http.StatusForbidden, "account_disabled")
		return
	}
	if mode == "play" {
		if store.IsAdminRole(u.Role) { // role changed since the verification
			writeErr(w, 400, errPasswordRequired)
			return
		}
		s.RDB.Del(ctx, key, key+":tries")
		if err := store.MarkEmailVerified(ctx, s.DB.Sys, u.ID, st.Verified); err != nil {
			s.fail(w, r, err)
			return
		}
		s.finishLocalLogin(w, r, st.TenantID, u.ID, u.Role, u.Email, st.RefCode, "email", proofEmail)
		return
	}
	hash, strength, err := s.hashPassword(ctx, st.TenantID, st.UserID, in.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := store.SetPasswordKeepTOTP(ctx, s.DB.Sys, st.UserID, hash, strength); err != nil {
		s.fail(w, r, err)
		return
	}
	s.RDB.Del(ctx, key, key+":tries")
	if st.HasPassword {
		s.Sessions.DestroyUser(ctx, st.UserID) // reset: end all existing sessions
		slog.InfoContext(r.Context(), "audit: password reset via email", "tenant", st.TenantID, "user", st.UserID,
			"strength", strength, "critical", true)
	} else {
		slog.InfoContext(r.Context(), "audit: password set", "tenant", st.TenantID, "user", st.UserID, "strength", strength,
			"critical", true)
	}
	// the code proved the address (super admin elevation, elevation.go)
	if err := store.MarkEmailVerified(ctx, s.DB.Sys, u.ID, st.Verified); err != nil {
		s.fail(w, r, err)
		return
	}
	effRole, _ := s.elevatedRole(ctx, u.ID, u.Role)
	if store.IsAdminRole(effRole) && !st.TOTPEnabled {
		// Admins: TOTP stays mandatory → setup as with the invite
		resp, err := s.newChallenge(r, store.LocalAccount{UserID: u.ID, TenantID: st.TenantID, Email: u.Email, Role: u.Role},
			store.LocalCredential{})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, 200, resp)
		return
	}
	s.finishLocalLogin(w, r, st.TenantID, u.ID, u.Role, u.Email, st.RefCode, "email", proofFull)
}

// resetManualLogin (org admin): delete password + TOTP, end sessions, send reset email.
func (s *Server) resetManualLogin(w http.ResponseWriter, r *http.Request, t store.Tenant, u store.User) {
	if err := store.DeleteCredential(r.Context(), s.DB.Sys, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Sessions.DestroyUser(r.Context(), u.ID)
	slog.InfoContext(r.Context(), "audit: login reset", "by", principal(r).UserID, "user", u.ID, "tenant", t.ID)
	s.sendResetMail(w, r, t, u, false)
}

// adminSendReset: POST /api/admin/users/{id}/send-reset – email with code/link to (re)set the password.
func (s *Server) adminSendReset(w http.ResponseWriter, r *http.Request) {
	t, u, ok := s.adminManualUser(w, r)
	if !ok {
		return
	}
	if store.IsAdminRole(u.Role) && !principal(r).IsSuperAdmin() && u.ID != principal(r).UserID {
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return
	}
	s.sendResetMail(w, r, t, u, s.hasPassword(r.Context(), &u.ID))
}

func (s *Server) sendResetMail(w http.ResponseWriter, r *http.Request, t store.Tenant, u store.User, reset bool) {
	if t.Settings.Demo {
		writeErr(w, http.StatusForbidden, errDemoNoMail)
		return
	}
	if !u.AccountEnabled {
		writeErr(w, 400, "account_disabled")
		return
	}
	if !store.HasMailbox(u.Email) { // added without an email address
		writeErr(w, 400, "no_email")
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		writeErr(w, http.StatusServiceUnavailable, "mail_not_configured")
		return
	}
	pin, token, err := s.issueEmailCode(r.Context(), t, u.Email, emailPending{Allowed: true, UserID: &u.ID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := s.loginCodeMail(t, u.Email, s.mailLang(r.Context(), "", t, &u.ID, ""), pin, token, reset)
	if err := s.Mailer.Send(r.Context(), msg); err != nil {
		slog.WarnContext(r.Context(), "reset mail failed", "tenant", t.Slug, "user", u.ID, "err", err)
		writeErr(w, http.StatusBadGateway, "mail_failed")
		return
	}
	writeJSON(w, 200, map[string]any{"sent": true, "email": u.Email, "expiresIn": int(emailCodeTTL.Seconds())})
}

// ---- Own credentials: optional TOTP for non-admins ----

// mySecurity: GET /api/me/security → {hasPassword, totpEnabled, totpRequired, authMode, passkeys (bool: may manage
// passkeys), level, passwordStrength, passkeyCount, totp, sessionLevel, sessionExpiresAt, passwordMinLength,
// reauthRequired, accountDeletion, ssoManaged} – see login_levels.go. ssoManaged: credentials are managed by the
// identity provider (sso_managed.go) – no password, passkeys or TOTP here. accountDeletion: "" = may delete the own account, otherwise
// the refusal reason (account_delete.go). reauthRequired: setting the first password / adding a passkey needs an
// email code first (/api/me/reauth/*).
func (s *Server) mySecurity(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	sec := securityState{Level: "none"}
	if p.Visitor == nil {
		var err error
		if sec, err = s.securityOf(r.Context(), p.UserID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// self-service deletion (account_delete.go): "" = allowed, otherwise the reason it is refused
	delBlock, err := s.selfDeleteBlocker(r.Context(), t, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sessionLevel := p.AuthLevel
	if sessionLevel == "" {
		sessionLevel = "standard"
	}
	writeJSON(w, 200, map[string]any{"hasPassword": sec.HasPassword, "totpEnabled": sec.TOTP,
		"totpRequired": store.IsAdminRole(realRoleOf(p)), "authMode": authModeOf(t),
		"passkeys": s.passkeysAvailable(r.Context(), t, p), "level": sec.Level, "passwordStrength": sec.PasswordStrength,
		"passkeyCount": sec.PasskeyCount, "totp": sec.TOTP, "sessionLevel": sessionLevel,
		"sessionExpiresAt": p.SessionExpiresAt(), "passwordMinLength": minPasswordLen,
		"reauthRequired": p.EmailOnly() && !s.recentlyAuthed(r, p), "accountDeletion": delBlock,
		"ssoManaged": s.ssoManaged(r.Context(), t, p)})
}

func (s *Server) myTOTPSetup(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if s.refuseSSOManaged(w, r) { // MFA is the identity provider's job (sso_managed.go)
		return
	}
	if _, err := store.GetCredential(r.Context(), s.DB.Sys, p.UserID); err != nil {
		writeErr(w, 400, "no_password")
		return
	}
	secret := auth.NewTOTPSecret()
	otp := auth.TOTPURL("TeamGuess", p.Email, secret)
	png, err := qrcode.Encode(otp, qrcode.Medium, 256)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	enc, err := s.Box.Encrypt(secret)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.RDB.Set(r.Context(), "totpsetup:"+p.UserID.String(), enc, challengeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"secret": secret, "otpauth": otp, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}

func (s *Server) myTOTPEnable(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if s.refuseSSOManaged(w, r) {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	key := "totpsetup:" + p.UserID.String()
	enc, err := s.RDB.Get(r.Context(), key).Result()
	if err != nil {
		writeErr(w, http.StatusGone, "setup_expired")
		return
	}
	if s.limit(r.Context(), key+":tries", emailMaxTries, challengeTTL) {
		s.RDB.Del(r.Context(), key)
		writeErr(w, http.StatusGone, "setup_expired")
		return
	}
	secret, err := s.Box.Decrypt(enc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.checkTOTP(r.Context(), p.UserID, secret, strings.TrimSpace(in.Code)) {
		writeErr(w, http.StatusUnauthorized, "invalid_code")
		return
	}
	if err := store.EnableTOTP(r.Context(), s.DB.Sys, p.UserID, enc); err != nil {
		s.fail(w, r, err)
		return
	}
	s.RDB.Del(r.Context(), key, key+":tries")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) myTOTPDisable(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if s.refuseSSOManaged(w, r) {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if store.IsAdminRole(realRoleOf(p)) {
		writeErr(w, http.StatusForbidden, "totp_required")
		return
	}
	if s.limit(r.Context(), "totpoff:"+p.UserID.String(), emailMaxTries, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	sec, ok := s.storedTOTPSecret(r.Context(), p.UserID)
	if !ok {
		writeErr(w, 400, "totp_not_enabled")
		return
	}
	if !s.checkTOTP(r.Context(), p.UserID, sec, strings.TrimSpace(in.Code)) {
		writeErr(w, http.StatusUnauthorized, "invalid_code")
		return
	}
	if err := store.DisableTOTP(r.Context(), s.DB.Sys, p.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// myPassword: POST|PUT /api/me/password {current?, password (alias: new), code?} → {ok, strength, level,
// sessionExpiresAt}.
//   - With a password: current is required, with active TOTP also a code; afterwards all other sessions (and their
//     WebSockets) are ended, the current one remains.
//   - Without a password (manual tenants): no current password; the session must be fresh (login ≤ 10 min ago) or
//     confirmed by an email code (/api/me/reauth/*) – otherwise 403 reauth_required.
//
// A medium/strong password upgrades the current session to the long level (non-admins, login_levels.go).
func (s *Server) myPassword(w http.ResponseWriter, r *http.Request) {
	p, t, ctx := principal(r), tenantFrom(r.Context()), r.Context()
	var in struct {
		Current  string `json:"current"`
		New      string `json:"new"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	pw := in.Password
	if pw == "" {
		pw = in.New
	}
	if p.Visitor != nil {
		writeErr(w, http.StatusForbidden, "no_local_password")
		return
	}
	if s.refuseSSOManaged(w, r) { // no second login next to SSO (sso_managed.go)
		return
	}
	if s.limit(ctx, "pwchange:"+p.UserID.String(), 10, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	cred, err := store.GetCredential(ctx, s.DB.Sys, p.UserID)
	hadPassword := err == nil
	switch {
	case hadPassword:
		if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
			writeErr(w, http.StatusLocked, "locked")
			return
		}
		if len(in.Current) > maxPasswordBytes || bcrypt.CompareHashAndPassword([]byte(cred.PasswordHash), []byte(in.Current)) != nil {
			_ = store.RecordLoginFailure(ctx, s.DB.Sys, p.UserID)
			writeErr(w, http.StatusUnauthorized, "invalid_password")
			return
		}
		if cred.TOTPEnabled && cred.TOTPSecretEnc != nil {
			sec, ok := s.storedTOTPSecret(ctx, p.UserID)
			if !ok || !s.checkTOTP(ctx, p.UserID, sec, strings.TrimSpace(in.Code)) {
				_ = store.RecordLoginFailure(ctx, s.DB.Sys, p.UserID)
				writeErr(w, http.StatusUnauthorized, "invalid_code")
				return
			}
		}
	case !errors.Is(err, store.ErrNotFound):
		s.fail(w, r, err)
		return
	case !t.Settings.IsManual():
		writeErr(w, http.StatusForbidden, "no_local_password") // pure SSO accounts
		return
	case !s.recentlyAuthed(r, p):
		writeErr(w, http.StatusForbidden, "reauth_required")
		return
	}
	if code := validPassword(pw); code != "" {
		writeErr(w, 400, code)
		return
	}
	hash, strength, err := s.hashPassword(ctx, p.TenantID, p.UserID, pw)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := store.SetPasswordKeepTOTP(ctx, s.DB.Sys, p.UserID, hash, strength); err != nil {
		s.fail(w, r, err)
		return
	}
	if hadPassword {
		s.Sessions.DestroyOthers(ctx, r, p.UserID)
		slog.InfoContext(r.Context(), "audit: password changed", "tenant", p.TenantID, "user", p.UserID, "by", p.UserID,
			"strength", strength, "critical", true)
	} else {
		slog.InfoContext(r.Context(), "audit: password set", "tenant", p.TenantID, "user", p.UserID, "by", p.UserID,
			"strength", strength, "critical", true)
	}
	if strength != auth.StrengthWeak {
		p = s.upgradeSession(w, r, t, p)
	}
	level := "none"
	if sec, err := s.securityOf(ctx, p.UserID); err == nil {
		level = sec.Level
	}
	writeJSON(w, 200, map[string]any{"ok": true, "strength": strength, "level": level, "sessionExpiresAt": p.SessionExpiresAt()})
}

// authModeOf: "entra" (default) or "manual".
func authModeOf(t store.Tenant) string {
	if t.Settings.IsManual() {
		return store.AuthManual
	}
	return store.AuthEntra
}
