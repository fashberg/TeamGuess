package api

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/store"
)

// Subdomain mode (BASE_DOMAIN set): the request host decides what the API serves.
//
//	<base>          landing  – public product website, no login, every authenticated endpoint → 401
//	www.<base>      landing  – the web middleware redirects to <base>
//	admin.<base>    admin    – only the local admin login (password + TOTP) for tenant_admin/super_admin
//	<slug>.<base>   tenant   – tenant fixed by the slug; sessions and logins of other tenants are rejected
//
// Without BASE_DOMAIN everything stays in "single" mode (one host, /login/<slug>, PUBLIC_URL).
const (
	hostSingle  = "single"
	hostLanding = "landing"
	hostAdmin   = "admin"
	hostTenant  = "tenant"
)

// reservedSubdomains can't be used as tenant slugs (technical/marketing hosts below the base domain).
var reservedSubdomains = []string{"www", "admin", "api", "app", "mail", "static", "assets", "cdn", "status", "help", "autodiscover", "autoconfig", "smtp", "imap", "webmail"}

func isReservedSubdomain(label string) bool {
	for _, r := range reservedSubdomains {
		if r == label {
			return true
		}
	}
	return false
}

// hostInfo: classification of the request host (stored in the request context by withHost).
type hostInfo struct {
	Mode   string
	Host   string        // requested host incl. port, lower case ("" in single mode)
	Known  bool          // host is <base> or a direct subdomain of it (else: IP, internal name …)
	Slug   string        // tenant mode: slug from the host
	Tenant *store.Tenant // tenant mode: nil = unknown slug
}

type hostCtxKey struct{}

// requestHost: X-Forwarded-Host (ingress controller, Next.js rewrite proxy) or Host, lower case, with port.
func requestHost(r *http.Request) string {
	h := r.Header.Get("X-Forwarded-Host")
	if i := strings.IndexByte(h, ','); i >= 0 {
		h = h[:i]
	}
	h = strings.TrimSpace(h)
	if h == "" {
		h = r.Host
	}
	return strings.ToLower(h)
}

// stripPort removes the port (and a trailing dot) from a host.
func stripPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(host, ".")
}

// validLabel: a single DNS label (letters, digits, hyphen; not at the edges).
func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for _, c := range l {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return false
		}
	}
	return true
}

// classifyHost determines the mode for a host (with or without port). known = the host belongs to the base domain;
// foreign hosts (pod IP, service name) are treated as landing.
func classifyHost(base, host string) (mode, slug string, known bool) {
	if base == "" {
		return hostSingle, "", false
	}
	h := stripPort(strings.ToLower(host))
	if h == base {
		return hostLanding, "", true
	}
	label, ok := strings.CutSuffix(h, "."+base)
	if !ok || !validLabel(label) {
		return hostLanding, "", false
	}
	switch {
	case label == "admin":
		return hostAdmin, "", true
	case isReservedSubdomain(label): // www, api, help … – never a tenant
		return hostLanding, "", true
	}
	return hostTenant, label, true
}

func (s *Server) subdomainMode() bool { return s.Cfg.BaseDomain != "" }

// classify computes the hostInfo of a request (tenant lookup by slug, cached).
func (s *Server) classify(r *http.Request) hostInfo {
	if !s.subdomainMode() {
		return hostInfo{Mode: hostSingle}
	}
	host := requestHost(r)
	mode, slug, known := classifyHost(s.Cfg.BaseDomain, host)
	hi := hostInfo{Mode: mode, Host: host, Known: known, Slug: slug}
	if mode == hostTenant {
		if t, err := s.tenantBySlug(r.Context(), slug); err == nil {
			hi.Tenant = &t
		}
	}
	return hi
}

// withHost stores the host classification in the request context.
func (s *Server) withHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hi := s.classify(r)
		if hi.Tenant != nil { // tenant host: log entries of anonymous requests (logins) carry the tenant
			logs.FromContext(r.Context()).SetTenant(hi.Tenant.ID, hi.Tenant.Slug)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), hostCtxKey{}, hi)))
	})
}

// host returns the classification of the request (computed on demand without withHost, e.g. in unit tests).
func (s *Server) host(r *http.Request) hostInfo {
	if hi, ok := r.Context().Value(hostCtxKey{}).(hostInfo); ok {
		return hi
	}
	return s.classify(r)
}

type slugEntry struct {
	t      store.Tenant
	loaded time.Time
}

// tenantBySlug: tenant lookup for tenant hosts, cached for 30 s (unknown slugs are not cached).
func (s *Server) tenantBySlug(ctx context.Context, slug string) (store.Tenant, error) {
	s.tenantMu.Lock()
	e, ok := s.slugCache[slug]
	s.tenantMu.Unlock()
	if ok && time.Since(e.loaded) < 30*time.Second {
		return e.t, nil
	}
	t, err := store.GetTenantBySlug(ctx, s.DB.Sys, slug)
	if err != nil {
		return t, err
	}
	s.tenantMu.Lock()
	if s.slugCache == nil {
		s.slugCache = map[string]slugEntry{}
	}
	s.slugCache[slug] = slugEntry{t: t, loaded: time.Now()}
	s.tenantMu.Unlock()
	return t, nil
}

// ---- URL building ----

// publicScheme/publicPort come from PUBLIC_URL (e.g. "https", "" or "http", ":1337" locally with lvh.me).
func (s *Server) publicScheme() string {
	if u, err := url.Parse(s.Cfg.PublicURL); err == nil && u.Scheme != "" {
		return u.Scheme
	}
	return "https"
}

