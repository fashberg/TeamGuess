package api

// OAuth 2.1 authorization server for the MCP server (mcp.go), following the MCP authorization spec so that
// Claude (custom connectors, Claude Desktop, Claude Code) and other MCP clients can connect on their own:
//
//	GET  /.well-known/oauth-protected-resource[/api/mcp]   RFC 9728 protected resource metadata
//	GET  /.well-known/oauth-authorization-server           RFC 8414 authorization server metadata
//	POST /api/oauth/register                               RFC 7591 dynamic client registration (public clients)
//	     /oauth/authorize                                  consent page of the web app (sign-in, Allow/Deny)
//	GET  /api/oauth/client                                 client name for the consent page
//	POST /api/oauth/authorize                              consent decision of the signed-in user → redirect URL
//	POST /api/oauth/token                                  authorization_code (PKCE S256) and refresh_token grants
//	POST /api/oauth/revoke                                 RFC 7009 token revocation
//	GET/DELETE /api/me/ai-connections[/{id}]               the user's connected AI assistants (settings)
//
// Family edition tenants: every account except guests; company tenants: staff only (moderators, admins, super admins
// incl. elevation) – players get 403 mcp_staff_only on the consent page, invalid_grant at the token endpoint and 403
// mcp_staff_only on the MCP endpoint (role lost later). Demo tenants never. Tokens are opaque random strings,
// stored as sha256 hashes: access tokens live 1 h, refresh tokens 60 days and rotate on every use (a replayed
// refresh token revokes the whole grant). Tokens are bound to the tenant's MCP URL (RFC 8707 resource).

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

const (
	oauthScope      = "family"
	oauthCodeTTL    = 10 * time.Minute
	oauthAccessTTL  = time.Hour
	oauthRefreshTTL = 60 * 24 * time.Hour
	// rate limits per client IP
	oauthRegisterPerHour = 20
	oauthTokenPerMinute  = 30
	oauthMaxRedirectURIs = 10
)

// hashSecret: storage form of codes and tokens.
func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// mcpResource: the canonical MCP URL of the requesting host (RFC 8707 resource / audience of the tokens).
func (s *Server) mcpResource(r *http.Request) string { return s.requestOrigin(r) + "/api/mcp" }

// mcpTenantAllowed: the MCP server exists for family and company tenants – never for demo tenants (public, guests).
func mcpTenantAllowed(t store.Tenant) bool {
	return (t.IsFamily() || t.Edition == store.EditionCompany) && !t.Settings.Demo
}

// mcpUserAllowed: who may connect in an allowed tenant – family: every account (guests are checked separately);
// company: staff only (the company tools are admin/moderation tools). role = the real role incl. super admin
// elevation, regardless of admin mode.
func mcpUserAllowed(t store.Tenant, role string) bool { return t.IsFamily() || store.IsStaffRole(role) }

// errMCPStaffOnly: a player of a company tenant tried to connect (403).
const errMCPStaffOnly = "mcp_staff_only"

// mcpGrantUserAllowed: the token endpoint's check of the grant's user (role fresh from the DB, incl. elevation).
func (s *Server) mcpGrantUserAllowed(ctx context.Context, t store.Tenant, userID uuid.UUID) (bool, error) {
	if t.IsFamily() {
		return true, nil
	}
	var u store.User
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(ctx, tx, userID)
		return e
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return s.mcpUserOK(ctx, t, auth.Principal{}, u), nil
}

var errTokenStaffOnly = oauthTokenErr{"invalid_grant", "in company tenants only moderators and admins can connect an AI assistant"}

// mcpHostTenant: the tenant the requesting host stands for – subdomain mode: the host's tenant; single mode with
// TENANT: that tenant; otherwise nil (the tenant follows from the token). ok=false: no MCP on this host.
func (s *Server) mcpHostTenant(r *http.Request) (*store.Tenant, bool) {
	if s.subdomainMode() {
		hi := s.host(r)
		if hi.Mode != hostTenant || hi.Tenant == nil || !mcpTenantAllowed(*hi.Tenant) {
			return nil, false
		}
		return hi.Tenant, true
	}
	if s.Cfg.SingleTenant != "" {
		t, err := s.tenantBySlug(r.Context(), s.Cfg.SingleTenant)
		if err != nil || !mcpTenantAllowed(t) {
			return nil, false
		}
		return &t, true
	}
	return nil, true
}

