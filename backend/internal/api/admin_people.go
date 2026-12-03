package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Adding people by hand in tenants without SSO (authMode "manual"):
//
//	POST /api/admin/users?tenant=              {givenName, surname, email?, jobTitle, department, location, hireDate?,
//	                                            managerId?, role, invite?, lang?} → 201 {user, invited, inviteError?, loginUrl}
//	POST /api/admin/users/{id}/invite?tenant=  {lang?} → (re)send the invitation → {invited, inviteError?, email, loginUrl}
//
// The admin-entered values are the person's source data (imported snapshot, source "manual"), not overrides – just
// like a self-edit or an XLSX import. The invitation mail carries a personal one-time link (<tenant URL>/invite/<token>,
// 14 days, a resend invalidates the previous link): the person sets a password there and is signed in – the link
// came by email, so no extra email code is needed (see acceptInvite). loginUrl (tenant login with ?first=1) remains
// for sharing by hand; it opens the self-service first sign-in with an email code.

const (
	inviteMailsPerHour = 5                   // invitation mails per person and hour (resend button)
	playerInviteTTL    = 14 * 24 * time.Hour // validity of a personal invitation link
)

var (
	errEmailExists  = errors.New("email_exists")
	errEmailDeleted = errors.New("email_deleted") // the address belongs to a soft-deleted person
)

// adminUserRow: one row of GET /api/admin/users (also returned for a newly created person).
type adminUserRow struct {
	store.User
	Email  string  `json:"email"` // "" for no-email placeholders
	Photo  *string `json:"photo"`
	Level  int     `json:"level"`
	Points int64   `json:"points"`
	Answ   int     `json:"answered"`
	// soft-deleted accounts: automatic final purge at
	PurgeAt *time.Time `json:"purgeAt,omitempty"`
	// effective gender + source – company edition only (set by the list handler), never shown to players
	GenderInfo *store.GenderInfo `json:"genderInfo,omitempty"`
	// family tenants: the family person linked to the login
	FamilyPerson *adminFamilyRef `json:"familyPerson,omitempty"`
}

func newAdminUserRow(u store.User, st store.PlayerStats) adminUserRow {
	row := adminUserRow{User: u, Email: store.VisibleEmail(u.Email), Photo: u.PhotoKey, Level: game.LevelFromXP(st.XP).Level,
		Points: st.Points, Answ: st.Answered}
	if u.DeletedAt != nil {
		at := store.PurgeAt(*u.DeletedAt)
		row.PurgeAt = &at
	}
	return row
}

// adminPeopleTenant: the managed tenant, only if people are maintained by hand (no SSO, no demo tenant).
func (s *Server) adminPeopleTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return t, false
	}
	if !t.Settings.IsManual() {
		writeErr(w, http.StatusBadRequest, "sso_tenant")
		return t, false
	}
	if t.Settings.Demo {
		writeErr(w, http.StatusBadRequest, "demo_tenant")
		return t, false
	}
	return t, true
}

// inviteLoginURL: the tenant login with the address pre-filled, opening "first sign-in" (email code + password) –
// for sharing by hand / self-registration; invitation mails use the personal /invite/<token> link instead.
// Subdomain mode: https://<slug>.<base>/login?…, single mode: PUBLIC_URL/login/<slug>?…
func (s *Server) inviteLoginURL(slug, email string) string {
	base := s.tenantLoginURL(slug)
	if s.subdomainMode() {
		base = s.hostURL(slug) + "/login" // "/" only forwards to the login while ?ref= is set
	}
	return base + "?first=1&email=" + url.QueryEscape(email)
}

// inviteLang: requested language, otherwise the inviter's own setting, otherwise Accept-Language (default German).
func (s *Server) inviteLang(r *http.Request, want string) string {
	if want == "de" || want == "en" {
		return want
	}
	p := principal(r)
	return s.mailLang(r.Context(), r.Header.Get("Accept-Language"), store.Tenant{ID: p.TenantID}, &p.UserID, "")
}

