package api

// Passkeys (WebAuthn, github.com/go-webauthn/webauthn): discoverable credentials with mandatory user verification
// as a login method. A passkey with user verification counts as two factors – no TOTP step, also for admins.
//
//   - RP ID: subdomain mode → BASE_DOMAIN (one passkey works on all subdomains incl. admin); single mode → the host
//     of PUBLIC_URL. Allowed origin: the validated origin of the request (requestOrigin).
//   - user handle = the user id bytes; credentials are looked up by id across tenants at login (DB.Sys) and the host
//     rules apply as for passwords (loginHostError: other tenant → wrong_host, admin host → admin_only).
//   - Challenges live in Redis for 5 minutes (registration: per account, login: per random id, single use).
//   - Only accounts that can sign in locally get passkeys: manual tenants (email code/password) or admins with a
//     local password in SSO tenants. Everyone else in an SSO tenant keeps signing in through their IdP (MFA/conditional
//     access) – also with a leftover passkey or password (sso_managed.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

const (
	passkeyChallengeTTL = 5 * time.Minute
	passkeyMaxBody      = 64 << 10
	passkeyNameMax      = 64
)

// rpID: the WebAuthn relying party id.
func (s *Server) rpID() string {
	if s.subdomainMode() {
		return s.Cfg.BaseDomain
	}
	if u, err := url.Parse(s.Cfg.PublicURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}

// webAuthn: relying party for the request's (validated) origin.
func (s *Server) webAuthn(r *http.Request) (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyChallengeTTL, TimeoutUVD: passkeyChallengeTTL}
	return webauthn.New(&webauthn.Config{
		RPID:                  s.rpID(),
		RPDisplayName:         "TeamGuess",
		RPOrigins:             []string{s.requestOrigin(r)},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

// pkUser adapts an account to webauthn.User.
type pkUser struct {
	id            uuid.UUID
	name, display string
	creds         []webauthn.Credential
}

func (u pkUser) WebAuthnID() []byte                         { b := u.id; return b[:] }
func (u pkUser) WebAuthnName() string                       { return u.name }
func (u pkUser) WebAuthnDisplayName() string                { return u.display }
func (u pkUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func pkCredential(p store.Passkey) webauthn.Credential {
	ts := make([]protocol.AuthenticatorTransport, 0, len(p.Transports))
	for _, t := range p.Transports {
		ts = append(ts, protocol.AuthenticatorTransport(t))
	}
	return webauthn.Credential{ID: p.CredentialID, PublicKey: p.PublicKey, AttestationType: "none", Transport: ts,
		Flags:         webauthn.CredentialFlags{UserPresent: true, UserVerified: true, BackupEligible: p.BackupEligible, BackupState: p.BackupState},
		Authenticator: webauthn.Authenticator{AAGUID: p.AAGUID, SignCount: uint32(p.SignCount)}}
}

// passkeyAllowed: the account may register/use passkeys (see the package comment).
func (s *Server) passkeyAllowed(ctx context.Context, t store.Tenant, u store.User) bool {
	if u.Guest || t.Settings.Demo {
		return false
	}
	if eff, _ := s.elevatedRole(ctx, u.ID, u.Role); ssoOnly(t, eff) { // SSO tenant: only admins (sso_managed.go)
		return false
	}
	if t.Settings.IsManual() {
		return true
	}
	_, err := store.GetCredential(ctx, s.DB.Sys, u.ID)
	return err == nil
}

// passkeysAvailable: GET /api/me/security → "passkeys" (may the current principal manage passkeys?).
func (s *Server) passkeysAvailable(ctx context.Context, t store.Tenant, p auth.Principal) bool {
	if p.Visitor != nil || p.Impersonation != nil {
		return false
	}
	u, err := s.myUser(ctx, p)
	return err == nil && s.passkeyAllowed(ctx, t, u)
}

func (s *Server) myUser(ctx context.Context, p auth.Principal) (store.User, error) {
	var u store.User
	err := s.DB.InTenant(ctx, p.TenantID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(ctx, tx, p.UserID)
		return e
	})
	return u, err
}

func sessionJSON(s *webauthn.SessionData) []byte {
	b, _ := json.Marshal(s)
	return b
}

func passkeyRegKey(userID uuid.UUID) string { return "pkreg:" + userID.String() }
func passkeyLoginKey(id string) string      { return "pklogin:" + id }

// ---- own passkeys (/api/me/passkeys, noImpersonation, not for visitors) ----

type passkeyView struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func viewPasskey(p store.Passkey) passkeyView {
	return passkeyView{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt}
}

// myPasskeys: GET /api/me/passkeys → {passkeys}.
func (s *Server) myPasskeys(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var list []store.Passkey
	if err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
		var e error
		list, e = store.ListPasskeys(r.Context(), tx, p.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	out := []passkeyView{}
	for _, k := range list {
		out = append(out, viewPasskey(k))
	}
	writeJSON(w, 200, map[string]any{"passkeys": out})
}

// passkeyRegisterStart: POST /api/me/passkeys/register/start → {publicKey} (existing credentials excluded).
func (s *Server) passkeyRegisterStart(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if s.refuseSSOManaged(w, r) {
		return
	}
	u, err := s.myUser(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.passkeyAllowed(r.Context(), t, u) {
		writeErr(w, http.StatusForbidden, "passkeys_unavailable")
		return
	}
	if p.EmailOnly() && !s.recentlyAuthed(r, p) { // email-only session: fresh login or email code first (login_levels.go)
		writeErr(w, http.StatusForbidden, "reauth_required")
		return
	}
	var list []store.Passkey
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		list, e = store.ListPasskeys(r.Context(), tx, u.ID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if len(list) >= store.MaxPasskeysPerUser {
		writeErr(w, http.StatusConflict, "too_many_passkeys")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(list))
	for _, k := range list {
		c := pkCredential(k)
		exclude = append(exclude, c.Descriptor())
	}
	name := u.Email
	if !store.HasMailbox(name) {
		name = u.DisplayName
	}
	// one RP ID for all tenants: the tenant in the names tells the accounts apart in the browser's passkey picker
	name += " (" + t.Name + ")"
	creation, session, err := wa.BeginRegistration(pkUser{id: u.ID, name: name, display: u.DisplayName + " – " + t.Name},
		webauthn.WithExclusions(exclude), webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.RDB.Set(r.Context(), passkeyRegKey(u.ID), sessionJSON(session), passkeyChallengeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, creation)
}

// passkeyRegisterFinish: POST /api/me/passkeys/register/finish?name=<label>, body = RegistrationResponseJSON
// → {passkey, sessionExpiresAt}. A passkey upgrades the current session to the long level (non-admins in manual
// tenants, login_levels.go).
func (s *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if s.refuseSSOManaged(w, r) {
		return
	}
	raw, err := s.RDB.GetDel(r.Context(), passkeyRegKey(p.UserID)).Bytes()
	var session webauthn.SessionData
	if err != nil || json.Unmarshal(raw, &session) != nil {
		writeErr(w, http.StatusGone, "challenge_expired")
		return
	}
	u, err := s.myUser(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.passkeyAllowed(r.Context(), t, u) {
		writeErr(w, http.StatusForbidden, "passkeys_unavailable")
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(io.LimitReader(r.Body, passkeyMaxBody))
	if err != nil {
		writeErr(w, 400, "passkey_invalid")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cred, err := wa.CreateCredential(pkUser{id: u.ID, name: u.Email, display: u.DisplayName}, session, parsed)
	if err != nil || !cred.Flags.UserVerified {
		slog.WarnContext(r.Context(), "passkey registration failed", "user", u.ID, "err", err)
		writeErr(w, 400, "passkey_invalid")
		return
	}
	name := passkeyName(r.URL.Query().Get("name"))
	ts := make([]string, 0, len(cred.Transport))
	for _, tr := range cred.Transport {
		ts = append(ts, string(tr))
	}
	var created store.Passkey
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		list, e := store.ListPasskeys(r.Context(), tx, u.ID)
		if e != nil {
			return e
		}
		if len(list) >= store.MaxPasskeysPerUser {
			return httpErr{status: http.StatusConflict, code: "too_many_passkeys"}
		}
		created, e = store.CreatePasskey(r.Context(), tx, store.Passkey{TenantID: t.ID, UserID: u.ID, CredentialID: cred.ID,
			PublicKey: cred.PublicKey, SignCount: int64(cred.Authenticator.SignCount), AAGUID: cred.Authenticator.AAGUID,
			Transports: ts, BackupEligible: cred.Flags.BackupEligible, BackupState: cred.Flags.BackupState, Name: name})
		return e
	})
	if errors.Is(err, store.ErrPasskeyExists) {
		writeErr(w, http.StatusConflict, "passkey_exists")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: passkey added", "tenant", t.ID, "user", u.ID, "by", u.ID, "passkey", created.ID,
		"critical", true)
	p = s.upgradeSession(w, r, t, p)
	writeJSON(w, 200, map[string]any{"passkey": viewPasskey(created), "sessionExpiresAt": p.SessionExpiresAt()})
}

// passkeyName: trimmed label, at most passkeyNameMax characters ("Passkey" when empty).
func passkeyName(n string) string {
	n = strings.Join(strings.Fields(n), " ")
	if !utf8.ValidString(n) {
		n = strings.ToValidUTF8(n, "")
	}
	if r := []rune(n); len(r) > passkeyNameMax {
		n = string(r[:passkeyNameMax])
	}
	if n == "" {
		n = "Passkey"
	}
	return n
}

// renamePasskey: PUT /api/me/passkeys/{id} {name} → 204.
func (s *Server) renamePasskey(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if s.refuseSSOManaged(w, r) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var ok bool
	if err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
		var e error
		ok, e = store.RenamePasskey(r.Context(), tx, p.UserID, id, passkeyName(in.Name))
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	slog.InfoContext(r.Context(), "audit: passkey renamed", "tenant", p.TenantID, "user", p.UserID, "by", p.UserID,
		"passkey", id, "critical", true)
	w.WriteHeader(http.StatusNoContent)
}

// deletePasskey: DELETE /api/me/passkeys/{id} → 204.
func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if s.refuseSSOManaged(w, r) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var ok bool
	if err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
		var e error
		ok, e = store.DeletePasskey(r.Context(), tx, p.UserID, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	slog.InfoContext(r.Context(), "audit: passkey deleted", "tenant", p.TenantID, "user", p.UserID, "by", p.UserID,
		"passkey", id, "critical", true)
	w.WriteHeader(http.StatusNoContent)
}

// ---- login (/api/auth/passkey/*) ----

const (
	passkeyStartsPerIP   = 60 // per IP and 15 minutes
	passkeyFinishesPerIP = 30
)

// passkeyLoginStart: POST /api/auth/passkey/start → {id, publicKey} (empty allowCredentials: discoverable login,
// also for conditional UI / autofill).
func (s *Server) passkeyLoginStart(w http.ResponseWriter, r *http.Request) {
	if s.host(r).Mode == hostLanding {
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	if s.limit(r.Context(), "pkstart:ip:"+clientIP(r), passkeyStartsPerIP, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	assertion, session, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := auth.RandomToken(24)
	if err := s.RDB.Set(r.Context(), passkeyLoginKey(id), sessionJSON(session), passkeyChallengeTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "publicKey": assertion.Response})
}

// passkeyLoginFinish: POST /api/auth/passkey/finish?id=<id>, body = AuthenticationResponseJSON → like a finished
// local login ({ok} + session cookie).
func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	invalid := func(reason string, attrs ...any) {
		logLoginFailed(r, "passkey", reason, attrs...)
		writeErr(w, http.StatusUnauthorized, "passkey_invalid")
	}
	if s.host(r).Mode == hostLanding {
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	if s.limit(r.Context(), "pkfinish:ip:"+clientIP(r), passkeyFinishesPerIP, 15*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	id := r.URL.Query().Get("id")
	raw, err := s.RDB.GetDel(r.Context(), passkeyLoginKey(id)).Bytes() // single use
	var session webauthn.SessionData
	if id == "" || err != nil || json.Unmarshal(raw, &session) != nil {
		invalid("challenge_expired")
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(io.LimitReader(r.Body, passkeyMaxBody))
	if err != nil {
		invalid("bad_response")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var pk store.Passkey
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		k, err := store.PasskeyByCredentialID(r.Context(), s.DB.Sys, rawID)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(userHandle, k.UserID[:]) {
			return nil, errors.New("user handle mismatch")
		}
		pk = k
		return pkUser{id: k.UserID, creds: []webauthn.Credential{pkCredential(k)}}, nil
	}
	_, cred, err := wa.ValidatePasskeyLogin(handler, session, parsed)
	if err != nil {
		invalid("invalid_assertion", "err", err.Error())
		return
	}
	if cred.Authenticator.CloneWarning {
		invalid("clone_warning", "user", pk.UserID)
		return
	}
	if err := store.TouchPasskey(r.Context(), s.DB.Sys, pk.ID, int64(cred.Authenticator.SignCount), cred.Flags.BackupState); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.tenant(r.Context(), pk.TenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), pk.TenantID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, pk.UserID)
		return e
	}); err != nil {
		invalid("unknown_account")
		return
	}
	if !u.AccountEnabled || u.DeletedAt != nil {
		logLoginFailed(r, "passkey", "account_disabled", "user", u.ID)
		writeErr(w, http.StatusForbidden, "account_disabled")
		return
	}
	if !s.passkeyAllowed(r.Context(), t, u) {
		invalid("not_allowed", "user", u.ID)
		return
	}
	s.finishLocalLogin(w, r, t.ID, u.ID, u.Role, u.Email, "", "passkey", proofFull) // host rules, tenant_inactive, elevation
}
