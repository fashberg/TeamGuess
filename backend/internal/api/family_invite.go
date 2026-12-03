package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family: players invite relatives by email (family tenants only).
//
//	GET  /api/family/invitable?lang=            → [{personId, name, photo, relation, steps, invitedAt}]
//	POST /api/family/persons/{id}/invite         {email, lang?} → {ok, invitedAt}
//
// A player may invite family persons at most playerInviteSteps kinship steps away from their own person
// (family.Graph.Dist: parents, children, partner, siblings, grandparents/-children, parents-/children-in-law,
// step-parents/-children, godparents) who are visible to them, alive, no pet, not excluded, not waiting for
// moderation and without a used login. The invitation is the personal admin invitation (invitations table, mailed
// /invite/<token> link, 14 days, a new one replaces the pending one): the person gets a player account linked to
// the family person right away (like the admin "link + invite" flow – a login that was never used, so the real
// person can still claim it). The link only ever goes out by mail, never to the inviter. Accepting it (acceptInvite)
// credits the inviter like a referral (game.OnLogin with the inviter's code) and runs the family join effects
// (anchors, kids mode under 14 – familyInviteJoined).

const (
	playerInviteSteps        = 2  // kinship steps a player may reach with an invitation
	playerInvitesPerDay      = 10 // invitations per inviter and day
	playerInvitesPerPersonDy = 3  // invitations per invited person and day
)

// invitableCheck: may the viewer invite person id? Returns the person or an httpErr / store.ErrNotFound.
// reusable reports whether the person's login (if any) is still unused and may take the invitation. staff
// (moderators/admins of the tenant, platform admins) reach every person of the tenant; players only visible persons
// within playerInviteSteps of their own person. Persons still waiting for moderation may be invited (the add-person
// dialog offers it right away) – the referral credit waits for the approval (inviteRefCode).
func (c *famCtx) invitableCheck(id uuid.UUID, reusable func(uuid.UUID) bool, staff bool) (*family.Person, error) {
	var p *family.Person
	if staff {
		p = c.g.Person(id)
	} else {
		if c.me == nil {
			return nil, errStatus(http.StatusForbidden, "not_in_reach")
		}
		p = c.person(id)
	}
	if p == nil {
		return nil, store.ErrNotFound
	}
	if c.me != nil && p.ID == c.me.ID {
		return nil, errStatus(http.StatusConflict, "already_has_login")
	}
	if !staff {
		if d, ok := c.g.Dist(c.me.ID, id); !ok || d > playerInviteSteps {
			return nil, errStatus(http.StatusForbidden, "not_in_reach")
		}
	}
	if p.IsPet() || p.Deceased || p.Excluded {
		return nil, errStatus(http.StatusConflict, "not_invitable")
	}
	if p.UserID != nil && (!c.unusedLogins[*p.UserID] || !reusable(*p.UserID)) {
		return nil, errStatus(http.StatusConflict, "already_has_login")
	}
	return p, nil
}

// reusableLogin: an unused login may receive the invitation unless it is disabled, deleted or a guest.
func reusableLogin(ctx context.Context, tx pgx.Tx) func(uuid.UUID) bool {
	return func(id uuid.UUID) bool {
		u, err := store.GetUser(ctx, tx, id)
		return err == nil && u.AccountEnabled && u.DeletedAt == nil && !u.Guest && !store.IsAdminRole(u.Role)
	}
}

