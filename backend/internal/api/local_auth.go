package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Local login for super admins and org admins: password + TOTP (mandatory).
// Flow: /auth/local/login → challenge (stage "totp" or "enroll") → /auth/local/totp → session.

const challengeTTL = 10 * time.Minute

// dummyHash makes unknown accounts take as long as wrong passwords.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("teamguess-timing-dummy"), 12)

type localChallenge struct {
	UserID   uuid.UUID `json:"userId"`
	TenantID uuid.UUID `json:"tenantId"`
	Role     string    `json:"role"`
	Email    string    `json:"email"`
	Stage    string    `json:"stage"`            // totp | enroll
	Secret   string    `json:"secret,omitempty"` // enroll only (not stored yet)
}

type challengeResponse struct {
	Challenge string `json:"challenge"`
	Stage     string `json:"stage"`
	OTPAuth   string `json:"otpauth,omitempty"`
	QR        string `json:"qr,omitempty"` // data:image/png;base64,…
	Secret    string `json:"secret,omitempty"`
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func (s *Server) newChallenge(r *http.Request, acc store.LocalAccount, cred store.LocalCredential) (challengeResponse, error) {
	ch := localChallenge{UserID: acc.UserID, TenantID: acc.TenantID, Role: acc.Role, Email: acc.Email, Stage: "totp"}
	resp := challengeResponse{Stage: "totp"}
	if !cred.TOTPEnabled || cred.TOTPSecretEnc == nil {
		ch.Stage, ch.Secret = "enroll", auth.NewTOTPSecret()
		resp.Stage = "enroll"
		resp.Secret = ch.Secret
		resp.OTPAuth = auth.TOTPURL("TeamGuess", acc.Email, ch.Secret)
		png, err := qrcode.Encode(resp.OTPAuth, qrcode.Medium, 256)
		if err != nil {
			return resp, err
		}
		resp.QR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	token := auth.RandomToken(24)
	b, _ := json.Marshal(ch)
	if err := s.RDB.Set(r.Context(), "lchal:"+token, b, challengeTTL).Err(); err != nil {
		return resp, err
	}
	resp.Challenge = token
	return resp, nil
}

func (s *Server) localLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Login    string `json:"login"`
		Password string `json:"password"`
		Tenant   string `json:"tenant"`
	}
	if err := decode(r, &in); err != nil || in.Login == "" || in.Password == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	// Brute-force protection additionally per login name and per IP+login name
	login := strings.ToLower(strings.TrimSpace(in.Login))
	if s.limit(r.Context(), "llogin:"+login, 20, 15*time.Minute) ||
		s.limit(r.Context(), "llogin:ip:"+clientIP(r)+":"+login, 10, 15*time.Minute) {
		logLoginFailed(r, "password", "rate_limited", "domain", emailDomain(login))
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	hi := s.host(r)
	if hi.Mode == hostLanding { // landing page: no logins
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	tenantSlug, ok := s.hostSlug(r, in.Tenant) // tenant host: only that tenant
	if !ok {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(in.Password))
		writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	in.Tenant = tenantSlug
	accounts, err := store.FindLocalAccounts(r.Context(), s.DB.Sys, in.Login)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Tenant != "" {
		var filtered, supers []store.LocalAccount
		for _, a := range accounts {
			if a.TenantSlug == in.Tenant {
				filtered = append(filtered, a)
			} else if hi.Mode == hostTenant && (a.Role == store.RoleSuperAdmin || s.superElevated(r.Context(), a.UserID)) {
				supers = append(supers, a)
			}
		}
		// tenant host: a super admin's accounts of other tenants count too – entering (finishLocalLogin → enterOnLogin)
		// lands in their own account here, elevated, or in a visit
		accounts = append(filtered, supers...)
	}
	invalid := func() {
		writeErr(w, http.StatusUnauthorized, "invalid_credentials")
	}
	if len(accounts) == 0 || len(in.Password) > maxPasswordBytes {
		// same response time as for an existing account
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(in.Password))
		logLoginFailed(r, "password", "unknown_account", "domain", emailDomain(login))
		invalid()
		return
	}
	// Check the password first: tenant selection (choose_tenant) only happens after a correct password,
	// otherwise it would reveal which tenants an account exists in without knowing the password.
	type match struct {
		acc  store.LocalAccount
		cred store.LocalCredential
	}
	var matches []match
	locked := false
	for _, a := range accounts {
		cred, err := store.GetCredential(r.Context(), s.DB.Sys, a.UserID)
		if err != nil {
			_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(in.Password))
			continue
		}
		if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
			locked = true
			continue
		}
		if bcrypt.CompareHashAndPassword([]byte(cred.PasswordHash), []byte(in.Password)) != nil {
			_ = store.RecordLoginFailure(r.Context(), s.DB.Sys, a.UserID)
			continue
		}
		matches = append(matches, match{a, cred})
	}
	if len(matches) == 0 {
		var ids []string
		for _, a := range accounts {
			ids = append(ids, a.UserID.String())
		}
		if locked {
			logLoginFailed(r, "password", "locked", "accounts", ids)
			writeErr(w, http.StatusLocked, "locked")
			return
		}
		logLoginFailed(r, "password", "invalid_credentials", "accounts", ids)
		invalid()
		return
	}
	if hi.Mode == hostAdmin { // admin host: only super admin accounts (after the password check, so nothing is revealed)
		admins := matches[:0]
		for _, m := range matches {
			if m.acc.Role == store.RoleSuperAdmin || s.superElevated(r.Context(), m.acc.UserID) {
				admins = append(admins, m)
			}
		}
		if len(admins) == 0 {
			writeErr(w, http.StatusForbidden, "admin_only")
			return
		}
		matches = admins
	}
	if hi.Mode == hostTenant && len(matches) > 1 { // same password for the own and the super admin account: super wins
		supers := matches[:0:0]
		for _, m := range matches {
			if m.acc.TenantSlug != in.Tenant {
				supers = append(supers, m)
			}
		}
		if len(supers) > 0 {
			matches = supers
		}
	}
	if len(matches) > 1 {
		type ref struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		}
		refs := []ref{}
		for _, m := range matches {
			refs = append(refs, ref{m.acc.TenantSlug, m.acc.TenantName})
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "choose_tenant", "tenants": refs})
		return
	}
	acc, cred := matches[0].acc, matches[0].cred
	effRole, _ := s.elevatedRole(r.Context(), acc.UserID, acc.Role) // elevated super admins count as admins (elevation.go)
	if acc.TenantStatus == store.TenantInactive && effRole != store.RoleSuperAdmin {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return
	}
	// Legacy passwords (no stored class yet): classify now – the plaintext is only available at this moment.
	strength := effectiveStrength(cred)
	if cred.PasswordStrength == nil {
		strength = auth.PasswordStrength(in.Password, s.strengthContext(r.Context(), acc.TenantID, acc.UserID)...)
		if err := store.SetPasswordStrength(r.Context(), s.DB.Sys, acc.UserID, strength); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// Manual tenants: non-admins without (optional) TOTP are signed in with the password – a weak password needs an
	// additional email code (login_levels.go).
	if !store.IsAdminRole(effRole) && (!cred.TOTPEnabled || cred.TOTPSecretEnc == nil) {
		proof := proofFull
		if strength == auth.StrengthWeak {
			if s.startLoginCode(w, r, acc) {
				return
			}
			proof = proofStandard // no mail possible: standard session as before the strength classes
		}
		s.finishLocalLogin(w, r, acc.TenantID, acc.UserID, acc.Role, acc.Email, "", "password", proof)
		return
	}
	resp, err := s.newChallenge(r, acc, cred)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, resp)
}

