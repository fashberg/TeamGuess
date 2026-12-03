package api

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

const refCookie = "tg_ref"

var refCodeRe = regexp.MustCompile(`^[a-z0-9]{6,16}$`)

// setRef remembers the invite code until login (cookie, 14 days).
func (s *Server) setRef(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil || !refCodeRe.MatchString(strings.ToLower(in.Code)) {
		writeErr(w, 400, "bad_request")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: refCookie, Value: strings.ToLower(in.Code), Path: "/", HttpOnly: true,
		Secure: strings.HasPrefix(s.Cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 14 * 24 * 3600})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// afterLogin: first login, activation for playing + invite points; the cookie is discarded afterwards.
// Runs before the session is created and returns the (possibly new) role for the session.
func (s *Server) afterLogin(w http.ResponseWriter, r *http.Request, t store.Tenant, userID uuid.UUID, role string) string {
	return s.afterLoginCode(w, r, t, userID, role, "")
}

// afterLoginCode like afterLogin; code is an invite code remembered when the email code was requested
// (the link from the email may be opened in another browser without the tg_ref cookie).
func (s *Server) afterLoginCode(w http.ResponseWriter, r *http.Request, t store.Tenant, userID uuid.UUID, role, code string) string {
	if c, err := r.Cookie(refCookie); err == nil && refCodeRe.MatchString(c.Value) {
		code = c.Value
		http.SetCookie(w, &http.Cookie{Name: refCookie, Value: "", Path: "/", MaxAge: -1})
	}
	if res := s.Engine.OnLogin(r.Context(), t, userID, code); res.Promoted && role == store.RoleEmployee {
		role = store.RolePlayer
	}
	s.Engine.WarmDistances(t.ID, userID) // precompute distances for question selection in Redis
	return role
}

// loginBlocked: suspended tenants only allow super admins to log in.
func loginBlocked(t store.Tenant, role string) bool {
	return t.Status == store.TenantInactive && role != store.RoleSuperAdmin
}

func (s *Server) myReferral(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var code string
	var list []store.ReferralRow
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if code, err = store.GetOrCreateReferralCode(r.Context(), tx, p.UserID, t.ID, game.NewReferralCode); err != nil {
			return err
		}
		list, err = store.ListReferrals(r.Context(), tx, p.UserID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	link := s.tenantLoginURL(t.Slug) + "?ref=" + code
	png, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	earned := 0
	for _, x := range list {
		earned += x.Points
	}
	writeJSON(w, 200, map[string]any{"code": code, "link": link, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		"points": game.ReferralPoints, "earned": earned, "count": len(list)})
}

func (s *Server) myReferrals(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var list []store.ReferralRow
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		list, err = store.ListReferrals(r.Context(), tx, p.UserID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if list == nil {
		list = []store.ReferralRow{}
	}
	writeJSON(w, 200, map[string]any{"referrals": list})
}

// publicProfile: a colleague's profile (without actions). Opted out/disabled → 404.
func (s *Server) publicProfile(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var u store.User
	var stats store.PlayerStats
	var familyPersonID *uuid.UUID // family tenants: linked person (tree icon → /family/tree?select=…)
	kid := false                  // kids mode (teddy next to the name)
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if u, err = store.GetUser(r.Context(), tx, id); err != nil {
			return err
		}
		if t.IsFamily() {
			if fp, e := store.GetFamilyPersonByUser(r.Context(), tx, id); e == nil {
				familyPersonID = &fp.ID
			}
			set, e := s.Engine.KidsSet(r.Context(), tx, t)
			if e != nil {
				return e
			}
			kid = set[id]
			if t.FamilyVisibilityOn() && id != p.UserID { // visibility filter: persons outside the radius → 404
				fc, err := s.loadFamCtx(r.Context(), tx, t, p.UserID, p.Role, false)
				if err != nil {
					return err
				}
				if !fc.seesUser(id) {
					return store.ErrNotFound
				}
			}
		}
		stats, err = store.GetStats(r.Context(), tx, id)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if id != p.UserID && (!u.AccountEnabled || u.UserOptOut || u.AdminOptOut) {
		writeErr(w, 404, "not_found")
		return
	}
	email := store.VisibleEmail(u.Email) // demo guests / people without email: synthetic placeholder, never shown
	user := map[string]any{"id": u.ID, "email": email, "guest": u.Guest, "displayName": u.DisplayName, "givenName": u.GivenName,
		"surname": u.Surname, "jobTitle": u.JobTitle, "department": u.DepartmentName, "departments": orEmpty(u.Departments), "manager": u.ManagerName,
		"managerId": u.ManagerID, "photo": u.PhotoKey, "location": u.Location, "since": monthOf(u.HireDate),
		"newbie": game.IsNewbie(u.HireDate, time.Now())}
	if c := shortCodeFor(t, u.CodeSource()); c != "" {
		user["code"] = c
	}
	if familyPersonID != nil {
		user["familyPersonId"] = familyPersonID
	}
	if kid {
		user["kids"] = true
	}
	writeJSON(w, 200, map[string]any{
		"user":  user,
		"level": game.LevelFromXP(stats.XP),
		"stats": map[string]any{"points": stats.Points, "streakDays": stats.StreakDays, "bestStreak": stats.BestStreak},
		"self":  id == p.UserID,
	})
}

// peopleList: all colleagues of a department (?department=) or a location (?location=).
func (s *Server) peopleList(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	dep, loc := strings.TrimSpace(r.URL.Query().Get("department")), strings.TrimSpace(r.URL.Query().Get("location"))
	if dep == "" && loc == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	var users []store.User
	var kids map[uuid.UUID]bool
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if users, err = store.PeopleByGroup(r.Context(), tx, dep, loc); err != nil {
			return err
		}
		kids, err = s.Engine.KidsSet(r.Context(), tx, t)
		return err
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	now := time.Now()
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		row := map[string]any{"id": u.ID, "name": u.DisplayName, "jobTitle": u.JobTitle, "department": u.DepartmentName,
			"departments": orEmpty(u.Departments),
			"location":    u.Location, "photo": u.PhotoKey, "newbie": game.IsNewbie(u.HireDate, now)}
		if c := shortCodeFor(t, u.CodeSource()); c != "" {
			row["code"] = c
		}
		if kids[u.ID] {
			row["kids"] = true
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"people": out})
}

// ---- Tenant-wide invite link (admins) ----
// Same effect as a valid personal invitation (unlock in status "invite", self-registration in manual tenants)
// but without referral points. GET shows, POST creates/regenerates (the old link stops working), DELETE revokes.

func (s *Server) inviteLinkTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	p := principal(r)
	if err != nil || (!p.IsSuperAdmin() && id != p.TenantID) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	return t, true
}

func (s *Server) writeInviteLink(w http.ResponseWriter, r *http.Request, t store.Tenant, code string) {
	if code == "" {
		writeJSON(w, 200, map[string]any{"code": nil, "link": nil})
		return
	}
	link := s.tenantLoginURL(t.Slug) + "?ref=" + code
	png, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"code": code, "link": link, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}

func (s *Server) adminGetInviteLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	var code string
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		code, e = store.TenantInviteCode(r.Context(), tx)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeInviteLink(w, r, t, code)
}

func (s *Server) adminCreateInviteLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	if t.Settings.Demo { // demo tenants: visitors enter as guests only, nobody joins with an account
		writeErr(w, http.StatusForbidden, errDemoForbidden)
		return
	}
	code := game.NewTenantInviteCode()
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		return store.SetTenantInviteCode(r.Context(), tx, t.ID, code, principal(r).UserID)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: tenant invite link generated", "tenant", t.ID, "by", principal(r).UserID, "critical", true)
	s.writeInviteLink(w, r, t, code)
}

func (s *Server) adminDeleteInviteLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error { return store.DeleteTenantInviteCode(r.Context(), tx) }); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: tenant invite link revoked", "tenant", t.ID, "by", principal(r).UserID, "critical", true)
	s.writeInviteLink(w, r, t, "")
}