// oauthCORS: the OAuth/MCP endpoints use no cookies (bearer tokens, public clients), so any origin may call them
// (browser-based MCP clients).
func oauthCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Protocol-Version, Mcp-Session-Id, Last-Event-ID")
		h.Set("Access-Control-Expose-Headers", "WWW-Authenticate, Mcp-Session-Id")
		h.Set("Access-Control-Max-Age", "86400")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfExempt: endpoints without cookie authentication (bearer token or public OAuth client) – CSRF doesn't apply,
// and the token endpoints take form-encoded bodies (RFC 6749).
func csrfExempt(path string) bool {
	switch path {
	case "/api/mcp", "/api/oauth/register", "/api/oauth/token", "/api/oauth/revoke":
		return true
	}
	return false
}

// ---- metadata ----

// protectedResourceMetadata: RFC 9728 (root and the path-suffixed variant for /api/mcp).
func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	t, ok := s.mcpHostTenant(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	name, doc := "TeamGuess", "/help#familyAi"
	if t != nil {
		name += " – " + t.Name
		if !t.IsFamily() {
			doc = "/help" // company: no family AI help section
		}
	}
	// RFC 9728: the root document describes the resource at the origin (https://<host>, which the web app forwards
	// to /api/mcp), …/mcp the short alias https://<host>/mcp, …/api/mcp the endpoint itself; normalizeResource
	// accepts all three
	resource := s.mcpResource(r)
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource":
		resource = s.requestOrigin(r)
	case "/.well-known/oauth-protected-resource/mcp": // short alias https://<host>/mcp
		resource = s.requestOrigin(r) + "/mcp"
	}
	writeJSON(w, 200, map[string]any{
		"resource":                 resource,
		"authorization_servers":    []string{s.requestOrigin(r)},
		"scopes_supported":         []string{oauthScope},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            name,
		"resource_documentation":   s.requestOrigin(r) + doc,
	})
}

// authServerMetadata: RFC 8414. The authorization endpoint is the consent page of the web app.
func (s *Server) authServerMetadata(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mcpHostTenant(r); !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	o := s.requestOrigin(r)
	writeJSON(w, 200, map[string]any{
		"issuer":                                         o,
		"authorization_endpoint":                         o + "/oauth/authorize",
		"token_endpoint":                                 o + "/api/oauth/token",
		"registration_endpoint":                          o + "/api/oauth/register",
		"revocation_endpoint":                            o + "/api/oauth/revoke",
		"scopes_supported":                               []string{oauthScope},
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// ---- dynamic client registration ----

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	body := map[string]string{"error": code}
	if desc != "" {
		body["error_description"] = desc
	}
	writeJSON(w, status, body)
}

// validRedirectURI: https anywhere, http only for loopback hosts (native clients, RFC 8252); no fragments.
func validRedirectURI(raw string) bool {
	if len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil || !u.IsAbs() {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return isLoopbackHost(u.Hostname())
	}
	return false
}

func isLoopbackHost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

// redirectMatches: exact match with a registered URI; loopback URIs match on any port (RFC 8252 §7.3).
func redirectMatches(registered []string, given string) bool {
	g, err := url.Parse(given)
	if err != nil {
		return false
	}
	for _, reg := range registered {
		if reg == given {
			return true
		}
		ru, err := url.Parse(reg)
		if err != nil || ru.Scheme != "http" || g.Scheme != "http" || !isLoopbackHost(ru.Hostname()) {
			continue
		}
		if ru.Hostname() == g.Hostname() && ru.EscapedPath() == g.EscapedPath() && ru.RawQuery == g.RawQuery {
			return true
		}
	}
	return false
}

func (s *Server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mcpHostTenant(r); !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if s.limit(r.Context(), "oauthreg:"+clientIP(r), oauthRegisterPerHour, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var in struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
		GrantTypes   []string `json:"grant_types"`
		ResponseType []string `json:"response_types"`
	}
	if err := decode(r, &in); err != nil {
		oauthError(w, 400, "invalid_client_metadata", "invalid JSON")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > oauthMaxRedirectURIs {
		oauthError(w, 400, "invalid_redirect_uri", "1 to 10 redirect_uris required")
		return
	}
	for _, u := range in.RedirectURIs {
		if !validRedirectURI(u) {
			oauthError(w, 400, "invalid_redirect_uri", "redirect URIs must use https or an http loopback address")
			return
		}
	}
	for _, g := range in.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthError(w, 400, "invalid_client_metadata", "unsupported grant type "+g)
			return
		}
	}
	name := strings.TrimSpace(in.ClientName)
	if name == "" {
		name = "MCP client"
	}
	if rs := []rune(name); len(rs) > 80 {
		name = string(rs[:80])
	}
	c := store.OAuthClient{ID: "tgc_" + auth.RandomToken(18), Name: name, RedirectURIs: in.RedirectURIs}
	if err := store.CreateOAuthClient(r.Context(), s.DB.Sys, c); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "oauth client registered", "client", c.ID, "name", name)
	// public client: always token_endpoint_auth_method "none" (a requested secret method is overridden, RFC 7591 §3.2.1)
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": c.ID, "client_id_issued_at": time.Now().Unix(), "client_name": name, "redirect_uris": c.RedirectURIs,
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none", "scope": oauthScope,
	})
}