func (s *Server) localTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := decode(r, &in); err != nil || in.Challenge == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	key := "lchal:" + in.Challenge
	raw, err := s.RDB.Get(r.Context(), key).Bytes()
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "challenge_expired")
		return
	}
	var ch localChallenge
	if err := json.Unmarshal(raw, &ch); err != nil {
		writeErr(w, http.StatusUnauthorized, "challenge_expired")
		return
	}
	// Max. 5 attempts per challenge
	if n, _ := s.RDB.Incr(r.Context(), key+":tries").Result(); n == 1 {
		s.RDB.Expire(r.Context(), key+":tries", challengeTTL)
	} else if n > 5 {
		s.RDB.Del(r.Context(), key)
		writeErr(w, http.StatusUnauthorized, "challenge_expired")
		return
	}
	secret := ch.Secret
	if ch.Stage == "totp" {
		cred, err := store.GetCredential(r.Context(), s.DB.Sys, ch.UserID)
		if err != nil || cred.TOTPSecretEnc == nil {
			writeErr(w, http.StatusUnauthorized, "invalid_code")
			return
		}
		if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
			s.RDB.Del(r.Context(), key)
			writeErr(w, http.StatusLocked, "locked")
			return
		}
		if secret, err = s.Box.Decrypt(*cred.TOTPSecretEnc); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	step, ok := auth.VerifyTOTP(secret, in.Code, time.Now())
	if !ok {
		if ch.Stage == "totp" { // wrong codes count like wrong passwords toward the account lockout
			_ = store.RecordLoginFailure(r.Context(), s.DB.Sys, ch.UserID)
		}
		logLoginFailed(r, "totp", "invalid_code", "user", ch.UserID, "tenant", ch.TenantID, "stage", ch.Stage)
		writeErr(w, http.StatusUnauthorized, "invalid_code")
		return
	}
	// Prevent reuse of the same code
	if set, _ := s.RDB.SetNX(r.Context(), fmt.Sprintf("totp:used:%s:%d", ch.UserID, step), 1, 2*time.Minute).Result(); !set {
		writeErr(w, http.StatusUnauthorized, "invalid_code")
		return
	}
	if ch.Stage == "enroll" {
		enc, err := s.Box.Encrypt(secret)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if err := store.EnableTOTP(r.Context(), s.DB.Sys, ch.UserID, enc); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.RDB.Del(r.Context(), key, key+":tries")
	method := "password+totp"
	if ch.Stage == "enroll" {
		method = "password+totp_enroll"
	}
	s.finishLocalLogin(w, r, ch.TenantID, ch.UserID, ch.Role, ch.Email, "", method, proofFull) // admins: standard (sessionLevel)
}

