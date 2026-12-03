package api

// Impersonation ("sudo"): an admin acts as another person (user list → impersonate) to see the app exactly as they
// do. Tenant admins may impersonate employees, players and moderators of their own tenant; super admins (also
// elevated or visiting ones, elevation.go/enter.go) additionally tenant admins. Nobody impersonates super admins or
// themselves. The session carries the target's principal plus auth.Impersonation (who started it, how it ends).
// When the target lives on the current host (single mode or the same tenant subdomain), the admin's own session is
// replaced in place and restored at the end – including its elevation/visitor state. Otherwise (subdomain mode,
// other host) a one-time handoff token creates a separate session on the target tenant's host; ending destroys it
// and returns to the admin host, where the admin's own session is untouched. Account-security routes are blocked
// while impersonating.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

const impersonateHandoffTTL = time.Minute

func impersonateHandoffKey(token string) string { return "imphandoff:" + token }

// impersonatableRoles: the target roles the principal may impersonate ([] when none or already impersonating).
func impersonatableRoles(p auth.Principal) []string {
	if p.Impersonation != nil {
		return []string{}
	}
	switch realRoleOf(p) {
	case store.RoleSuperAdmin:
		return []string{store.RoleEmployee, store.RolePlayer, store.RoleModerator, store.RoleTenantAdmin}
	case store.RoleTenantAdmin:
		return []string{store.RoleEmployee, store.RolePlayer, store.RoleModerator}
	}
	return []string{}
}

// adminImpersonate: POST /api/admin/users/{id}/impersonate[?tenant=] – tenant admins (own tenant) and super admins
// → {url} to navigate to.
func (s *Server) adminImpersonate(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r) // ?tenant= of another tenant: super admins only
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	p := principal(r)
	if p.Impersonation != nil {
		writeErr(w, http.StatusConflict, "already_impersonating")
		return
	}
	if id == p.UserID {
		writeErr(w, 400, "cannot_impersonate_self")
		return
	}
	var target, me store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		target, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if !slices.Contains(impersonatableRoles(p), target.Role) {
		writeErr(w, http.StatusForbidden, "cannot_impersonate_role")
		return
	}
	if !target.AccountEnabled || target.DeletedAt != nil {
		writeErr(w, http.StatusConflict, "account_disabled")
		return
	}
	if loginBlocked(t, target.Role) {
		writeErr(w, http.StatusConflict, "tenant_inactive")
		return
	}
	if err := s.DB.InTenant(r.Context(), p.AccountTenantID(), func(tx pgx.Tx) error { // visitors: the home account
		var e error
		me, e = store.GetUser(r.Context(), tx, p.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	// the stored session principal incl. SuperAdmin/Visitor (Elevated/RealRole are per request and never stored)
	by := p
	by.Role = realRoleOf(p)
	imp := &auth.Impersonation{By: by, Name: me.DisplayName}
	if me.PhotoKey != nil {
		imp.Photo = *me.PhotoKey
	}
	np := auth.Principal{UserID: target.ID, TenantID: t.ID, Role: target.Role, Email: target.Email, LoginAt: p.LoginAt,
		Impersonation: imp}
	hi := s.host(r)
	inPlace := !s.subdomainMode() || (hi.Mode == hostTenant && hi.Tenant != nil && hi.Tenant.ID == t.ID)
	slog.InfoContext(r.Context(), "audit: impersonation started", "by", p.UserID, "user", target.ID, "tenant", t.ID,
		"role", target.Role, "byRole", by.Role, "visitor", p.Visitor != nil, "critical", true)
	if inPlace {
		imp.Restore, imp.ReturnURL = true, "/admin/users"
		s.Sessions.Update(r.Context(), r, np)
		writeJSON(w, 200, map[string]any{"url": "/"})
		return
	}
	// other host: the target tenant's host claims a one-time token and gets its own session
	imp.ReturnURL = s.requestOrigin(r) + "/admin/users"
	b, _ := json.Marshal(np)
	token := auth.RandomToken(32)
	if err := s.RDB.Set(r.Context(), impersonateHandoffKey(token), b, impersonateHandoffTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"url": s.tenantURL(t.Slug) + "/api/auth/impersonate/" + token})
}

// impersonateClaim: GET /api/auth/impersonate/{token} (target tenant host) – single use, creates the session and
// redirects into the app.
func (s *Server) impersonateClaim(w http.ResponseWriter, r *http.Request) {
	raw, err := s.RDB.GetDel(r.Context(), impersonateHandoffKey(chi.URLParam(r, "token"))).Bytes()
	var p auth.Principal
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Impersonation == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if hi := s.host(r); s.subdomainMode() && (hi.Mode != hostTenant || hi.Tenant == nil || hi.Tenant.ID != p.TenantID) {
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	s.Sessions.Destroy(r.Context(), w, r) // a session of somebody else on this host is replaced
	if err := s.Sessions.Create(r.Context(), w, p); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// endImpersonation: POST /api/me/impersonation/end → {url} back to the user list.
func (s *Server) endImpersonation(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	imp := p.Impersonation
	if imp == nil {
		writeErr(w, 400, "not_impersonating")
		return
	}
	if imp.Restore {
		s.Sessions.Update(r.Context(), r, imp.By)
	} else {
		s.Sessions.Destroy(r.Context(), w, r)
	}
	slog.InfoContext(r.Context(), "audit: impersonation ended", "by", imp.By.UserID, "user", p.UserID, "tenant", p.TenantID,
		"critical", true)
	writeJSON(w, 200, map[string]any{"url": imp.ReturnURL})
}

// impersonatorPhoto: GET /api/me/impersonator/photo – the admin's own photo for the app bar (it may live in
// another tenant, which /media doesn't serve to the impersonated principal).
func (s *Server) impersonatorPhoto(w http.ResponseWriter, r *http.Request) {
	imp := principal(r).Impersonation
	if imp == nil || imp.Photo == "" {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.streamMedia(w, r, imp.Photo, "private, max-age=3600")
}

// impersonationView: the /api/me block (nil when not impersonating).
func impersonationView(p auth.Principal) map[string]any {
	if p.Impersonation == nil {
		return nil
	}
	return map[string]any{"name": p.Impersonation.Name, "photo": p.Impersonation.Photo != ""}
}

// noImpersonation: account-security and account-linking routes are off limits while impersonating.
func noImpersonation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if principal(r).Impersonation != nil {
			writeErr(w, http.StatusForbidden, "impersonating")
			return
		}
		next.ServeHTTP(w, r)
	})
}