// oauthClientInfo: GET /api/oauth/client?client_id=&redirect_uri= – name for the consent page; 400 if the client or
// redirect URI is unknown (then the page must not redirect anywhere).
func (s *Server) oauthClientInfo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mcpHostTenant(r); !ok {
		writeErr(w, http.StatusNotFound, "mcp_unavailable")
		return
	}
	c, err := store.GetOAuthClient(r.Context(), s.DB.Sys, r.URL.Query().Get("client_id"))
	if err != nil {
		writeErr(w, 400, "invalid_client")
		return
	}
	if !redirectMatches(c.RedirectURIs, r.URL.Query().Get("redirect_uri")) {
		writeErr(w, 400, "invalid_redirect_uri")
		return
	}
	ru, _ := url.Parse(r.URL.Query().Get("redirect_uri"))
	writeJSON(w, 200, map[string]any{"clientName": c.Name, "redirectHost": ru.Host})
}

// normalizeResource: the requested resource (RFC 8707) must be this host's MCP URL (the origin alone is accepted
// too); "" = default.
func (s *Server) normalizeResource(r *http.Request, res string) (string, bool) {
	want := s.mcpResource(r)
	res = strings.TrimRight(strings.TrimSpace(res), "/")
	if res == "" || res == want || res == s.requestOrigin(r) || res == s.requestOrigin(r)+"/mcp" {
		return want, true
	}
	return "", false
}

// ---- consent ----