// finishLocalLogin: reset failed attempts, login hook (activation/invite), create session.
// method names the sign-in path for the log ("password", "password+totp", "invite", "email"); proof what the
// sign-in demonstrated (proofEmail / proofFull / proofStandard) – it decides the session level (login_levels.go).
// Response: {ok, sessionExpiresAt} (null for long sessions).
func (s *Server) finishLocalLogin(w http.ResponseWriter, r *http.Request, tenantID, userID uuid.UUID, role, email, refCode, method, proof string) {
	_ = store.ResetLoginFailures(r.Context(), s.DB.Sys, userID)
	t, err := s.tenant(r.Context(), tenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	effRole, elevated := s.elevatedRole(r.Context(), userID, role) // SUPER_ADMIN_EMAILS with a proven address (elevation.go)
	if proof == proofEmail && sessionLevel(t, effRole, elevated, proof) != auth.LevelEmail {
		// email proof alone never signs in an admin (or an account outside manual sign-in)
		writeErr(w, http.StatusBadRequest, errPasswordRequired)
		return
	}
	if loginBlocked(t, effRole) {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return
	}
	if ssoOnly(t, effRole) { // SSO tenant: no local sign-in next to the IdP, except for admins (sso_managed.go)
		logLoginFailed(r, method, "sso_required", "user", userID, "tenant", tenantID)
		writeErr(w, http.StatusForbidden, "sso_required")
		return
	}
	if code := s.loginHostError(r, tenantID, effRole); code != "" { // subdomain mode: wrong tenant/admin host
		// super admins sign in on any tenant host: own account there (elevated) or a visit (enter.go)
		if code == "wrong_host" && effRole == store.RoleSuperAdmin && s.enterOnLogin(w, r, tenantID, userID, method) {
			return
		}
		writeErr(w, http.StatusForbidden, code)
		return
	}
	role = s.afterLoginCode(w, r, t, userID, role, refCode)
	if !elevated {
		effRole = role
	}
	level := sessionLevel(t, effRole, elevated, proof)
	if proof == proofEmail && level != auth.LevelEmail { // role changed by the login hook
		writeErr(w, http.StatusBadRequest, errPasswordRequired)
		return
	}
	sess, err := s.Sessions.CreateSession(r.Context(), w, auth.Principal{UserID: userID, TenantID: tenantID, Role: role,
		Email: email, SuperAdmin: elevated, AuthLevel: level})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if elevated {
		effRole = store.RoleSuperAdmin
	}
	logLogin(r, method, tenantID, userID, effRole)
	writeJSON(w, 200, map[string]any{"ok": true, "sessionExpiresAt": sess.SessionExpiresAt()})
}

// ---- Invites (only the super admin invites org admins) ----

func (s *Server) adminInvite(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
		Role        string `json:"role"`
	}
	if err := decode(r, &in); err != nil || !strings.Contains(in.Email, "@") {
		writeErr(w, 400, "invalid_email")
		return
	}
	if in.Role == "" {
		in.Role = "tenant_admin"
	}
	if !oneOf(in.Role, "tenant_admin", "super_admin") {
		writeErr(w, 400, "bad_role")
		return
	}
	if strings.TrimSpace(in.DisplayName) == "" {
		in.DisplayName = strings.Split(in.Email, "@")[0]
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, tenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var userID uuid.UUID
	existing := false
	err = s.DB.InTenant(r.Context(), tenantID, func(tx pgx.Tx) error {
		u, err := store.GetUserByEmail(r.Context(), tx, tenantID, in.Email)
		switch {
		case err == nil:
			userID, existing = u.ID, true
			if u.ID == principal(r).UserID {
				return game.ValidationError{Code: "cannot_reset_self"}
			}
			if u.Role != "super_admin" || in.Role == "super_admin" {
				if err := plans.CheckRole(r.Context(), tx, t, u, in.Role); err != nil { // plan: admin seats
					return err
				}
				return store.SetUserRole(r.Context(), tx, u.ID, in.Role)
			}
			return nil
		case errors.Is(err, store.ErrNotFound):
			if err := plans.CheckNewUser(r.Context(), tx, t, in.Role); err != nil { // plan: objects + admin seats
				return err
			}
			// Account is merged on later SSO login/sync via email/UPN.
			userID, err = store.CreateUser(r.Context(), tx, tenantID, nil, in.Email, in.DisplayName, in.Role)
			return err
		default:
			return err
		}
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if existing {
		// Existing account: discard old credentials and sessions (with the old role) – setup via link.
		if err := store.DeleteCredential(r.Context(), s.DB.Sys, userID); err != nil {
			s.fail(w, r, err)
			return
		}
		s.Sessions.DestroyUser(r.Context(), userID)
	}
	token := auth.RandomToken(32)
	expires := time.Now().Add(7 * 24 * time.Hour)
	if err := store.CreateInvitation(r.Context(), s.DB.Sys, tenantID, userID, in.Role, hashToken(token), expires, principal(r).UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: admin invited", "tenant", tenantID, "by", principal(r).UserID, "user", userID,
		"role", in.Role, "existing", existing, "critical", true)
	slug := ""
	if t, err := s.tenant(r.Context(), tenantID); err == nil {
		slug = t.Slug
	}
	writeJSON(w, 201, map[string]any{"link": s.tenantURL(slug) + "/invite/" + token, "expiresAt": expires})
}

// adminResetLogin: super admin resets another admin's password + TOTP. The old credentials
// are deleted immediately; the admin sets up both again via a new invite link (7 days).
//
// Manual tenants: for employees/players, org admins may reset too; the person
// then receives an email with code/link and sets a new password (TOTP is removed as well).
func (s *Server) adminResetLogin(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if id == principal(r).UserID {
		writeErr(w, 400, "cannot_reset_self")
		return
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUser(r.Context(), tx, id)
		return err
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !store.IsAdminRole(u.Role) {
		if !t.Settings.IsManual() {
			writeErr(w, 400, "not_admin")
			return
		}
		s.resetManualLogin(w, r, t, u)
		return
	}
	if !requireSuper(w, r) {
		return
	}
	if err := store.DeleteCredential(r.Context(), s.DB.Sys, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Sessions.DestroyUser(r.Context(), u.ID)
	token := auth.RandomToken(32)
	expires := time.Now().Add(7 * 24 * time.Hour)
	if err := store.CreateInvitation(r.Context(), s.DB.Sys, t.ID, u.ID, u.Role, hashToken(token), expires, principal(r).UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: admin login reset", "by", principal(r).UserID, "user", u.ID, "tenant", t.ID,
		"role", u.Role, "critical", true)
	writeJSON(w, 201, map[string]any{"link": s.tenantURL(t.Slug) + "/invite/" + token, "expiresAt": expires})
}

func (s *Server) adminInvitations(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	list, err := store.ListInvitations(r.Context(), s.DB.Sys, tenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"invitations": list})
}

// Invite links (/invite/<token>, GET/POST /api/auth/invite/{token}) serve two purposes:
//   - admin invitations/resets by the super admin (7 days): set a password, then the mandatory TOTP setup;
//   - personal player invitations mailed by an admin (manual tenants, 14 days – see sendInvitation): set a
//     password and the session starts right away. The link came by email, so it proves the address – no extra
//     email code.
// Tokens are single use and stored only as SHA-256 hashes.

const (
	inviteGetPerIP    = 60 // GET /auth/invite/{token} per IP and 15 minutes
	inviteAcceptPerIP = 20 // POST per IP and 15 minutes
	inviteTriesPerTok = 10 // POST per token and 15 minutes
)

// loadInvite resolves the token from the URL. ok=false: the error response has been written – 404 invite_invalid
// (unknown/replaced), 410 invite_used / invite_expired (with the tenant's loginUrl), 403 wrong_host /
// account_disabled / tenant_inactive.
func (s *Server) loadInvite(w http.ResponseWriter, r *http.Request) (store.Invitation, bool) {
	inv, err := store.GetInvitation(r.Context(), s.DB.Sys, hashToken(chi.URLParam(r, "token")))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return inv, false
		}
		writeErr(w, http.StatusNotFound, "invite_invalid")
		return inv, false
	}
	gone := func(code string) {
		writeJSON(w, http.StatusGone, map[string]string{"error": code, "loginUrl": s.tenantLoginURL(inv.TenantSlug)})
	}
	switch {
	case inv.AcceptedAt != nil:
		gone("invite_used")
		return inv, false
	case inv.ExpiresAt.Before(time.Now()):
		gone("invite_expired")
		return inv, false
	case !inv.AccountEnabled:
		writeErr(w, http.StatusForbidden, "account_disabled")
		return inv, false
	}
	role := inv.UserRole
	if store.IsAdminRole(inv.Role) {
		role = inv.Role
	}
	if code := s.loginHostError(r, inv.TenantID, role); code != "" { // subdomain mode: link of another tenant
		writeErr(w, http.StatusForbidden, code)
		return inv, false
	}
	t, err := s.tenant(r.Context(), inv.TenantID)
	if err != nil {
		s.fail(w, r, err)
		return inv, false
	}
	if loginBlocked(t, role) {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return inv, false
	}
	return inv, true
}

// inviteNeedsTOTP: admin roles keep the mandatory second factor; players just set a password.
func (s *Server) inviteNeedsTOTP(ctx context.Context, inv store.Invitation) bool {
	return store.IsAdminRole(inv.Role) || store.IsAdminRole(inv.UserRole) || s.inviteElevates(ctx, inv) ||
		s.superElevated(ctx, inv.UserID) // proven earlier
}

// inviteElevates: accepting the link proves an address in SUPER_ADMIN_EMAILS (or the address of a super admin
// account elsewhere) that is still the account's email → the login is elevated (elevation.go) and admin rules (TOTP)
// apply.
func (s *Server) inviteElevates(ctx context.Context, inv store.Invitation) bool {
	if inv.SentTo == "" || !strings.EqualFold(inv.SentTo, inv.Email) {
		return false
	}
	if s.isSuperAdminEmail(inv.SentTo) {
		return true
	}
	exists, err := store.SuperAdminEmailExists(ctx, s.DB.Sys, inv.SentTo)
	return err != nil || exists // on DB errors assume admin rules
}

// invitePlayAvailable: may the invitation be accepted without a password ("play now", email-only session)? Only
// in manual tenants and never under admin rules.
func (s *Server) invitePlayAvailable(ctx context.Context, inv store.Invitation) bool {
	if s.inviteNeedsTOTP(ctx, inv) {
		return false
	}
	t, err := s.tenant(ctx, inv.TenantID)
	return err == nil && t.Settings.IsManual()
}

// getInvite: GET /api/auth/invite/{token} → {email, displayName, tenantName, role, totpRequired, playAvailable,
// passwordMinLength, loginUrl}.
func (s *Server) getInvite(w http.ResponseWriter, r *http.Request) {
	if s.limit(r.Context(), "invget:ip:"+clientIP(r), inviteGetPerIP, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	inv, ok := s.loadInvite(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"email": inv.Email, "displayName": inv.Name, "tenantName": inv.TenantName, "role": inv.Role,
		"totpRequired": s.inviteNeedsTOTP(r.Context(), inv), "playAvailable": s.invitePlayAvailable(r.Context(), inv),
		"passwordMinLength": minPasswordLen, "loginUrl": s.tenantLoginURL(inv.TenantSlug)})
}

// acceptInvite: POST /api/auth/invite/{token} {mode: "play"|"password" (default), password?}.
//   - password: sets the password. Admins continue with the (mandatory) TOTP setup; players are signed in directly
//     with a long session (the mailed link proves the address, so even a weak password counts as "weak password +
//     email code").
//   - play: no password, email-only session (7 days); refused with 400 password_required under admin rules.
//
// Either way the link is single use, the address counts as verified, and existing credentials and sessions of the
// account are discarded (whoever uses the link sets up access from scratch). Same first-login effects as a normal
// login (first login, unlock, invite code).
func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.limit(ctx, "invacc:ip:"+clientIP(r), inviteAcceptPerIP, 15*time.Minute) ||
		s.limit(ctx, "invacc:t:"+hashToken(chi.URLParam(r, "token")), inviteTriesPerTok, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var in struct {
		Mode     string `json:"mode"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	mode, ok := normalizeMode(in.Mode)
	if !ok {
		writeErr(w, 400, "bad_request")
		return
	}
	if mode == "password" {
		if code := validPassword(in.Password); code != "" {
			writeErr(w, 400, code)
			return
		}
	}
	inv, ok := s.loadInvite(w, r)
	if !ok {
		return
	}
	if mode == "play" && !s.invitePlayAvailable(ctx, inv) {
		writeErr(w, 400, errPasswordRequired)
		return
	}
	var hash, strength string
	if mode == "password" {
		var err error
		if hash, strength, err = s.hashPassword(ctx, inv.TenantID, inv.UserID, in.Password); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	claimed, err := store.ClaimInvitation(ctx, s.DB.Sys, inv.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !claimed { // used in the meantime (concurrent request)
		writeJSON(w, http.StatusGone, map[string]string{"error": "invite_used", "loginUrl": s.tenantLoginURL(inv.TenantSlug)})
		return
	}
	if err := store.DeleteCredential(ctx, s.DB.Sys, inv.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Sessions.DestroyUser(ctx, inv.UserID)
	if mode == "password" {
		if err := store.SetPassword(ctx, s.DB.Sys, inv.UserID, hash, strength); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// The link was mailed to the address (or handed out by a super admin): it proves that address (elevation.go).
	if err := store.MarkEmailVerified(ctx, s.DB.Sys, inv.UserID, inv.SentTo); err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.inviteNeedsTOTP(ctx, inv) {
		slog.InfoContext(r.Context(), "audit: invitation accepted", "tenant", inv.TenantSlug, "user", inv.UserID, "mode", mode,
			"critical", true)
		ref := s.inviteRefCode(ctx, inv) // player invitation: credit the inviting relative like a referral
		if mode == "play" {
			s.finishLocalLogin(w, r, inv.TenantID, inv.UserID, inv.UserRole, inv.Email, ref, "invite", proofEmail)
		} else {
			s.finishLocalLogin(w, r, inv.TenantID, inv.UserID, inv.UserRole, inv.Email, ref, "invite", proofFull)
		}
		s.familyInviteJoined(ctx, inv) // family: anchors, kids mode under 14
		return
	}
	resp, err := s.newChallenge(r, store.LocalAccount{UserID: inv.UserID, TenantID: inv.TenantID, Email: inv.Email, Role: inv.Role},
		store.LocalCredential{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, resp)
}

// clientIP: remote address without port (RealIP middleware has already applied X-Forwarded-For/X-Real-IP).
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