// inviterName: display name of the signed-in admin (super admins live in their own tenant).
func (s *Server) inviterName(ctx context.Context, r *http.Request) string {
	p := principal(r)
	name := ""
	_ = s.DB.InTenant(ctx, p.TenantID, func(tx pgx.Tx) error {
		u, err := store.GetUser(ctx, tx, p.UserID)
		if err == nil {
			name = strings.TrimSpace(u.DisplayName)
		}
		return err
	})
	if name == "" {
		name = "TeamGuess"
	}
	return name
}

// canInvite: an invitation needs a real address and a role that may play (an employee can't sign in to play yet).
func canInvite(u store.User) bool {
	return u.AccountEnabled && store.HasMailbox(u.Email) && store.CanPlay(u.Role)
}

// sendInvitation creates a personal invite token (replacing a pending one) and mails the link; returns "" or an
// error code (smtp_not_configured, rate_limited, mail_failed).
func (s *Server) sendInvitation(r *http.Request, t store.Tenant, u store.User, lang string) string {
	return s.sendInvitationFor(r, t, u, lang, nil)
}

// sendInvitationFor: sendInvitation; personID marks a player invitation of a family relative (family_invite.go).
func (s *Server) sendInvitationFor(r *http.Request, t store.Tenant, u store.User, lang string, personID *uuid.UUID) string {
	if t.Settings.Demo {
		return errDemoNoMail
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		return "smtp_not_configured"
	}
	ctx := r.Context()
	if s.limit(ctx, "invmail:"+u.ID.String(), inviteMailsPerHour, time.Hour) {
		return "rate_limited"
	}
	link, err := s.newInvitationLinkFor(r, t, u, personID)
	if err != nil {
		return "mail_failed"
	}
	msg := mailer.Invitation{Lang: lang, InviterName: s.inviterName(ctx, r), TenantName: t.Name, Email: u.Email,
		Link: link, Days: int(playerInviteTTL.Hours() / 24), Family: t.IsFamily()}.Message(u.Email)
	if err := s.Mailer.Send(ctx, msg); err != nil {
		slog.WarnContext(r.Context(), "invitation mail failed", "tenant", t.Slug, "user", u.ID, "err", err)
		return "mail_failed"
	}
	slog.InfoContext(r.Context(), "audit: invitation sent", "tenant", t.Slug, "by", principal(r).UserID, "user", u.ID)
	return ""
}

