package api

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/store"
)

var (
	errNotImported = errors.New("not imported")
	errNotLinked   = errors.New("not linked")
)

// verifiedLogin returns the trustworthy sign-in address from the ID token: preferred_username (UPN – only possible
// with domains verified in the Entra tenant) or "email" only with xms_edov=true. In both cases the
// domain must belong to the tenant's login domains. "" = no merging/promotion by address.
func verifiedLogin(t store.Tenant, c auth.Claims) string {
	if inTenantDomains(t, c.PreferredUsername) {
		return strings.ToLower(c.PreferredUsername)
	}
	if bool(c.XmsEdov) && inTenantDomains(t, c.Email) {
		return strings.ToLower(c.Email)
	}
	return ""
}

func inTenantDomains(t store.Tenant, addr string) bool {
	at := strings.LastIndex(addr, "@")
	if at <= 0 {
		return false
	}
	domain := strings.ToLower(addr[at+1:])
	for _, d := range t.EmailDomains {
		if strings.EqualFold(strings.TrimSpace(d), domain) {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// entraCreds: the tenant's own app, otherwise the central app.
func (s *Server) entraCreds(t store.Tenant) (auth.Creds, bool) {
	if t.GraphClientID != nil && t.GraphSecretEnc != nil {
		if sec, err := s.Box.Decrypt(*t.GraphSecretEnc); err == nil {
			return auth.Creds{ClientID: *t.GraphClientID, Secret: sec}, true
		}
	}
	return s.Entra.Global()
}

func (s *Server) ssoReady(t store.Tenant) bool {
	_, ok := s.entraCreds(t)
	return ok && t.EntraTenantID != nil && t.Open() && !t.Settings.IsManual() && plans.SSOAllowed(t)
}

// manualReady: tenant signs in via email code/password (authMode "manual").
func manualReady(t store.Tenant) bool { return t.Settings.IsManual() && t.Open() }

func (s *Server) authConfig(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{"devAuth": s.Cfg.DevAuth, "entraEnabled": s.Entra.Enabled(), "defaultSkin": s.defaultSkin(r.Context()),
		"host": s.hostView(r), "passkeys": true}
	// Two operating modes: subdomain mode (the host determines the tenant) or single tenant (env TENANT:
	// /login goes straight to that tenant's sign-in).
	if slug := s.Cfg.SingleTenant; slug != "" && !s.subdomainMode() {
		if t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug); err == nil && (s.ssoReady(t) || manualReady(t) || demoReady(t)) {
			resp["defaultTenant"] = map[string]any{"slug": t.Slug, "name": t.Name, "skin": s.skinFor(r.Context(), t), "brand": brandOf(t), "authMode": authModeOf(t),
				"demo": demoReady(t), "edition": editionOf(t)}
		}
	}
	writeJSON(w, 200, resp)
}

// tenantLogin: public info for /login/{slug} (name, whether SSO is ready). On a tenant host only that tenant.
func (s *Server) tenantLogin(w http.ResponseWriter, r *http.Request) {
	slug, ok := s.hostSlug(r, chi.URLParam(r, "slug"))
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	// Demo tenant: only the "Enter demo" button – no SSO redirect, no email form
	demo := demoReady(t)
	writeJSON(w, 200, map[string]any{"slug": t.Slug, "name": t.Name, "sso": s.ssoReady(t) && !demo, "skin": s.skinFor(r.Context(), t), "brand": brandOf(t),
		"inactive": t.Status == store.TenantInactive, "authMode": authModeOf(t), "manual": manualReady(t) && !demo,
		"allowNewUsers": t.Settings.IsManual() && t.Settings.AllowNewUsers && !demo, "demo": demo, "edition": editionOf(t)})
}

type tenantRef struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Entra    bool   `json:"entra"`
	Inactive bool   `json:"inactive,omitempty"` // suspended → no login possible
	Manual   bool   `json:"manual,omitempty"`   // login via email code/password (authMode "manual")
}

// authDiscover determines the tenant(s) from the email (home realm discovery).
func (s *Server) authDiscover(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := decode(r, &in); err != nil || !strings.Contains(in.Email, "@") {
		writeErr(w, 400, "invalid_email")
		return
	}
	tenants, err := store.FindTenantsForEmail(r.Context(), s.DB.Sys, in.Email)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []tenantRef{}
	hi := s.host(r)
	for _, t := range tenants {
		if hi.Mode == hostTenant && (hi.Tenant == nil || hi.Tenant.ID != t.ID) {
			continue // tenant host: no discovery of other tenants
		}
		out = append(out, tenantRef{Slug: t.Slug, Name: t.Name, Entra: s.ssoReady(t), Inactive: t.Status == store.TenantInactive,
			Manual: manualReady(t)})
	}
	writeJSON(w, 200, map[string]any{"tenants": out})
}

func (s *Server) entraStart(w http.ResponseWriter, r *http.Request) {
	unavailable := func() {
		http.Redirect(w, r, s.requestOrigin(r)+"/login?error=sso_unavailable", http.StatusFound)
	}
	// Subdomain mode: SSO only on the tenant's own host (admin host: local admin login only)
	if hi := s.host(r); hi.Mode == hostLanding || hi.Mode == hostAdmin {
		unavailable()
		return
	}
	slug, ok := s.hostSlug(r, r.URL.Query().Get("tenant"))
	if !ok {
		unavailable()
		return
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
	if err == nil && !plans.SSOAllowed(t) && !t.Settings.IsManual() {
		http.Redirect(w, r, s.requestOrigin(r)+"/login?error=plan_sso", http.StatusFound) // plan without Entra SSO
		return
	}
	if err != nil || !s.ssoReady(t) {
		unavailable()
		return
	}
	creds, _ := s.entraCreds(t)
	redirect := "" // single mode: the configured default (PUBLIC_URL)
	if s.subdomainMode() {
		redirect = s.entraRedirect(r)
	}
	u, err := s.Entra.AuthURL(r.Context(), t.Slug, *t.EntraTenantID, creds, r.URL.Query().Get("email"), redirect)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) entraCallback(w http.ResponseWriter, r *http.Request) {
	origin := s.requestOrigin(r)
	fail := func(code string) {
		logLoginFailed(r, "entra", code)
		http.Redirect(w, r, origin+"/login?error="+url.QueryEscape(code), http.StatusFound)
	}
	// Return from admin consent (adminconsent) – not a login. "consent:admin": started from the admin host
	// (subdomain mode) → back there, the redirect URI itself is the tenant host's callback.
	if st := r.URL.Query().Get("state"); st == "consent" || st == "consent:admin" {
		if st == "consent:admin" && s.subdomainMode() {
			origin = s.hostURL("admin")
		}
		q := url.Values{"tab": {"sso"}}
		if r.URL.Query().Get("admin_consent") == "True" {
			q.Set("consent", "ok")
		} else {
			q.Set("consent", "failed")
			q.Set("consent_error", r.URL.Query().Get("error_description"))
		}
		http.Redirect(w, r, origin+"/admin?"+q.Encode(), http.StatusFound)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		slog.WarnContext(r.Context(), "entra callback error", "error", e, "desc", r.URL.Query().Get("error_description"))
		fail(e)
		return
	}
	claims, slug, err := s.Entra.Exchange(r.Context(), r.URL.Query().Get("state"), r.URL.Query().Get("code"),
		func(slug string) (auth.Creds, error) {
			t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
			if err != nil {
				return auth.Creds{}, err
			}
			c, ok := s.entraCreds(t)
			if !ok {
				return auth.Creds{}, errors.New("keine App-Zugangsdaten")
			}
			return c, nil
		})
	if err != nil {
		slog.WarnContext(r.Context(), "entra login", "err", err)
		fail("sso_failed")
		return
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
	if err != nil || t.EntraTenantID == nil || *t.EntraTenantID != claims.TID {
		fail("wrong_tenant")
		return
	}
	if hs, ok := s.hostSlug(r, slug); !ok || hs != t.Slug { // tenant host: callback must belong to its tenant
		fail("wrong_tenant")
		return
	}
	if !plans.SSOAllowed(t) { // plan downgraded while the login was in progress
		fail("plan_sso")
		return
	}
	login := verifiedLogin(t, claims)
	var user store.User
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUserByOID(r.Context(), tx, t.ID, claims.OID)
		if errors.Is(err, store.ErrNotFound) {
			// Not linked yet: merge local account via verified email/UPN – never admin accounts
			// (those are deliberately linked via directory sync) and never accounts with a different OID.
			if login != "" {
				u, err = store.GetUserByEmail(r.Context(), tx, t.ID, login)
			}
			switch {
			case err == nil:
				if store.IsAdminRole(u.Role) || (u.EntraOID != nil && *u.EntraOID != claims.OID) {
					return errNotLinked
				}
				_, err = tx.Exec(r.Context(), `UPDATE users SET entra_oid=$2, upn=coalesce(upn, nullif($3,'')) WHERE id=$1`,
					u.ID, claims.OID, claims.PreferredUsername)
			case errors.Is(err, store.ErrNotFound) && !t.Settings.AllowSelfSignup:
				return errNotImported
			case errors.Is(err, store.ErrNotFound):
				email := login
				if email == "" {
					email = firstNonEmpty(claims.PreferredUsername, claims.Email)
				}
				if e := plans.CheckNewObject(r.Context(), tx, t); e != nil {
					return e // plan: no more people records → "team is full"
				}
				oid := claims.OID
				var id uuid.UUID
				if id, err = store.CreateUser(r.Context(), tx, t.ID, &oid, email, claims.Name, store.RoleEmployee); err == nil {
					u, err = store.GetUser(r.Context(), tx, id)
				}
			}
		}
		if err != nil {
			return err
		}
		user = u
		return nil
	})
	if errors.Is(err, errNotLinked) {
		fail("not_linked")
		return
	}
	if errors.Is(err, errNotImported) {
		fail("not_imported")
		return
	}
	var le plans.LimitError
	if errors.As(err, &le) {
		fail("team_full")
		return
	}
	if err != nil {
		fail("login_failed")
		return
	}
	if !user.AccountEnabled {
		fail("account_disabled")
		return
	}
	// SUPER_ADMIN_EMAILS only with a verified address from one of the tenant's login domains: the session is
	// elevated (elevation.go), users.role stays untouched
	elevated := login != "" && s.isSuperAdminEmail(login) && user.Role != store.RoleSuperAdmin
	if login != "" {
		_ = store.MarkEmailVerified(r.Context(), s.DB.Sys, user.ID, login)
	}
	effRole := user.Role
	if elevated {
		effRole = store.RoleSuperAdmin
	}
	if loginBlocked(t, effRole) {
		fail("tenant_inactive")
		return
	}
	if code := s.loginHostError(r, t.ID, effRole); code != "" {
		fail(code)
		return
	}
	role := s.afterLogin(w, r, t, user.ID, user.Role)
	if err := s.Sessions.Create(r.Context(), w, auth.Principal{UserID: user.ID, TenantID: t.ID, Role: role, Email: user.Email,
		SuperAdmin: elevated, SSO: true}); err != nil { // SSO: re-login after auth.SSOSessionAge (20 h)
		fail("login_failed")
		return
	}
	if elevated {
		role = store.RoleSuperAdmin
	}
	logLogin(r, "entra", t.ID, user.ID, role)
	http.Redirect(w, r, origin+"/", http.StatusFound)
}

// ---- Development login (DEV_AUTH=true only) ----

// loadtestAuth: temporary load test on prod – X-Loadtest-Token header matches LOADTEST_TOKEN.
func (s *Server) loadtestAuth(r *http.Request) bool {
	tok := r.Header.Get("X-Loadtest-Token")
	return s.Cfg.LoadtestToken != "" && tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.Cfg.LoadtestToken)) == 1
}