func (s *Server) publicPort() string {
	if u, err := url.Parse(s.Cfg.PublicURL); err == nil && u.Port() != "" {
		return ":" + u.Port()
	}
	return ""
}

// hostURL: origin for a host name below the base domain ("" = the base domain itself).
func (s *Server) hostURL(label string) string {
	h := s.Cfg.BaseDomain
	if label != "" {
		h = label + "." + h
	}
	return s.publicScheme() + "://" + h + s.publicPort()
}

// tenantURL: the tenant's app URL (https://<slug>.<base> or PUBLIC_URL).
func (s *Server) tenantURL(slug string) string {
	if !s.subdomainMode() {
		return s.Cfg.PublicURL
	}
	return s.hostURL(slug)
}

// tenantLoginURL: https://<slug>.<base>/login or PUBLIC_URL/login/<slug>.
func (s *Server) tenantLoginURL(slug string) string {
	if !s.subdomainMode() {
		return s.Cfg.PublicURL + "/login/" + url.PathEscape(slug)
	}
	return s.hostURL(slug) + "/" // tenant host: "/" leads to the login (middleware keeps ?ref=)
}

// requestOrigin: origin of the requesting host (subdomain mode, hosts of the base domain only), else PUBLIC_URL
// or the landing page.
func (s *Server) requestOrigin(r *http.Request) string {
	if !s.subdomainMode() {
		return s.Cfg.PublicURL
	}
	if hi := s.host(r); hi.Known {
		return s.publicScheme() + "://" + hi.Host
	}
	return s.hostURL("")
}

// entraRedirect: OIDC callback of the host that starts the login.
func (s *Server) entraRedirect(r *http.Request) string {
	return s.requestOrigin(r) + "/api/auth/entra/callback"
}

// ---- Enforcement ----

// sessionAllowedOnHost: tenant host → only sessions of that tenant; admin host (platform console) → only super
// admins (checked fresh from the DB) or elevated super admin sessions; landing host → never.
func (s *Server) sessionAllowedOnHost(r *http.Request, p auth.Principal) bool {
	hi := s.host(r)
	switch hi.Mode {
	case hostSingle:
		return true
	case hostTenant:
		return hi.Tenant != nil && hi.Tenant.ID == p.TenantID
	case hostAdmin:
		if p.Visitor != nil { // visits belong to the tenant host they were created on
			return false
		}
		if p.SuperAdmin && p.Impersonation == nil { // elevated session (elevation.go); requireAuth checks the account
			return true
		}
		var role string
		err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
			var e error
			_, role, e = store.PlayStatus(r.Context(), tx, p.UserID)
			return e
		})
		return err == nil && role == store.RoleSuperAdmin
	}
	return false
}

// loginHostError: may a session for this tenant/role be created on the requesting host? "" = yes,
// otherwise the error code (403).
func (s *Server) loginHostError(r *http.Request, tenantID uuid.UUID, role string) string {
	hi := s.host(r)
	switch hi.Mode {
	case hostSingle:
		return ""
	case hostTenant:
		if hi.Tenant != nil && hi.Tenant.ID == tenantID {
			return ""
		}
	case hostAdmin: // platform console: super admins only (tenant admins work on their tenant host)
		if role == store.RoleSuperAdmin {
			return ""
		}
		return "admin_only"
	}
	return "wrong_host"
}

// hostSlug resolves the tenant slug of a login request: on a tenant host only that tenant is accepted
// ("" = the host's tenant); elsewhere the slug from the request is used.
func (s *Server) hostSlug(r *http.Request, slug string) (string, bool) {
	hi := s.host(r)
	if hi.Mode != hostTenant {
		return slug, true
	}
	slug = strings.ToLower(strings.TrimSpace(slug))
	if hi.Tenant == nil || (slug != "" && slug != hi.Tenant.Slug) {
		return "", false
	}
	return hi.Tenant.Slug, true
}

// subdomainOrigin: Origin header is <scheme>://<base> or <scheme>://<label>.<base> (port as in PUBLIC_URL).
func (s *Server) subdomainOrigin(origin string) bool {
	u, err := url.Parse(strings.TrimRight(origin, "/"))
	if err != nil || !strings.EqualFold(u.Scheme, s.publicScheme()) || u.Path != "" || u.User != nil {
		return false
	}
	port := ""
	if u.Port() != "" {
		port = ":" + u.Port()
	}
	if port != s.publicPort() {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == s.Cfg.BaseDomain {
		return true
	}
	label, ok := strings.CutSuffix(h, "."+s.Cfg.BaseDomain)
	return ok && validLabel(label)
}

// hostView: the "host" object in GET /api/auth/config.
func (s *Server) hostView(r *http.Request) map[string]any {
	hi := s.host(r)
	var tenant any
	if hi.Tenant != nil {
		tenant = map[string]string{"slug": hi.Tenant.Slug, "name": hi.Tenant.Name, "edition": editionOf(*hi.Tenant)}
	}
	return map[string]any{"mode": hi.Mode, "baseDomain": s.Cfg.BaseDomain, "tenant": tenant,
		"unknownTenant": hi.Mode == hostTenant && hi.Tenant == nil}
}

// notOnAdminHost: game/player routes don't exist on the admin host (platform console) → 403 "admin_host".
func (s *Server) notOnAdminHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.host(r).Mode == hostAdmin {
			writeErr(w, http.StatusForbidden, "admin_host")
			return
		}
		next.ServeHTTP(w, r)
	})
}
