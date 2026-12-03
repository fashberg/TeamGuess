// Package auth: sessions (Redis), Entra ID OIDC login and request context.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	CookieName = "tg_session"
	sessionTTL = 30 * 24 * time.Hour // inactivity (sliding)
	// MaxSessionAge: absolute lifetime from login – after that a new sign-in is required, even with daily use.
	MaxSessionAge = 30 * 24 * time.Hour

	// Session levels (manual sign-in, api/login_levels.go). "" = standard: sessionTTL sliding, MaxSessionAge absolute
	// (SSO, admins, older sessions).
	//   - LevelEmail: the login only proved control of the email address (invite link "play now", email code without
	//     a password) → EmailSessionAge absolute from the login, never renewed beyond it.
	//   - LevelLong: a real credential (medium/strong password, weak password + email code, password + TOTP,
	//     passkey) → sliding LongSessionTTL without an absolute limit ("unlimited" for users).
	// SSOSessionAge: sessions from an SSO sign-in (Entra) end at most this long after the login (Principal.SSO,
	// absolute, never extended – not even by a later password/passkey upgrade); then a new SSO sign-in is required.
	SSOSessionAge = 20 * time.Hour
	// DemoSessionAge: sessions of anonymous demo guests (Principal.Demo) end this long after the login – absolute,
	// never extended or upgraded. Guests have no credentials, so the account is dead afterwards and its data and
	// uploads are purged by the demo guest cleanup (game.CleanupExpiredGuests).
	DemoSessionAge  = 60 * time.Minute
	LevelEmail      = "email"
	LevelLong       = "long"
	EmailSessionAge = 7 * 24 * time.Hour
	LongSessionTTL  = 365 * 24 * time.Hour // inactivity limit of long sessions
	// cookieRenewAfter: long sessions re-issue their cookie after this time so the browser's copy slides too.
	cookieRenewAfter = 7 * 24 * time.Hour
)

