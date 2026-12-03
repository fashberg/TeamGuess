package api

import (
	"log/slog"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

type accountView struct {
	store.LinkedAccount
	Current bool   `json:"current"`
	URL     string `json:"url"` // the tenant's app URL
}

func (s *Server) linkedAccounts(r *http.Request) (store.User, []store.LinkedAccount, error) {
	p := principal(r)
	var u store.User
	err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, p.UserID)
		return e
	})
	if err != nil {
		return u, nil, err
	}
	upn := ""
	if u.UPN != nil {
		upn = *u.UPN
	}
	list, err := store.LinkedAccounts(r.Context(), s.DB.Sys, u.Email, upn)
	return u, list, err
}

// myAccounts: tenants in which the same person (email/UPN) has an account.
func (s *Server) myAccounts(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	_, list, err := s.linkedAccounts(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]accountView, 0, len(list))
	for _, a := range list {
		out = append(out, accountView{LinkedAccount: a, Current: a.UserID == p.UserID, URL: s.tenantURL(a.TenantSlug)})
	}
	writeJSON(w, 200, map[string]any{"accounts": out})
}

// switchAccount switches the tenant. An email match alone isn't enough (the mail attribute
// can be set freely in foreign directories): only platform admins (password + TOTP) switch directly,
// everyone else signs in via SSO or the admin login of the target tenant.
func (s *Server) switchAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TenantID uuid.UUID `json:"tenantId"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	me, list, err := s.linkedAccounts(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var target *store.LinkedAccount
	for i := range list {
		if list[i].TenantID == in.TenantID {
			target = &list[i]
		}
	}
	if target == nil {
		writeErr(w, http.StatusForbidden, "no_account")
		return
	}
	// Subdomain mode: every tenant has its own host and session – the frontend navigates to its login.
	if s.subdomainMode() {
		writeJSON(w, 200, map[string]any{"url": s.tenantLoginURL(target.TenantSlug)})
		return
	}
	if me.Role == store.RoleSuperAdmin || realRoleOf(principal(r)) == store.RoleSuperAdmin { // also elevated sessions (elevation.go)
		s.Sessions.Destroy(r.Context(), w, r)
		if err := s.Sessions.Create(r.Context(), w, auth.Principal{UserID: target.UserID, TenantID: target.TenantID,
			Role: target.Role, Email: me.Email, LoginAt: principal(r).LoginAt, // absolute lifetime is kept
			SuperAdmin: target.Role != store.RoleSuperAdmin}); err != nil { // the super admin keeps the role in the tenant
			s.fail(w, r, err)
			return
		}
		// super admin session moves into another tenant: kept like a super admin login
		slog.InfoContext(r.Context(), "account switch", "from", principal(r).TenantID, "tenant", target.TenantID, "user", target.UserID,
			"role", target.Role, "critical", true)
		writeJSON(w, 200, map[string]any{"switched": true})
		return
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, target.TenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case s.ssoReady(t):
		writeJSON(w, 200, map[string]any{"redirect": "/api/auth/entra/start?tenant=" + url.QueryEscape(t.Slug) +
			"&email=" + url.QueryEscape(me.Email)})
	case target.HasLocal:
		writeJSON(w, 200, map[string]any{"redirect": "/login/local?admin=" + url.QueryEscape(me.Email)})
	default:
		writeErr(w, http.StatusConflict, "no_login_method")
	}
}