// oauthAuthorize: POST /api/oauth/authorize (signed in) – the user's decision on the consent page. Errors about the
// client or the redirect URI are answered directly (400), all others go back to the client via {redirect}.
func (s *Server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientID            string `json:"clientId"`
		RedirectURI         string `json:"redirectUri"`
		ResponseType        string `json:"responseType"`
		CodeChallenge       string `json:"codeChallenge"`
		CodeChallengeMethod string `json:"codeChallengeMethod"`
		State               string `json:"state"`
		Resource            string `json:"resource"`
		Scope               string `json:"scope"`
		Approve             bool   `json:"approve"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	p, t := principal(r), tenantFrom(r.Context())
	hostT, ok := s.mcpHostTenant(r)
	if !ok || !mcpTenantAllowed(t) || (hostT != nil && hostT.ID != t.ID) {
		writeErr(w, http.StatusForbidden, "mcp_unavailable")
		return
	}
	c, err := store.GetOAuthClient(r.Context(), s.DB.Sys, in.ClientID)
	if err != nil {
		writeErr(w, 400, "invalid_client")
		return
	}
	if !redirectMatches(c.RedirectURIs, in.RedirectURI) {
		writeErr(w, 400, "invalid_redirect_uri")
		return
	}
	back := func(params url.Values) {
		params.Set("iss", s.requestOrigin(r))
		if in.State != "" {
			params.Set("state", in.State)
		}
		u, _ := url.Parse(in.RedirectURI)
		q := u.Query()
		for k, v := range params {
			q[k] = v
		}
		u.RawQuery = q.Encode()
		writeJSON(w, 200, map[string]string{"redirect": u.String()})
	}
	fail := func(code, desc string) { back(url.Values{"error": {code}, "error_description": {desc}}) }
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, p.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if u.Guest {
		writeErr(w, http.StatusForbidden, "mcp_unavailable")
		return
	}
	if !s.mcpUserOK(r.Context(), t, p, u) { // company tenants: staff only
		writeErr(w, http.StatusForbidden, errMCPStaffOnly)
		return
	}
	switch {
	case in.ResponseType != "code":
		fail("unsupported_response_type", "only response_type=code is supported")
		return
	case in.CodeChallengeMethod != "S256" || len(in.CodeChallenge) < 43 || len(in.CodeChallenge) > 128:
		fail("invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	}
	resource, ok := s.normalizeResource(r, in.Resource)
	if !ok {
		fail("invalid_target", "unknown resource")
		return
	}
	if !in.Approve {
		slog.InfoContext(r.Context(), "oauth access denied by user", "client", c.ID, "clientName", c.Name)
		fail("access_denied", "the user denied access")
		return
	}
	code := "tgo_" + auth.RandomToken(32)
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		return store.InsertOAuthCode(r.Context(), tx, store.OAuthCode{CodeHash: hashSecret(code), TenantID: t.ID, UserID: p.UserID,
			ClientID: c.ID, RedirectURI: in.RedirectURI, CodeChallenge: in.CodeChallenge, Resource: resource, Scope: oauthScope,
			ExpiresAt: time.Now().Add(oauthCodeTTL)})
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: ai assistant access granted (mcp)", "tenant", t.ID, "by", p.UserID, "user", p.UserID,
		"client", c.ID, "clientName", c.Name, "critical", true)
	back(url.Values{"code": {code}})
}

// ---- token endpoint ----

// oauthParams: form-encoded body (RFC 6749); JSON is accepted as well.
func oauthParams(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		var m map[string]any
		if err := decode(r, &m); err != nil {
			return nil, err
		}
		v := url.Values{}
		for k, x := range m {
			if s, ok := x.(string); ok {
				v.Set(k, s)
			}
		}
		return v, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	return r.PostForm, nil
}

// pkceOK: BASE64URL(SHA256(verifier)) == challenge (RFC 7636, S256 only).
func pkceOK(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

type oauthTokenErr struct{ code, desc string }

func (e oauthTokenErr) Error() string { return e.code }

func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Pragma", "no-cache")
	if s.limit(r.Context(), "oauthtok:"+clientIP(r), oauthTokenPerMinute, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	v, err := oauthParams(w, r)
	if err != nil {
		oauthError(w, 400, "invalid_request", "malformed request body")
		return
	}
	var grant store.OAuthGrant
	var access, refresh string
	err = pgx.BeginFunc(r.Context(), s.DB.Sys, func(tx pgx.Tx) error {
		var e error
		switch v.Get("grant_type") {
		case "authorization_code":
			grant, e = s.exchangeCode(r, tx, v)
		case "refresh_token":
			grant, e = s.refreshGrant(r, tx, v)
		default:
			return oauthTokenErr{"unsupported_grant_type", ""}
		}
		if e != nil {
			return e
		}
		access, refresh, e = issueTokens(r.Context(), tx, grant)
		return e
	})
	var te oauthTokenErr
	switch {
	case errors.As(err, &te):
		oauthError(w, 400, te.code, te.desc)
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	// opportunistic cleanup of expired codes/tokens and stale clients (at most hourly)
	if ok, _ := s.RDB.SetNX(r.Context(), "oauth:prune", 1, time.Hour).Result(); ok {
		if err := store.PruneOAuth(r.Context(), s.DB.Sys); err != nil {
			slog.WarnContext(r.Context(), "oauth prune failed", "err", err)
		}
	}
	writeJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(oauthAccessTTL.Seconds()),
		"refresh_token": refresh, "scope": grant.Scope})
}

// exchangeCode: authorization_code grant – single use, PKCE, same client and redirect URI; creates the grant.
func (s *Server) exchangeCode(r *http.Request, tx pgx.Tx, v url.Values) (store.OAuthGrant, error) {
	ctx := r.Context()
	invalid := oauthTokenErr{"invalid_grant", "invalid, expired or used authorization code"}
	c, err := store.LockOAuthCode(ctx, tx, hashSecret(v.Get("code")))
	if errors.Is(err, store.ErrNotFound) {
		return store.OAuthGrant{}, invalid
	} else if err != nil {
		return store.OAuthGrant{}, err
	}
	if c.UsedAt != nil { // replayed code: revoke what it produced (RFC 6749 §4.1.2)
		if c.GrantID != nil {
			// own statement on the system pool: the token transaction is rolled back with the error
			if err := store.DeleteOAuthGrant(ctx, s.DB.Sys, *c.GrantID); err != nil {
				return store.OAuthGrant{}, err
			}
			slog.WarnContext(ctx, "audit: oauth code replayed, grant revoked", "tenant", c.TenantID, "user", c.UserID,
				"client", c.ClientID, "critical", true)
			return store.OAuthGrant{}, invalid
		}
		return store.OAuthGrant{}, invalid
	}
	if time.Now().After(c.ExpiresAt) || v.Get("client_id") != c.ClientID || v.Get("redirect_uri") != c.RedirectURI ||
		!pkceOK(v.Get("code_verifier"), c.CodeChallenge) {
		return store.OAuthGrant{}, invalid
	}
	if res := v.Get("resource"); res != "" {
		if n, ok := s.normalizeResource(r, res); !ok || n != c.Resource {
			return store.OAuthGrant{}, oauthTokenErr{"invalid_target", "resource does not match the authorization"}
		}
	}
	t, err := s.tenant(ctx, c.TenantID)
	if err != nil || !mcpTenantAllowed(t) {
		return store.OAuthGrant{}, invalid
	}
	if ok, err := s.mcpGrantUserAllowed(ctx, t, c.UserID); err != nil {
		return store.OAuthGrant{}, err
	} else if !ok {
		return store.OAuthGrant{}, errTokenStaffOnly
	}
	g := store.OAuthGrant{ID: uuid.New(), TenantID: c.TenantID, UserID: c.UserID, ClientID: c.ClientID, Resource: c.Resource, Scope: c.Scope}
	if err := store.CreateOAuthGrant(ctx, tx, g); err != nil {
		return g, err
	}
	return g, store.MarkOAuthCodeUsed(ctx, tx, c.CodeHash, g.ID)
}

// refreshGrant: refresh_token grant with rotation; a rotated token presented again revokes the grant.
func (s *Server) refreshGrant(r *http.Request, tx pgx.Tx, v url.Values) (store.OAuthGrant, error) {
	ctx := r.Context()
	invalid := oauthTokenErr{"invalid_grant", "invalid or expired refresh token"}
	hash := hashSecret(v.Get("refresh_token"))
	t, err := store.GetOAuthToken(ctx, tx, hash)
	if errors.Is(err, store.ErrNotFound) {
		return store.OAuthGrant{}, invalid
	} else if err != nil {
		return store.OAuthGrant{}, err
	}
	if t.Kind != store.OAuthRefresh || t.ClientID != v.Get("client_id") {
		return store.OAuthGrant{}, invalid
	}
	if t.RotatedAt != nil {
		if err := store.DeleteOAuthGrant(ctx, s.DB.Sys, t.GrantID); err != nil { // committed independently of tx
			return store.OAuthGrant{}, err
		}
		slog.WarnContext(ctx, "audit: oauth refresh token replayed, grant revoked", "tenant", t.TenantID, "user", t.UserID,
			"client", t.ClientID, "critical", true)
		return store.OAuthGrant{}, invalid
	}
	if time.Now().After(t.ExpiresAt) {
		return store.OAuthGrant{}, invalid
	}
	if res := v.Get("resource"); res != "" {
		if n, ok := s.normalizeResource(r, res); !ok || n != t.Resource {
			return store.OAuthGrant{}, oauthTokenErr{"invalid_target", "resource does not match the grant"}
		}
	}
	tn, err := s.tenant(ctx, t.TenantID)
	if err != nil || !mcpTenantAllowed(tn) {
		return store.OAuthGrant{}, invalid
	}
	if ok, err := s.mcpGrantUserAllowed(ctx, tn, t.UserID); err != nil {
		return store.OAuthGrant{}, err
	} else if !ok {
		return store.OAuthGrant{}, errTokenStaffOnly
	}
	if ok, err := store.RotateOAuthToken(ctx, tx, hash); err != nil {
		return store.OAuthGrant{}, err
	} else if !ok {
		return store.OAuthGrant{}, invalid
	}
	return store.OAuthGrant{ID: t.GrantID, TenantID: t.TenantID, UserID: t.UserID, ClientID: t.ClientID, Resource: t.Resource, Scope: t.Scope}, nil
}

func issueTokens(ctx context.Context, tx pgx.Tx, g store.OAuthGrant) (access, refresh string, err error) {
	access, refresh = "tga_"+auth.RandomToken(32), "tgr_"+auth.RandomToken(32)
	now := time.Now()
	if err = store.InsertOAuthToken(ctx, tx, g.ID, g.TenantID, hashSecret(access), store.OAuthAccess, now.Add(oauthAccessTTL)); err != nil {
		return
	}
	err = store.InsertOAuthToken(ctx, tx, g.ID, g.TenantID, hashSecret(refresh), store.OAuthRefresh, now.Add(oauthRefreshTTL))
	return
}

// oauthRevoke: RFC 7009 – a refresh token revokes the whole grant, an access token only itself. Always 200.
func (s *Server) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if s.limit(r.Context(), "oauthtok:"+clientIP(r), oauthTokenPerMinute, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	v, err := oauthParams(w, r)
	if err != nil {
		oauthError(w, 400, "invalid_request", "malformed request body")
		return
	}
	hash := hashSecret(v.Get("token"))
	t, err := store.GetOAuthToken(r.Context(), s.DB.Sys, hash)
	if err == nil && (v.Get("client_id") == "" || v.Get("client_id") == t.ClientID) {
		if t.Kind == store.OAuthRefresh {
			err = store.DeleteOAuthGrant(r.Context(), s.DB.Sys, t.GrantID)
			slog.InfoContext(r.Context(), "audit: ai assistant access revoked by client (mcp)", "tenant", t.TenantID, "user", t.UserID,
				"client", t.ClientID, "critical", true)
		} else {
			err = store.DeleteOAuthToken(r.Context(), s.DB.Sys, hash)
		}
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{})
}

// ---- settings: connected AI assistants ----

// myAIConnections: GET /api/me/ai-connections – available (mcpAvailable, see GET /api/me) + the active grants.
func (s *Server) myAIConnections(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var list []store.OAuthGrant
	var u store.User
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		u, err = store.GetUser(r.Context(), tx, p.UserID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		list, err = store.ListOAuthGrants(r.Context(), tx, p.UserID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	available := s.mcpAvailable(r, t, p, u)
	if list == nil {
		list = []store.OAuthGrant{}
	}
	out := map[string]any{"available": available, "connections": list}
	if available {
		out["mcpUrl"] = s.mcpResource(r)
	}
	writeJSON(w, 200, out)
}

// mcpAvailable: the signed-in user can connect an AI assistant on this host (GET /api/me "mcpAvailable",
// GET /api/me/ai-connections "available"): allowed tenant on this host, no guest, family or staff (real role).
func (s *Server) mcpAvailable(r *http.Request, t store.Tenant, p auth.Principal, u store.User) bool {
	if _, hostOK := s.mcpHostTenant(r); !hostOK || !mcpTenantAllowed(t) || u.Guest || u.ID == uuid.Nil || p.Visitor != nil {
		return false
	}
	return s.mcpUserOK(r.Context(), t, p, u)
}

// mcpUserOK: mcpUserAllowed with the user's real role – DB role, session elevation (p.SuperAdmin) or a proven
// SUPER_ADMIN_EMAILS address (elevation.go); admin mode doesn't matter.
func (s *Server) mcpUserOK(ctx context.Context, t store.Tenant, p auth.Principal, u store.User) bool {
	if mcpUserAllowed(t, u.Role) || p.SuperAdmin {
		return true
	}
	role, _ := s.elevatedRole(ctx, u.ID, u.Role)
	return mcpUserAllowed(t, role)
}

// deleteMyAIConnection: DELETE /api/me/ai-connections/{id} – revoke one of the own connections (all its tokens).
func (s *Server) deleteMyAIConnection(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	p, t := principal(r), tenantFrom(r.Context())
	var g store.OAuthGrant
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		g, e = store.DeleteUserOAuthGrant(r.Context(), tx, p.UserID, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: ai assistant access revoked (mcp)", "tenant", t.ID, "by", p.UserID, "user", p.UserID,
		"client", g.ClientID, "clientName", g.ClientName, "critical", true)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