// adminCreateUser: POST /api/admin/users – add a person (manual tenants; tenant admins and super admins).
// Family tenants link the login to a family person (new or existing, admin_family_user.go). copyLink (instead of
// invite) returns the personal invitation link to pass on by hand.
func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminPeopleTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		profileInput
		adminFamilyUserInput
		Role     string `json:"role"`
		Invite   bool   `json:"invite"`
		CopyLink bool   `json:"copyLink"`
		Lang     string `json:"lang"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !t.IsFamily() { // the family fields only exist in family tenants
		in.adminFamilyUserInput = adminFamilyUserInput{}
	}
	if in.CopyLink {
		in.Invite = false
	}
	p := principal(r)
	role := in.Role
	if role == "" {
		role = store.RoleEmployee
	}
	// super_admin is never assigned here (platform admins come from the SUPER_ADMINS list)
	if !oneOf(role, store.RoleEmployee, store.RolePlayer, store.RoleModerator, store.RoleTenantAdmin) {
		writeErr(w, 400, "invalid_role")
		return
	}
	if store.IsAdminRole(role) && !p.IsSuperAdmin() { // same rule as the role select: only platform admins appoint admins
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return
	}
	email := ""
	if in.Email != nil {
		email = strings.ToLower(strings.TrimSpace(*in.Email))
	}
	if (in.Invite || in.CopyLink) && (email == "" || !store.CanPlay(role)) {
		writeErr(w, 400, "invite_not_possible")
		return
	}
	linkExisting := in.FamilyPersonID != nil
	if linkExisting && email == "" { // a login for an existing person only makes sense with an address
		writeJSON(w, 400, map[string]any{"error": "invalid_profile", "fields": []string{"email_required"}})
		return
	}
	in.ManagerEmail = nil // the picker sends IDs
	var u store.User
	var personID uuid.UUID
	var reused bool
	var warnings []string
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		ctx := r.Context()
		var codes []string
		var prof store.Profile
		if !linkExisting { // linking: the name comes from the person
			var err error
			prof, err = resolveProfile(ctx, tx, t.ID, uuid.Nil, t.Settings.DepartmentSeparator, in.profileInput)
			var fe fieldErrors
			if errors.As(err, &fe) {
				codes = fe.codes
			} else if err != nil {
				return err
			}
		}
		if t.IsFamily() { // family tenants: no job title / department / location (persons live in the family tree)
			codes = slices.DeleteFunc(codes, func(c string) bool {
				return c == "missing_job_title" || c == "missing_department" || c == "missing_location"
			})
		}
		if email != "" && (!directory.ValidEmail(email) || !store.HasMailbox(email)) {
			codes = append(codes, "invalid_email")
		}
		if len(codes) > 0 {
			return fieldErrors{codes}
		}
		if email != "" {
			role = s.roleFor(email, role)
		}
		if linkExisting {
			personID = *in.FamilyPersonID
			var err error
			u, reused, err = s.adminLinkExistingFamilyLogin(ctx, tx, t, p, personID, email, role)
			return err
		}
		login := email
		if email != "" {
			if ex, err := store.GetUserByEmail(ctx, tx, t.ID, email); err == nil {
				if ex.DeletedAt != nil { // restore instead (Admin → Users → Deleted)
					return errEmailDeleted
				}
				return errEmailExists
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		} else {
			login = store.PlaceholderEmail()
		}
		if err := plans.CheckNewUser(ctx, tx, t, role); err != nil { // objects + the role's seat → 403 plan_limit
			return err
		}
		id, err := store.CreateUser(ctx, tx, t.ID, nil, login, strings.TrimSpace(prof.GivenName+" "+prof.Surname), role)
		if err != nil {
			return err
		}
		prof.Source = "manual" // admin-entered values are the source data (imported snapshot), not overrides
		if err := store.SaveProfile(ctx, tx, t.ID, id, prof); err != nil {
			return err
		}
		if u, err = store.GetUser(ctx, tx, id); err != nil {
			return err
		}
		if t.IsFamily() { // the new login gets its family person right away (+ the optional first relation)
			if personID, warnings, err = s.adminCreateFamilyPersonFor(ctx, tx, t, p, u, prof.GivenName, prof.Surname, in.adminFamilyUserInput); err != nil {
				return err
			}
			u, err = store.GetUser(ctx, tx, id) // name mirrored from the person
		}
		return err
	})
	switch {
	case errors.Is(err, errEmailExists):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "email_exists", "fields": []string{"email_exists"}})
		return
	case errors.Is(err, errEmailDeleted):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "email_deleted", "fields": []string{"email_deleted"}})
		return
	case err != nil:
		s.writeProfileErr(w, r, err)
		return
	}
	if linkExisting {
		s.Sessions.DestroyUser(r.Context(), u.ID) // nobody signed in yet; a changed address must not keep an old session
	}
	s.Engine.InvalidateDirectory(t.ID)
	attrs := []any{"tenant", t.Slug, "by", p.UserID, "user", u.ID, "role", u.Role, "email", email != "", "invite", in.Invite,
		"copyLink", in.CopyLink, "critical", store.IsAdminRole(u.Role)}
	if personID != uuid.Nil {
		attrs = append(attrs, "person", personID, "linkedExisting", linkExisting, "reusedLogin", reused,
			"relation", in.FamilyRelation != nil)
	}
	slog.InfoContext(r.Context(), "audit: person added", attrs...)
	row := newAdminUserRow(u, store.PlayerStats{})
	var invitePerson *uuid.UUID
	if personID != uuid.Nil {
		row.FamilyPerson = &adminFamilyRef{ID: personID, Name: u.DisplayName}
		invitePerson = &personID
	}
	out := map[string]any{"user": row, "invited": false}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	if email != "" {
		out["loginUrl"] = s.inviteLoginURL(t.Slug, email)
	}
	switch {
	case in.CopyLink: // the personal link instead of the mail (same token and rate limit; never logged)
		if s.limit(r.Context(), "invmail:"+u.ID.String(), inviteMailsPerHour, time.Hour) {
			out["inviteError"] = "rate_limited"
			break
		}
		if link, err := s.newInvitationLinkFor(r, t, u, invitePerson); err != nil {
			out["inviteError"] = "link_failed"
		} else {
			out["link"] = link
			slog.InfoContext(r.Context(), "audit: invitation link created", "tenant", t.Slug, "by", p.UserID, "user", u.ID, "critical", true)
		}
	case in.Invite:
		if code := s.sendInvitationFor(r, t, u, s.inviteLang(r, in.Lang), invitePerson); code != "" {
			out["inviteError"] = code
		} else {
			out["invited"] = true
		}
	}
	writeJSON(w, http.StatusCreated, out)
}

// adminInviteUser: POST /api/admin/users/{id}/invite – (re)send the invitation (max. 5 per person and hour).
// newInvitationLink creates a personal invite token for u (replacing a pending one, playerInviteTTL) and returns the
// link. The link proves the email address like the invitation mail does.
func (s *Server) newInvitationLink(r *http.Request, t store.Tenant, u store.User) (string, error) {
	return s.newInvitationLinkFor(r, t, u, nil)
}

// newInvitationLinkFor: newInvitationLink; personID set = player invitation of that family person.
func (s *Server) newInvitationLinkFor(r *http.Request, t store.Tenant, u store.User, personID *uuid.UUID) (string, error) {
	token := auth.RandomToken(32)
	expires, by := time.Now().Add(playerInviteTTL), principal(r).UserID
	var err error
	if personID != nil {
		err = store.ReplacePersonInvitation(r.Context(), s.DB.Sys, t.ID, u.ID, *personID, u.Role, hashToken(token), expires, by)
	} else {
		err = store.ReplaceInvitation(r.Context(), s.DB.Sys, t.ID, u.ID, u.Role, hashToken(token), expires, by)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "invitation token failed", "tenant", t.Slug, "user", u.ID, "err", err)
		return "", err
	}
	return s.tenantURL(t.Slug) + "/invite/" + token, nil
}

// adminInviteLink: POST /api/admin/users/{id}/invite-link → {link, expiresAt} – the personal invitation link without
// sending a mail, for the admin to pass on (WhatsApp …) when mail doesn't arrive. Same rules and rate limit as the
// invitation mail; a new link invalidates the previous one. The link itself is never logged.
func (s *Server) adminInviteLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminPeopleTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if u.Role == store.RoleSuperAdmin && !principal(r).IsSuperAdmin() {
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return
	}
	if !store.HasMailbox(u.Email) {
		writeErr(w, 400, "no_email")
		return
	}
	if !canInvite(u) {
		writeErr(w, 400, "invite_not_possible")
		return
	}
	if s.limit(r.Context(), "invmail:"+u.ID.String(), inviteMailsPerHour, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	link, err := s.newInvitationLink(r, t, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: invitation link created", "tenant", t.Slug, "by", principal(r).UserID, "user", u.ID, "critical", true)
	writeJSON(w, 200, map[string]any{"link": link, "expiresAt": time.Now().Add(playerInviteTTL)})
}

func (s *Server) adminInviteUser(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminPeopleTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Lang string `json:"lang"`
	}
	_ = decode(r, &in) // body is optional
	var u store.User
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		u, e = store.GetUser(r.Context(), tx, id)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if u.Role == store.RoleSuperAdmin && !principal(r).IsSuperAdmin() {
		writeErr(w, http.StatusForbidden, "role_not_allowed")
		return
	}
	if !store.HasMailbox(u.Email) {
		writeErr(w, 400, "no_email")
		return
	}
	if !canInvite(u) {
		writeErr(w, 400, "invite_not_possible")
		return
	}
	out := map[string]any{"invited": false, "email": u.Email, "loginUrl": s.inviteLoginURL(t.Slug, u.Email)}
	switch code := s.sendInvitation(r, t, u, s.inviteLang(r, in.Lang)); code {
	case "":
		out["invited"] = true
	case "rate_limited":
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	default:
		out["inviteError"] = code
	}
	writeJSON(w, 200, out)
}