type Principal struct {
	UserID   uuid.UUID `json:"userId"`
	TenantID uuid.UUID `json:"tenantId"`
	Role     string    `json:"role"`
	Email    string    `json:"email"`
	LoginAt  int64     `json:"loginAt,omitempty"` // Unix seconds of the login (absolute lifetime)
	// AuthLevel: LevelEmail | LevelLong | "" (standard), see the constants. ExpiresAt: absolute end (Unix seconds) of
	// an email session. CookieAt: when a long session's cookie was last issued.
	AuthLevel string `json:"authLevel,omitempty"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	CookieAt  int64  `json:"cookieAt,omitempty"`
	// SSO: the session comes from an SSO sign-in – ExpiresAt is fixed to LoginAt + SSOSessionAge (prepare/Upgrade).
	SSO bool `json:"sso,omitempty"`
	// Demo: session of an anonymous demo guest – ExpiresAt is fixed to LoginAt + DemoSessionAge (prepare/Upgrade).
	Demo bool `json:"demo,omitempty"`
	// RenewCookie (per request, never stored): Load asks the caller to re-issue the cookie (RenewCookie method).
	RenewCookie bool `json:"-"`
	// Impersonation ("sudo", api/impersonate.go): an admin acts as this person; nil otherwise.
	Impersonation *Impersonation `json:"impersonation,omitempty"`
	// SuperAdmin: the session is elevated to super_admin (never written to users.role) – created through the
	// tenant "enter" handoff (api/enter.go) or by a login that proved control of an address in SUPER_ADMIN_EMAILS
	// (api/elevation.go). requireAuth turns Role into super_admin for such sessions.
	SuperAdmin bool `json:"superAdmin,omitempty"`
	// Visitor: a super admin inside a tenant where they have no account of their own (enter handoff). UserID is
	// then the home account (another tenant), TenantID the visited tenant; only /api/me and /api/admin/* work.
	Visitor *Visitor `json:"visitor,omitempty"`
	// Admin mode (per request, never stored): staff (moderator/admin) act as ordinary players unless they switched
	// admin mode on; then Elevated is set and Role is their real role. RealRole keeps the real role otherwise.
	Elevated bool   `json:"-"`
	RealRole string `json:"-"`
}

// Impersonation: who started it and how it ends.
type Impersonation struct {
	By        Principal `json:"by"`              // the admin's own principal (incl. elevation/visitor state)
	Name      string    `json:"name"`            // the admin's display name (app bar)
	Photo     string    `json:"photo,omitempty"` // the admin's photo key
	Restore   bool      `json:"restore"`         // same session: ending restores By; otherwise the session is destroyed
	ReturnURL string    `json:"returnUrl"`       // where the browser goes after ending
}

// Visitor: the home account of a visiting super admin.
type Visitor struct {
	HomeTenantID uuid.UUID `json:"homeTenantId"`
	Name         string    `json:"name"`            // display name of the home account
	Photo        string    `json:"photo,omitempty"` // photo key of the home account
}

// AccountTenantID: the tenant the principal's own account (UserID) lives in.
func (p Principal) AccountTenantID() uuid.UUID {
	if p.Visitor != nil {
		return p.Visitor.HomeTenantID
	}
	return p.TenantID
}

// EmailOnly: the session rests on a proven email address only (7 days absolute).
func (p Principal) EmailOnly() bool { return p.AuthLevel == LevelEmail }

// SessionExpiresAt: the absolute end of the session; nil for long (sliding, "unlimited") sessions.
func (p Principal) SessionExpiresAt() *time.Time {
	var t time.Time
	switch {
	case p.AuthLevel == LevelLong && p.ExpiresAt > 0: // long level with an absolute end (SSO sign-in)
		t = time.Unix(p.ExpiresAt, 0)
	case p.AuthLevel == LevelLong:
		return nil
	case p.AuthLevel == LevelEmail && p.ExpiresAt > 0:
		t = time.Unix(p.ExpiresAt, 0)
	case p.LoginAt > 0:
		t = time.Unix(p.LoginAt, 0).Add(MaxSessionAge)
	default:
		return nil
	}
	if p.ExpiresAt > 0 && time.Unix(p.ExpiresAt, 0).Before(t) {
		t = time.Unix(p.ExpiresAt, 0)
	}
	return &t
}

// ttl: how long the session may live from now on (≤ 0 = expired).
func (p Principal) ttl(now time.Time) time.Duration {
	var left time.Duration
	switch p.AuthLevel {
	case LevelLong:
		left = LongSessionTTL
	case LevelEmail:
		left = min(sessionTTL, time.Unix(p.ExpiresAt, 0).Sub(now))
	default:
		left = min(sessionTTL, time.Unix(p.LoginAt, 0).Add(MaxSessionAge).Sub(now))
	}
	if p.ExpiresAt > 0 { // an absolute end always wins
		left = min(left, time.Unix(p.ExpiresAt, 0).Sub(now))
	}
	return left
}

// prepare fills the level-dependent fields of a new or upgraded session.
func (p *Principal) prepare(now time.Time) {
	if p.LoginAt == 0 {
		p.LoginAt = now.Unix()
	}
	switch p.AuthLevel {
	case LevelEmail:
		if p.ExpiresAt == 0 {
			p.ExpiresAt = time.Unix(p.LoginAt, 0).Add(EmailSessionAge).Unix()
		}
	case LevelLong:
		p.ExpiresAt = 0
		p.CookieAt = now.Unix()
	}
	if p.SSO { // SSO sign-in: absolute end, whatever the level
		p.ExpiresAt = time.Unix(p.LoginAt, 0).Add(SSOSessionAge).Unix()
	}
	if p.Demo { // demo guest: short absolute end, whatever the level
		p.ExpiresAt = time.Unix(p.LoginAt, 0).Add(DemoSessionAge).Unix()
	}
}

func (p Principal) IsSuperAdmin() bool  { return p.Role == "super_admin" }
func (p Principal) IsTenantAdmin() bool { return p.Role == "tenant_admin" || p.Role == "super_admin" }

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

type Sessions struct {
	rdb    *redis.Client
	secure bool
	// OnDestroyUser is called after DestroyUser/DestroyOthers (e.g. to close WebSockets);
	// exceptRef is the reference of the remaining session ("" = none).
	OnDestroyUser func(ctx context.Context, userID uuid.UUID, exceptRef string)
}

// Ref: non-reversible reference to a session token (e.g. for WebSocket connections).
func Ref(token string) string {
	sum := sha256.Sum256([]byte("sessref:" + token))
	return hex.EncodeToString(sum[:16])
}

// CurrentRef returns the reference of the session from the cookie ("" without cookie).
func (s *Sessions) CurrentRef(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		return Ref(c.Value)
	}
	return ""
}

// Exists: the request's session still exists (without extending it).
func (s *Sessions) Exists(ctx context.Context, r *http.Request) bool {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return false
	}
	n, err := s.rdb.Exists(ctx, "sess:"+c.Value).Result()
	return err != nil || n > 0 // Redis error: don't disconnect
}

func NewSessions(rdb *redis.Client, secure bool) *Sessions {
	return &Sessions{rdb: rdb, secure: secure}
}

func RandomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Sessions) Create(ctx context.Context, w http.ResponseWriter, p Principal) error {
	_, err := s.CreateSession(ctx, w, p)
	return err
}

// CreateSession creates the session and returns the stored principal (with the level fields filled in).
func (s *Sessions) CreateSession(ctx context.Context, w http.ResponseWriter, p Principal) (Principal, error) {
	token := RandomToken(32)
	now := time.Now()
	p.RenewCookie = false
	p.prepare(now)
	ttl := p.ttl(now)
	if ttl <= 0 { // already past its end (e.g. a kept LoginAt): Load rejects it, Redis drops it right away
		ttl = time.Second
	}
	b, _ := json.Marshal(p)
	if err := s.rdb.Set(ctx, "sess:"+token, b, ttl).Err(); err != nil {
		return p, err
	}
	// Index per person → allows ending all sessions (e.g. after an access reset); impersonation sessions belong to
	// the super admin
	s.index(ctx, p, token, ttl)
	s.setCookie(w, token, ttl)
	return p, nil
}

// owner: the account whose index holds the session (impersonation sessions belong to the admin).
func (p Principal) owner() uuid.UUID {
	if p.Impersonation != nil {
		return p.Impersonation.By.UserID
	}
	return p.UserID
}

// index adds the token to the person's session index and keeps the index alive at least as long as the session
// (a shorter session must never shorten the index of a long one – "sign out everywhere" relies on it).
func (s *Sessions) index(ctx context.Context, p Principal, token string, ttl time.Duration) {
	idx := "usess:" + p.owner().String()
	if token != "" {
		s.rdb.SAdd(ctx, idx, token)
	}
	s.rdb.ExpireNX(ctx, idx, ttl)
	s.rdb.ExpireGT(ctx, idx, ttl)
}

func (s *Sessions) setCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: token, Path: "/", HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
}

var ErrNoSession = errors.New("keine Session")

// Load reads the session from the cookie and extends it (sliding expiration up to the level's limit: standard
// sessions at most MaxSessionAge after the login, email sessions never beyond ExpiresAt, long sessions slide by
// LongSessionTTL). For long sessions RenewCookie asks the caller to re-issue the cookie now and then.
func (s *Sessions) Load(ctx context.Context, r *http.Request) (Principal, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return Principal{}, ErrNoSession
	}
	key := "sess:" + c.Value
	raw, err := s.rdb.Get(ctx, key).Bytes()
	if err != nil {
		return Principal{}, ErrNoSession
	}
	var p Principal
	if err := json.Unmarshal(raw, &p); err != nil {
		return Principal{}, ErrNoSession
	}
	now := time.Now()
	if p.LoginAt == 0 { // legacy session without login time: start counting now
		p.LoginAt = now.Unix()
		b, _ := json.Marshal(p)
		s.rdb.Set(ctx, key, b, sessionTTL)
	}
	if p.AuthLevel == LevelEmail && p.ExpiresAt == 0 { // never without an absolute end
		p.ExpiresAt = time.Unix(p.LoginAt, 0).Add(EmailSessionAge).Unix()
	}
	left := p.ttl(now)
	if left <= 0 {
		s.rdb.Del(ctx, key)
		return Principal{}, ErrNoSession
	}
	if p.AuthLevel == LevelLong && now.Sub(time.Unix(p.CookieAt, 0)) > cookieRenewAfter {
		p.CookieAt = now.Unix()
		b, _ := json.Marshal(p)
		s.rdb.Set(ctx, key, b, left)
		s.index(ctx, p, "", left)
		p.RenewCookie = true
		return p, nil
	}
	s.rdb.Expire(ctx, key, left)
	return p, nil
}

// RenewCookie re-issues the request's session cookie with the session's remaining lifetime (long sessions, see
// Load).
func (s *Sessions) RenewCookie(w http.ResponseWriter, r *http.Request, p Principal) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return
	}
	if ttl := p.ttl(time.Now()); ttl > 0 {
		s.setCookie(w, c.Value, ttl)
	}
}

// Upgrade changes the level of the request's stored session (e.g. to LevelLong after a password or passkey was set)
// and re-issues the cookie with the new lifetime. It works on the stored data (not the per-request principal with
// admin mode/elevation applied). The token stays the same (open WebSockets keep working).
func (s *Sessions) Upgrade(ctx context.Context, w http.ResponseWriter, r *http.Request, level string) (Principal, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return Principal{}, ErrNoSession
	}
	key := "sess:" + c.Value
	raw, err := s.rdb.Get(ctx, key).Bytes()
	var p Principal
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return Principal{}, ErrNoSession
	}
	now := time.Now()
	p.AuthLevel, p.ExpiresAt = level, 0
	p.prepare(now)
	ttl := p.ttl(now)
	if ttl <= 0 {
		return p, ErrNoSession
	}
	b, _ := json.Marshal(p)
	if err := s.rdb.Set(ctx, key, b, ttl).Err(); err != nil {
		return p, err
	}
	s.index(ctx, p, c.Value, ttl)
	s.setCookie(w, c.Value, ttl)
	return p, nil
}

// Update overwrites the session data (e.g. after a role change).
func (s *Sessions) Update(ctx context.Context, r *http.Request, p Principal) {
	if c, err := r.Cookie(CookieName); err == nil {
		b, _ := json.Marshal(p)
		s.rdb.Set(ctx, "sess:"+c.Value, b, redis.KeepTTL)
	}
}

// DestroyUser ends all (indexed) sessions of a person.
func (s *Sessions) DestroyUser(ctx context.Context, userID uuid.UUID) {
	idx := "usess:" + userID.String()
	tokens, _ := s.rdb.SMembers(ctx, idx).Result()
	for _, t := range tokens {
		s.rdb.Del(ctx, "sess:"+t)
	}
	s.rdb.Del(ctx, idx)
	if s.OnDestroyUser != nil {
		s.OnDestroyUser(ctx, userID, "")
	}
}

// DestroyOthers ends all sessions of a person except the request's (e.g. after a password change).
func (s *Sessions) DestroyOthers(ctx context.Context, r *http.Request, userID uuid.UUID) {
	keep := ""
	if c, err := r.Cookie(CookieName); err == nil {
		keep = c.Value
	}
	idx := "usess:" + userID.String()
	tokens, _ := s.rdb.SMembers(ctx, idx).Result()
	for _, t := range tokens {
		if t != keep {
			s.rdb.Del(ctx, "sess:"+t)
			s.rdb.SRem(ctx, idx, t)
		}
	}
	if s.OnDestroyUser != nil {
		ref := ""
		if keep != "" {
			ref = Ref(keep)
		}
		s.OnDestroyUser(ctx, userID, ref)
	}
}

func (s *Sessions) Destroy(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		s.rdb.Del(ctx, "sess:"+c.Value)
	}
	// same attributes as when setting, otherwise browsers sometimes ignore the deletion
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
}
