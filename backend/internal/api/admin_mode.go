package api

// Admin mode: moderators and admins play like everybody else (same range, same questions, no extra rights) and
// switch admin mode on when they want to administer (account menu, /admin). The flag lives in Redis per account
// with a lifetime of adminModeTTL; fetching a question (play mode) switches it off again. Dev logins (DEV_AUTH)
// start with admin mode on.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

const adminModeTTL = 12 * time.Hour

func adminModeKey(userID uuid.UUID) string { return "adminmode:" + userID.String() }

// adminModeKeyFor: an impersonating admin has their own flag (never the real person's).
func adminModeKeyFor(p auth.Principal) string {
	if p.Impersonation != nil {
		return "adminmode:imp:" + p.Impersonation.By.UserID.String() + ":" + p.UserID.String()
	}
	return adminModeKey(p.UserID)
}

// applyAdminMode turns a staff principal into a player unless admin mode is on.
func (s *Server) applyAdminMode(ctx context.Context, p auth.Principal) auth.Principal {
	if !store.IsStaffRole(p.Role) {
		return p
	}
	p.RealRole = p.Role
	if p.Visitor != nil { // visiting super admin (enter.go): there is no player to fall back to
		p.Elevated = true
		return p
	}
	on := s.AdminModeDefault
	if v, err := s.RDB.Get(ctx, adminModeKeyFor(p)).Result(); err == nil {
		on = v == "1"
	}
	if on {
		p.Elevated = true
		return p
	}
	p.Role = store.RolePlayer
	return p
}

// setAdminMode switches admin mode for a user (on: valid for adminModeTTL).
func (s *Server) setAdminMode(ctx context.Context, userID uuid.UUID, on bool) error {
	return s.setAdminModeKey(ctx, adminModeKey(userID), on)
}

func (s *Server) setAdminModeKey(ctx context.Context, key string, on bool) error {
	v := "0" // explicit "off" (overrides AdminModeDefault)
	if on {
		v = "1"
	}
	return s.RDB.Set(ctx, key, v, adminModeTTL).Err()
}

// putAdminMode: PUT /api/me/admin-mode {on} – staff only.
func (s *Server) putAdminMode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	p := principal(r)
	if !store.IsStaffRole(p.RealRole) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	if err := s.setAdminModeKey(r.Context(), adminModeKeyFor(p), in.On); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: admin mode", "on", in.On, "role", p.RealRole, "by", p.UserID)
	writeJSON(w, 200, map[string]any{"on": in.On})
}

// myAdminTodos: GET /api/me/admin-todos – number of open to-dos of the own tenant for staff, also while admin mode is
// off (header shield). Impersonating sessions get 0: the badge belongs to the real staff account.
func (s *Server) myAdminTodos(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !store.IsStaffRole(p.RealRole) && !p.SuperAdmin {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	if p.Impersonation != nil || p.Visitor != nil {
		writeJSON(w, 200, map[string]int{"todos": 0})
		return
	}
	n, err := store.StaffTodos(r.Context(), s.DB.Sys, p.TenantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]int{"todos": n})
}

// playAsPlayer: play routes always run as an ordinary player – admin mode is switched off, so an admin gets exactly
// the questions everybody else would get.
func (s *Server) playAsPlayer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		if p.Elevated {
			if err := s.setAdminModeKey(r.Context(), adminModeKeyFor(p), false); err != nil {
				slog.WarnContext(r.Context(), "admin mode off", "err", err)
			}
			p.Elevated, p.Role = false, store.RolePlayer
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

// auditQuestionChange: every successful admin/moderator change to questions (status, retry, company questions) is
// an audit log line – nobody edits questions unnoticed.
func (s *Server) auditQuestionChange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(ww, r)
		if ww.status < 300 {
			p := principal(r)
			slog.InfoContext(r.Context(), "audit: question changed", "method", r.Method, "path", r.URL.Path, "by", p.UserID, "role", p.Role)
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