// familyInvitable: GET /api/family/invitable – the persons the caller may invite (empty without own person).
func (s *Server) familyInvitable(w http.ResponseWriter, r *http.Request) {
	type row struct {
		PersonID  uuid.UUID  `json:"personId"`
		Name      string     `json:"name"`
		Photo     *string    `json:"photo"`
		Relation  string     `json:"relation"`
		Steps     int        `json:"steps"`
		InvitedAt *time.Time `json:"invitedAt"`
		userID    *uuid.UUID
	}
	lang := langOf(r)
	out := []row{}
	t := tenantFrom(r.Context())
	if !s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.me == nil || c.guest() || t.Settings.Demo { // demo tenants: nobody is invited
			return nil
		}
		if !c.staff() && !t.PlayersInvite() { // closed beta: only staff invite → nothing to offer
			return nil
		}
		reusable := reusableLogin(ctx, tx)
		for id, d := range c.g.DistAll(c.me.ID) {
			if d == 0 || d > playerInviteSteps {
				continue
			}
			p, err := c.invitableCheck(id, reusable, false)
			if err != nil {
				continue
			}
			out = append(out, row{PersonID: id, Name: p.DisplayName(), Photo: nilIfBlank(p.PhotoKey),
				Relation: c.g.LabelOf(c.me.ID, id, lang), Steps: d, userID: p.UserID})
		}
		return nil
	}) {
		return
	}
	var users []uuid.UUID
	for _, o := range out {
		if o.userID != nil {
			users = append(users, *o.userID)
		}
	}
	pending, err := store.PendingInvitations(r.Context(), s.DB.Sys, t.ID, users)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range out {
		if out[i].userID != nil {
			if at, ok := pending[*out[i].userID]; ok {
				out[i].InvitedAt = &at
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Steps != out[j].Steps {
			return out[i].Steps < out[j].Steps
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, 200, out)
}

// inviteFamilyPerson: POST /api/family/persons/{id}/invite[?tenant=] {email, lang?} – create (or reuse the unused)
// player account of the person with that address, link it and mail the personal invitation link. Staff (moderators,
// admins – also with admin mode off – and platform admins, with ?tenant= like the admin family calls) may invite any
// person of the tenant and also in closed beta; players only relatives within reach.
func (s *Server) inviteFamilyPerson(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Email string `json:"email"`
		Lang  string `json:"lang"`
		// staff only: return the personal link instead of mailing it (when mail doesn't arrive – pass it on yourself)
		CopyLink bool `json:"copyLink"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	p := principal(r)
	staff := p.IsSuperAdmin() || store.IsStaffRole(p.Role)
	admin := r.URL.Query().Get("tenant") != ""
	if (admin || in.CopyLink) && !staff {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	t, ok := s.familyTenant(w, r, admin)
	if !ok {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !directory.ValidEmail(email) || !store.HasMailbox(email) {
		writeErr(w, 400, "invalid_email")
		return
	}
	if t.Settings.Demo {
		writeErr(w, 400, errDemoNoMail)
		return
	}
	if !in.CopyLink && (s.Mailer == nil || !s.Mailer.Configured()) {
		writeErr(w, http.StatusServiceUnavailable, "smtp_not_configured")
		return
	}
	ctx := r.Context()
	// never hand out a login for a platform admin address (its proof would elevate the session) – generic answer
	if s.isSuperAdminEmail(email) {
		writeErr(w, http.StatusConflict, "email_in_use")
		return
	}
	if exists, err := store.SuperAdminEmailExists(ctx, s.DB.Sys, email); err != nil || exists {
		writeErr(w, http.StatusConflict, "email_in_use")
		return
	}
	var u store.User
	var created, emailChanged, claimPending bool
	if !s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if err := c.requireWriter(); err != nil {
			return err
		}
		if !staff && !t.PlayersInvite() { // closed beta: only staff invite
			return errStatus(http.StatusForbidden, "invites_closed")
		}
		person, err := c.invitableCheck(id, reusableLogin(ctx, tx), staff)
		if err != nil {
			return err
		}
		if s.limit(ctx, "pinv:by:"+p.UserID.String(), playerInvitesPerDay, 24*time.Hour) ||
			s.limit(ctx, "pinv:p:"+id.String(), playerInvitesPerPersonDy, 24*time.Hour) {
			return errStatus(http.StatusTooManyRequests, "rate_limited")
		}
		ex, err := store.GetUserByEmail(ctx, tx, t.ID, email)
		switch {
		case err == nil:
			if person.UserID == nil || ex.ID != *person.UserID {
				return errStatus(http.StatusConflict, "email_in_use")
			}
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		if person.UserID == nil {
			// linking takes over the person's object count (a person without login counts itself) → only the seat
			if err := plans.CheckUserChange(ctx, tx, t, store.User{}, store.User{Role: store.RolePlayer, AccountEnabled: true}); err != nil {
				return err
			}
			uid, err := store.CreateUser(ctx, tx, t.ID, nil, email, person.DisplayName(), store.RolePlayer)
			if err != nil {
				return err
			}
			if err := store.LinkFamilyPerson(ctx, tx, id, &uid); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return errStatus(http.StatusConflict, "already_has_login")
				}
				return err
			}
			created = true
			// confirmClaims: like a claim of someone else's person – the inviter vouches only for persons they entered
			// (staff confirm claims anyway)
			if !staff && t.FamilyConfirmClaims() && (person.CreatedBy == nil || *person.CreatedBy != p.UserID) {
				if err := store.SetFamilyClaimPending(ctx, tx, id, true); err != nil {
					return err
				}
				claimPending = true
			}
			u, err = store.GetUser(ctx, tx, uid)
			return err
		}
		// unused login of the person (admin link or an earlier invitation): new address, unlock for playing
		cur, err := store.GetUser(ctx, tx, *person.UserID)
		if err != nil {
			return err
		}
		if !strings.EqualFold(cur.Email, email) {
			if err := store.SetUserEmail(ctx, tx, cur.ID, email); err != nil {
				return err
			}
			emailChanged = true
		}
		if !store.CanPlay(cur.Role) {
			if err := plans.CheckRole(ctx, tx, t, cur, store.RolePlayer); err != nil {
				return err
			}
			if err := store.SetUserRole(ctx, tx, cur.ID, store.RolePlayer); err != nil {
				return err
			}
		}
		u, err = store.GetUser(ctx, tx, cur.ID)
		return err
	}) {
		return
	}
	if created || emailChanged {
		s.Sessions.DestroyUser(ctx, u.ID) // nobody signed in yet; a changed address must not keep an old session
	}
	s.Engine.InvalidateDirectory(t.ID)
	if in.CopyLink { // staff: the link instead of the mail (same token, rate limit and audit; never logged)
		if s.limit(ctx, "invmail:"+u.ID.String(), inviteMailsPerHour, time.Hour) {
			writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		link, err := s.newInvitationLinkFor(r, t, u, &id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		slog.InfoContext(ctx, "audit: player invitation", "tenant", t.Slug, "by", p.UserID, "user", u.ID, "person", id,
			"staff", staff, "newLogin", created, "emailChanged", emailChanged, "claimPending", claimPending, "linkCopied", true, "critical", true)
		writeJSON(w, 200, map[string]any{"ok": true, "invitedAt": time.Now(), "link": link})
		return
	}
	switch code := s.sendInvitationFor(r, t, u, s.inviteLang(r, in.Lang), &id); code {
	case "":
	case "rate_limited":
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	case "smtp_not_configured":
		writeErr(w, http.StatusServiceUnavailable, code)
		return
	default:
		writeErr(w, http.StatusBadGateway, code)
		return
	}
	// no address in the log (unknown person): only whether it was new or changed
	slog.InfoContext(ctx, "audit: player invitation", "tenant", t.Slug, "by", p.UserID, "user", u.ID, "person", id,
		"staff", staff, "newLogin", created, "emailChanged", emailChanged, "claimPending", claimPending)
	writeJSON(w, 200, map[string]any{"ok": true, "invitedAt": time.Now()})
}

// inviteRefCode: for a player invitation the inviter's personal invite code, so the first login credits them like
// a referral (game.OnLogin; "" otherwise). No credit while the person still waits for moderation (a made-up relative
// must not earn points) or when the inviter is not a login of this tenant (platform admins).
func (s *Server) inviteRefCode(ctx context.Context, inv store.Invitation) string {
	if inv.FamilyPersonID == nil || inv.CreatedBy == nil || *inv.CreatedBy == inv.UserID {
		return ""
	}
	code := ""
	if err := s.DB.InTenant(ctx, inv.TenantID, func(tx pgx.Tx) error {
		if _, err := store.GetUser(ctx, tx, *inv.CreatedBy); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		fp, err := store.GetFamilyPerson(ctx, tx, *inv.FamilyPersonID)
		if err != nil || fp.ModPending {
			if errors.Is(err, store.ErrNotFound) {
				err = nil
			}
			return err
		}
		code, err = store.GetOrCreateReferralCode(ctx, tx, *inv.CreatedBy, inv.TenantID, game.NewReferralCode)
		return err
	}); err != nil {
		slog.WarnContext(ctx, "player invitation: referral code", "tenant", inv.TenantSlug, "user", inv.UserID, "err", err)
		return ""
	}
	return code
}

// familyInviteJoined: after an accepted invitation in a family tenant – link the person of a player invitation if
// the link got lost meanwhile, record the anchors ("invited" needs the referral row of the login hook) and start a
// player under 14 in kids mode.
func (s *Server) familyInviteJoined(ctx context.Context, inv store.Invitation) {
	t, err := s.tenant(ctx, inv.TenantID)
	if err != nil || !t.IsFamily() {
		return
	}
	var kidsCh game.KidsChange
	err = s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		fp, err := store.GetFamilyPersonByUser(ctx, tx, inv.UserID)
		if errors.Is(err, store.ErrNotFound) && inv.FamilyPersonID != nil {
			target, terr := store.GetFamilyPerson(ctx, tx, *inv.FamilyPersonID)
			if terr != nil || target.UserID != nil {
				return nil // gone or someone else's by now
			}
			if err := store.LinkFamilyPerson(ctx, tx, target.ID, &inv.UserID); err != nil {
				return err
			}
			fp, err = target, nil
		}
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		if err := store.EnsureFamilyAnchors(ctx, tx, fp.ID); err != nil {
			return err
		}
		kidsCh, err = game.KidsOnJoin(ctx, tx, t, inv.UserID)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "family invitation join", "tenant", t.Slug, "user", inv.UserID, "err", err)
		return
	}
	s.Engine.InvalidateDirectory(t.ID)
	s.Engine.AfterKidsChange(ctx, t, inv.UserID, kidsCh)
}