// devAllowed: dev login locally (DEV_AUTH) or with load test token only in the load test tenant.
func (s *Server) devAllowed(r *http.Request, slug string) bool {
	return s.Cfg.DevAuth || (slug == seed.LoadtestSlug && s.loadtestAuth(r))
}

func (s *Server) devUsers(w http.ResponseWriter, r *http.Request) {
	slug, ok := s.hostSlug(r, r.URL.Query().Get("tenant"))
	if slug == "" {
		slug = "demo"
	}
	if !ok || !s.devAllowed(r, slug) {
		writeErr(w, 404, "not_found")
		return
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, slug)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit := 30 // benchmark: ?limit=… (max. 1000) for many different players
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 1000)
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	offset = max(offset, 0)
	var users []store.User
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		users, _, e = store.ListUsers(r.Context(), tx, store.UserFilter{Query: r.URL.Query().Get("q"), Limit: limit, Offset: offset})
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type row struct {
		ID         uuid.UUID `json:"id"`
		Name       string    `json:"name"`
		Department *string   `json:"department"`
		Title      *string   `json:"title"`
		Role       string    `json:"role"`
	}
	out := []row{}
	for _, u := range users {
		if !u.AccountEnabled {
			continue // disabled accounts (e.g. room/shared mailboxes) can't sign in
		}
		out = append(out, row{u.ID, u.DisplayName, u.DepartmentName, u.JobTitle, u.Role})
	}
	tenants := []tenantRef{}
	if s.Cfg.DevAuth && s.host(r).Mode != hostTenant {
		all, _ := store.ListTenants(r.Context(), s.DB.Sys)
		for _, t := range all {
			tenants = append(tenants, tenantRef{Slug: t.Slug, Name: t.Name})
		}
	}
	writeJSON(w, 200, map[string]any{"users": out, "tenants": tenants})
}

