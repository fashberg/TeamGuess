package api

// Entering a tenant (subdomain mode): the admin host is a pure platform console; a super admin opens a tenant
// through POST /api/admin/tenants/{id}/enter. A one-time handoff token (like impersonation, impersonate.go) is
// claimed on the tenant's host and creates a session there that is elevated to super_admin (elevation.go):
//
//   - the tenant has an enabled account with the super admin's email → a session for that account;
//   - otherwise a visitor session (auth.Principal.Visitor): the home account visits the tenant without a player
//     identity – only /api/me and /api/admin/* (plus media/about/ws) work, everything else answers 403 "visitor".
//     Visitors have no users row in the tenant, so they never count in plans, the directory, leaderboards or stats.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

const enterHandoffTTL = time.Minute

func enterHandoffKey(token string) string { return "enterhandoff:" + token }

// adminEnterTenant: POST /api/admin/tenants/{id}/enter (super admin) → {url} on the tenant's host.
func (s *Server) adminEnterTenant(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	if !s.subdomainMode() {
		writeErr(w, 400, "not_subdomain")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := principal(r)
	homeTenant := p.AccountTenantID()
	var me store.User
	if err := s.DB.InTenant(r.Context(), homeTenant, func(tx pgx.Tx) error {
		var e error
		me, e = store.GetUser(r.Context(), tx, p.UserID)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	np, err := s.enterPrincipal(r, t.ID, me, homeTenant)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, _ := json.Marshal(np)
	token := auth.RandomToken(32)
	if err := s.RDB.Set(r.Context(), enterHandoffKey(token), b, enterHandoffTTL).Err(); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: tenant entered", "tenant", t.ID, "by", p.UserID, "user", np.UserID,
		"visitor", np.Visitor != nil, "critical", true)
	writeJSON(w, 200, map[string]any{"url": s.tenantURL(t.Slug) + "/api/auth/enter/" + token})
}

// enterPrincipal: the session of super admin me (account in homeTenant) in tenant target – their own account with the
// same email there, elevated for the session, or a visitor session without a player identity.
func (s *Server) enterPrincipal(r *http.Request, target uuid.UUID, me store.User, homeTenant uuid.UUID) (auth.Principal, error) {
	own, err := s.ownAccountIn(r, target, me.Email)
	switch {
	case err == nil:
		return auth.Principal{UserID: own.ID, TenantID: target, Role: own.Role, Email: own.Email, SuperAdmin: own.Role != store.RoleSuperAdmin}, nil
	case errors.Is(err, store.ErrNotFound):
		v := &auth.Visitor{HomeTenantID: homeTenant, Name: me.DisplayName}
		if me.PhotoKey != nil {
			v.Photo = *me.PhotoKey
		}
		return auth.Principal{UserID: me.ID, TenantID: target, Role: store.RoleSuperAdmin, Email: me.Email, SuperAdmin: true, Visitor: v}, nil
	}
	return auth.Principal{}, err
}

// enterOnLogin: a super admin signs in (password+TOTP or passkey) on the host of a tenant their account doesn't
// belong to → the same session as "Open" from the console. false = not applicable (caller answers wrong_host).
func (s *Server) enterOnLogin(w http.ResponseWriter, r *http.Request, accountTenant, userID uuid.UUID, method string) bool {
	hi := s.host(r)
	if hi.Mode != hostTenant || hi.Tenant == nil {
		return false
	}
	var me store.User
	if err := s.DB.InTenant(r.Context(), accountTenant, func(tx pgx.Tx) error {
		var e error
		me, e = store.GetUser(r.Context(), tx, userID)
		return e
	}); err != nil {
		return false
	}
	np, err := s.enterPrincipal(r, hi.Tenant.ID, me, accountTenant)
	if err != nil {
		s.fail(w, r, err)
		return true
	}
	s.Sessions.Destroy(r.Context(), w, r)
	if err := s.Sessions.Create(r.Context(), w, np); err != nil {
		s.fail(w, r, err)
		return true
	}
	if np.Visitor == nil && store.IsStaffRole(effectivePrincipal(np).Role) { // straight into the admin area
		if err := s.setAdminModeKey(r.Context(), adminModeKeyFor(np), true); err != nil {
			slog.WarnContext(r.Context(), "admin mode on", "err", err)
		}
	}
	slog.InfoContext(r.Context(), "audit: tenant entered", "tenant", hi.Tenant.ID, "by", userID, "user", np.UserID,
		"visitor", np.Visitor != nil, "via", method, "critical", true)
	logLogin(r, method, hi.Tenant.ID, np.UserID, store.RoleSuperAdmin)
	writeJSON(w, 200, map[string]bool{"ok": true})
	return true
}

// ownAccountIn: an enabled, not deleted account with this email (case-insensitive) in the tenant.
func (s *Server) ownAccountIn(r *http.Request, tenantID uuid.UUID, email string) (store.User, error) {
	var u store.User
	if strings.TrimSpace(email) == "" {
		return u, store.ErrNotFound
	}
	err := s.DB.InTenant(r.Context(), tenantID, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT id FROM users WHERE tenant_id=$1 AND lower(email)=lower($2)
			AND account_enabled AND deleted_at IS NULL AND NOT guest ORDER BY created_at LIMIT 1`, tenantID, email).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	})
	return u, err
}

// enterClaim: GET /api/auth/enter/{token} (target tenant host) – single use, creates the session and redirects to
// /admin there (or to the admin tab given as ?to=/admin/<tab>, e.g. from the overview tiles of the platform console).
func (s *Server) enterClaim(w http.ResponseWriter, r *http.Request) {
	raw, err := s.RDB.GetDel(r.Context(), enterHandoffKey(chi.URLParam(r, "token"))).Bytes()
	var p auth.Principal
	if err != nil || json.Unmarshal(raw, &p) != nil || !p.SuperAdmin && p.Role != store.RoleSuperAdmin {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if hi := s.host(r); !s.subdomainMode() || hi.Mode != hostTenant || hi.Tenant == nil || hi.Tenant.ID != p.TenantID {
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	s.Sessions.Destroy(r.Context(), w, r) // a session of somebody else on this host is replaced
	if err := s.Sessions.Create(r.Context(), w, p); err != nil {
		s.fail(w, r, err)
		return
	}
	if p.Visitor == nil && store.IsStaffRole(effectivePrincipal(p).Role) { // straight into the admin area
		if err := s.setAdminModeKey(r.Context(), adminModeKeyFor(p), true); err != nil {
			slog.WarnContext(r.Context(), "admin mode on", "err", err)
		}
	}
	logLogin(r, "enter", p.TenantID, p.UserID, store.RoleSuperAdmin)
	http.Redirect(w, r, enterTarget(r.URL.Query().Get("to")), http.StatusSeeOther)
}

// enterAdminTab: allowed ?to= targets of the enter handoff – local admin paths only (no open redirect).
var enterAdminTab = regexp.MustCompile(`^/admin/[a-z]+$`)

func enterTarget(to string) string {
	if enterAdminTab.MatchString(to) {
		return to
	}
	return "/admin"
}

// visitorAllowed: the API paths a visiting super admin may use.
func visitorAllowed(r *http.Request) bool {
	path := r.URL.Path
	switch {
	case path == "/api/me" && r.Method == http.MethodGet,
		strings.HasPrefix(path, "/api/admin/"),
		strings.HasPrefix(path, "/api/media/"),
		strings.HasPrefix(path, "/api/about/"),
		path == "/api/client-errors",
		path == "/api/ws":
		return true
	}
	return false
}

// visitorGuard: visitors (enter.go) have no player identity → 403 "visitor" outside /api/me and /api/admin/*.
func visitorGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if principal(r).Visitor != nil && !visitorAllowed(r) {
			writeErr(w, http.StatusForbidden, "visitor")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminConsoleURL: the platform console for super admins in subdomain mode (null otherwise).
func (s *Server) adminConsoleURL(p auth.Principal) any {
	if !s.subdomainMode() || p.Impersonation != nil || realRoleOf(p) != store.RoleSuperAdmin {
		return nil
	}
	return s.hostURL("admin")
}

// visitorMe: /api/me for a visitor – the same shape as for players, without game data.
func (s *Server) visitorMe(w http.ResponseWriter, r *http.Request, p auth.Principal, t store.Tenant) {
	var photo *string
	if p.Visitor.Photo != "" {
		photo = &p.Visitor.Photo
	}
	settings := store.UserSettings{UserID: p.UserID, TenantID: t.ID, Locale: "auto", Theme: "system", Notifications: true,
		Audio: "all", LearnTrainer: true, ChatPush: true, ChatMail: true}
	writeJSON(w, 200, map[string]any{
		"user": meUser{ID: p.UserID, Email: p.Email, DisplayName: p.Visitor.Name, Departments: []string{}, Photo: photo,
			Role: store.RoleSuperAdmin},
		"tenant": map[string]any{"id": t.ID, "name": t.Name, "slug": t.Slug, "skin": s.skinFor(r.Context(), t), "brand": brandOf(t), "status": t.Status,
			"demo": t.Settings.Demo, "edition": editionOf(t), "questionLanguages": questionLanguagesOf(t),
			"familyVisibility": familyVisibilityJSON(t, nil, false)},
		"family":          nil,
		"impersonation":   nil,
		"visitor":         true,
		"adminConsoleUrl": s.adminConsoleURL(p),
		"canImpersonate":  impersonatableRoles(p),
		"adminMode":       map[string]any{"available": true, "on": true},
		"mcpAvailable":    false, // no account in this tenant → no OAuth grant possible
		"profileEditUrl":  "",
		"stats":           store.PlayerStats{UserID: p.UserID},
		"level":           game.LevelFromXP(0),
		"settings":        settings,
		"skins":           s.skinsFor(r.Context(), t, ""),
		"online":          s.Hub.Online(t.ID),
		"questionGate":    game.GateState{},
		"questionsToday":  game.DailyUsage{},
		"daily": map[string]any{"streak": 0, "bonus": 0, "claimed": false, "answeredToday": 0,
			"needed": game.DailyBonusQuestions, "tomorrowBonus": 0},
		"ai":       game.AIQuota{},
		"teamFull": false,
		"teamSetup": map[string]any{"people": 0, "need": game.MinPeopleToPlay, "blocked": false,
			"boostPlayers": game.ReferralBoostPlayers},
		"authMode":         authModeOf(t),
		"profileEditable":  false,
		"profileComplete":  true,
		"photoUpload":      false,
		"learnTrainer":     map[string]bool{"tenant": t.Settings.LearnTrainerEnabled(), "active": false},
		"reportMessages":   0,
		"questionMessages": 0,
	})
}