func (s *Server) devLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tenant string    `json:"tenant"`
		UserID uuid.UUID `json:"userId"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 404, "not_found")
		return
	}
	slug, ok := s.hostSlug(r, in.Tenant)
	if !ok || !s.devAllowed(r, slug) {
		writeErr(w, 404, "not_found")
		return
	}
	in.Tenant = slug
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, in.Tenant)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, in.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !u.AccountEnabled {
		writeErr(w, http.StatusForbidden, "account_disabled")
		return
	}
	role := s.roleFor(u.Email, u.Role)
	if loginBlocked(t, role) {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return
	}
	if code := s.loginHostError(r, t.ID, role); code != "" {
		writeErr(w, http.StatusForbidden, code)
		return
	}
	elevated := role == store.RoleSuperAdmin && u.Role != store.RoleSuperAdmin // dev only: SUPER_ADMIN_EMAILS without proof
	role = s.afterLogin(w, r, t, u.ID, role)
	if err := s.Sessions.Create(r.Context(), w, auth.Principal{UserID: u.ID, TenantID: t.ID, Role: role, Email: u.Email,
		SuperAdmin: elevated}); err != nil {
		s.fail(w, r, err)
		return
	}
	if store.IsStaffRole(role) { // dev logins start in admin mode (tests and e2e administer right away)
		_ = s.setAdminMode(r.Context(), u.ID, true)
	}
	logLogin(r, "dev", t.ID, u.ID, role)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if p, err := s.Sessions.Load(r.Context(), r); err == nil {
		ri := logs.FromContext(r.Context())
		ri.SetTenant(p.TenantID, "")
		ri.SetUser(p.UserID)
		slog.InfoContext(r.Context(), "logout", "tenant", p.TenantID)
		s.pushLogout(r.Context(), p.TenantID, s.Sessions.CurrentRef(r)) // this device stops getting chat pushes
	}
	s.Sessions.Destroy(r.Context(), w, r)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
