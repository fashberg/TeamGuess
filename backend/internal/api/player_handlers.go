package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

const defaultProfileURL = "https://myaccount.microsoft.com/"

type meUser struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName"`
	GivenName   *string   `json:"givenName"`
	Surname     *string   `json:"surname"`
	JobTitle    *string   `json:"jobTitle"`
	Department  *string   `json:"department"`  // primary department
	Departments []string  `json:"departments"` // all departments, primary first
	Manager     *string   `json:"manager"`
	Photo       *string   `json:"photo"`
	Role        string    `json:"role"`
	UserOptOut  bool      `json:"userOptOut"`
	AdminOptOut bool      `json:"adminOptOut"`
	Location    *string   `json:"location"`
	HireDate    *string   `json:"since"`
	Newbie      bool      `json:"newbie"`
	Code        string    `json:"code,omitempty"`  // short code (only if enabled for the tenant)
	Guest       bool      `json:"guest,omitempty"` // anonymous demo guest (no email/profile/photo)
}

// shortCodeFor: short code from the UPN – only if the tenant has enabled short codes, otherwise "" (not sent).
func shortCodeFor(t store.Tenant, upn *string) string {
	if !t.Settings.Shortcodes {
		return ""
	}
	return game.ShortCode(upn)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if p.Visitor != nil { // visiting super admin without an account in this tenant (enter.go)
		s.visitorMe(w, r, p, t)
		return
	}
	var u store.User
	var stats store.PlayerStats
	var settings store.UserSettings
	var answeredToday int
	var gate game.GateState
	var daily game.DailyUsage
	teamFull := false
	people := 0
	var familyInfo map[string]any // family edition only (nil = company)
	familyComplete := false
	var kids game.KidsState
	var kidsChange game.KidsChange
	reportMessages, questionMessages := 0, 0
	questionsAboutMe := 0 // family: open questions others asked about me (game/about_other.go)
	chatUnread := 0
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if u, err = store.GetUser(r.Context(), tx, p.UserID); err != nil {
			return err
		}
		// kids mode (family): score mode of the effective flag, 14 rule (merge) – before the stats are read
		if kids, kidsChange, err = game.SyncKids(r.Context(), tx, t, p.UserID, false); err != nil {
			return err
		}
		if stats, err = store.GetStats(r.Context(), tx, p.UserID); err != nil {
			return err
		}
		if settings, err = store.GetSettings(r.Context(), tx, p.UserID, t.ID); err != nil {
			return err
		}
		now := time.Now().In(t.Location())
		answeredToday, err = store.CountAnsweredSince(r.Context(), tx, p.UserID,
			time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, t.Location()))
		if err != nil {
			return err
		}
		if gate, err = s.Engine.QuestionGate(r.Context(), tx, p.UserID, game.LevelFromXP(stats.XP).Level); err != nil {
			return err
		}
		if daily, err = s.Engine.DailyUsage(r.Context(), tx, t, p.UserID); err != nil {
			return err
		}
		if people, err = s.Engine.PeopleCount(r.Context(), tx, t.ID); err != nil {
			return err
		}
		if reportMessages, err = store.CountPlayerUnreadThreads(r.Context(), tx, p.UserID); err != nil {
			return err
		}
		if questionMessages, err = store.CountCreatorUnreadThreads(r.Context(), tx, p.UserID); err != nil {
			return err
		}
		if u.Role == store.RoleEmployee { // "team is full" notice instead of "not enabled yet"
			if teamFull, err = plans.PlayersFull(r.Context(), tx, t); err != nil {
				return err
			}
		}
		if t.IsFamily() { // family edition: own person, to-do count, profile completeness
			fc, err := s.loadFamCtx(r.Context(), tx, t, p.UserID, p.Role, false)
			if err != nil {
				return err
			}
			familyInfo = s.familyMe(r.Context(), tx, fc)
			if questionsAboutMe, err = store.CountOpenQuestionsAboutUser(r.Context(), tx, p.UserID); err != nil {
				return err
			}
			if !kids.Eligible && !kids.Active { // chat (chat.go); under 14 only from the duel result screen
				if chatUnread, err = s.chatUnreadTotal(r.Context(), tx, t, p.UserID); err != nil {
					return err
				}
			}
			familyComplete = fc.me != nil && fc.me.GivenName != "" && fc.me.Surname != "" &&
				fc.me.Gender != "" && fc.me.Gender != family.GenderNeutral && fc.me.Birth != nil
			settings.KidsMode = kids.Active
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.AfterKidsChange(r.Context(), t, p.UserID, kidsChange)
	streak, bonus, claimed := game.DailyBonusOffer(stats.LastPlayedDate, time.Now().In(t.Location()), stats.StreakDays, stats.DailyBonusDate)
	if !u.AccountEnabled {
		s.Sessions.Destroy(r.Context(), w, r)
		writeErr(w, http.StatusUnauthorized, "account_disabled")
		return
	}
	realRole := p.Role
	if p.RealRole != "" {
		realRole = p.RealRole
	}
	if u.Role != realRole && !p.SuperAdmin { // role was changed → update session (the real role; admin mode is applied per request)
		np := p // keeps an impersonation
		np.Role = u.Role
		s.Sessions.Update(r.Context(), r, np)
	}
	baseRole := u.Role
	if p.SuperAdmin { // elevated session (elevation.go)
		baseRole = store.RoleSuperAdmin
	}
	effRole := baseRole // staff without admin mode are players
	if store.IsStaffRole(baseRole) && !p.Elevated {
		effRole = store.RolePlayer
	}
	profileURL := t.Settings.ProfileEditURL
	if profileURL == "" && !t.Settings.IsManual() { // Microsoft profile only with SSO; manual: edit in TeamGuess
		profileURL = defaultProfileURL
	}
	email := u.Email
	if u.Guest {
		email = "" // synthetic placeholder, never shown
	}
	out := map[string]any{
		"user": meUser{ID: u.ID, Email: email, DisplayName: u.DisplayName, GivenName: u.GivenName, Surname: u.Surname,
			JobTitle: u.JobTitle, Department: u.DepartmentName, Departments: orEmpty(u.Departments), Manager: u.ManagerName, Photo: u.PhotoKey, Role: effRole,
			UserOptOut: u.UserOptOut, AdminOptOut: u.AdminOptOut, Location: u.Location, HireDate: monthOf(u.HireDate), Newbie: game.IsNewbie(u.HireDate, time.Now()),
			Code: shortCodeFor(t, u.CodeSource()), Guest: u.Guest},
		"tenant": map[string]any{"id": t.ID, "name": t.Name, "slug": t.Slug, "skin": s.skinFor(r.Context(), t), "brand": brandOf(t), "status": t.Status,
			"demo": t.Settings.Demo, "edition": editionOf(t), "questionLanguages": questionLanguagesOf(t),
			"familyVisibility": familyVisibilityJSON(t, nil, false)}, // {enabled, default, max} or null
		"family":          familyInfo,                      // family edition: {personId, todos, canContribute}; null for company tenants
		"security":        s.meSecurity(r.Context(), t, p), // manual sign-in: {level, sessionExpiresAt}; null otherwise (login_levels.go)
		"impersonation":   impersonationView(p),            // admin acting as this person: {name, photo}; null otherwise
		"visitor":         false,                           // visiting super admin without own account (enter.go)
		"adminConsoleUrl": s.adminConsoleURL(p),            // super admins in subdomain mode: back to the platform console
		"canImpersonate":  impersonatableRoles(p),          // target roles for the impersonate button (impersonate.go)
		"adminMode":       map[string]any{"available": store.IsStaffRole(baseRole), "on": p.Elevated && store.IsStaffRole(baseRole)},
		"mcpAvailable":    s.mcpAvailable(r, t, p, u), // AI assistant (MCP) connectable: family accounts, company staff (oauth.go)
		"profileEditUrl":  profileURL,
		"stats":           stats,
		"level":           game.LevelFromXP(stats.XP),
		"settings":        settings,
		"skins":           s.skinsFor(r.Context(), t, settings.Skin), // skin picker: allowed, tenantDefault, effective
		"online":          s.Hub.Online(t.ID),
		"questionGate":    gate,
		"questionsToday":  daily, // limit 0 = no limit; resetAt once reached
		"daily": map[string]any{"streak": streak, "bonus": bonus, "claimed": claimed, "answeredToday": answeredToday,
			"needed": game.DailyBonusQuestions, "tomorrowBonus": game.DailyBonus(streak + 1)}, // bonus tomorrow if played today
		"ai": s.Engine.GetAIQuota(r.Context(), t, p.UserID),
		// demo tenants: {uploadMaxBytes, sessionEndsAt (guests)}; null otherwise (demo_guard.go)
		"demoLimits": demoLimitsOf(t, p),
		// employees only: the plan's player limit is reached – unlocking is blocked until an admin frees a seat
		"teamFull": teamFull,
		// team still being set up (< MinPeopleToPlay people): playing is blocked until colleagues are invited
		"teamSetup": map[string]any{"people": people, "need": game.MinPeopleToPlay, "blocked": people < game.MinPeopleToPlay,
			"boostPlayers": game.ReferralBoostPlayers},
		// Manual tenants: maintain profile yourself (required fields → complete after login), upload photo
		"authMode":        authModeOf(t),
		"profileEditable": profileEditable(t),
		"profileComplete": profileComplete(t, u, familyComplete), // guests have no profile to complete
		"photoUpload":     photoUploadAllowed(t),
		// Learning trainer: does the tenant allow it? (the person's toggle is in settings.learnTrainer)
		"learnTrainer": map[string]bool{"tenant": t.Settings.LearnTrainerEnabled(),
			"active": game.TrainerActive(t, settings.LearnTrainer)},
		// own question reports with unread staff messages (GET /api/me/report-messages)
		"reportMessages": reportMessages,
		// own questions with unread moderation messages (GET /api/me/question-messages)
		"questionMessages": questionMessages,
		// family: live questions others asked about me still waiting for my decision (GET /api/me/questions-about-me)
		"questionsAboutMe": questionsAboutMe,
	}
	if t.IsFamily() { // kids mode (game/kids.go): switch, may be switched on (under 14), effective
		out["kidsMode"] = kids
		out["chatUnread"] = chatUnread // unread chat messages (Chat nav badge; company tenants: no chat menu)
	}
	// chat menu (chat.go): family tenants, not for players under 14 (game.IsUnder14 – they chat only right after a
	// duel); company tenants: false, chats only at the end of a duel
	out["chatAvailable"] = t.IsFamily() && !kids.Eligible && !kids.Active
	writeJSON(w, 200, out)
}

// editionOf: tenant edition ("company" for rows created before the edition column existed).
func editionOf(t store.Tenant) string {
	if t.Edition == "" {
		return store.EditionCompany
	}
	return t.Edition
}

// profileComplete: company = required user fields; family = linked person with given name, surname,
// gender and birth date. Guests never have to complete a profile.
func profileComplete(t store.Tenant, u store.User, familyComplete bool) bool {
	if u.Guest {
		return true
	}
	if t.IsFamily() {
		return familyComplete
	}
	return u.ProfileComplete()
}

// myKnowledge: learning progress (learning trainer) – numbers only, no names.
func (s *Server) myKnowledge(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	sum, err := s.Engine.KnowledgeSummary(r.Context(), t, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, sum)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var st store.UserSettings
	var kids game.KidsState
	var ch game.KidsChange
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if st, e = store.GetSettings(r.Context(), tx, p.UserID, t.ID); e != nil {
			return e
		}
		kids, ch, e = game.SyncKids(r.Context(), tx, t, p.UserID, false)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.AfterKidsChange(r.Context(), t, p.UserID, ch)
	writeJSON(w, 200, settingsJSON(t, st, kids))
}

// settingsJSON: the user settings plus the family visibility filter ({enabled, default, max, radius} or null) and,
// in family tenants, the kids mode ({enabled, eligible, active}). kidsMode is the effective flag (the switch shows
// off once the player turned 14, although the stored switch may still be on).
func settingsJSON(t store.Tenant, st store.UserSettings, kids game.KidsState) any {
	st.KidsMode = kids.Active
	var km *game.KidsState
	if t.IsFamily() {
		km = &kids
	}
	return struct {
		store.UserSettings
		FamilyVisibility map[string]any  `json:"familyVisibility"`
		Kids             *game.KidsState `json:"kids,omitempty"`
	}{st, familyVisibilityJSON(t, st.FamilyRadius, true), km}
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		Locale        string  `json:"locale"`
		Theme         string  `json:"theme"`
		Notifications bool    `json:"notifications"`
		Audio         string  `json:"audio"`
		UserOptOut    *bool   `json:"userOptOut"`
		LearnTrainer  *bool   `json:"learnTrainer"`  // nil = unchanged
		Skin          *string `json:"skin"`          // nil = unchanged, "" = tenant default
		FamilyRadius  *int    `json:"familyRadius"`  // family visibility radius: nil = unchanged, 0 = tenant default, 5..10
		KidsMode      *bool   `json:"kidsMode"`      // kids mode (family, under 14): nil = unchanged
		ForfeitPoints bool    `json:"forfeitPoints"` // confirms switching kids mode off (the kids score stops counting)
		ChatPush      *bool   `json:"chatPush"`      // chat Web Push on/off: nil = unchanged
		ChatMail      *bool   `json:"chatMail"`      // daily email about unread chat messages: nil = unchanged
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if in.Audio == "" {
		in.Audio = "all"
	}
	if !oneOf(in.Locale, "auto", "de", "en") || !oneOf(in.Theme, "system", "light", "dark") || !oneOf(in.Audio, "all", "sfx", "off") ||
		(in.FamilyRadius != nil && *in.FamilyRadius != 0 && (*in.FamilyRadius < store.FamilyRadiusMin || *in.FamilyRadius > family.MaxVisibilityRadius)) {
		writeErr(w, 400, "invalid_value")
		return
	}
	allowedSkins := s.skinsFor(r.Context(), t, "").Allowed
	skinRejected := false
	st := store.UserSettings{UserID: p.UserID, TenantID: t.ID, Locale: in.Locale, Theme: in.Theme,
		Notifications: in.Notifications, Audio: in.Audio}
	purged := false
	kidsRejected := false
	var forfeitNeeded *int64 // kids mode off without confirmation: the kids score the UI warns about
	var switchedOff *int64   // kids mode switched off by hand (confirmed): the kids score (kept, no longer counted)
	var kids game.KidsState
	var kidsChange game.KidsChange
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		// kids mode: apply the 14 rule / stale score mode first, then decide on the requested switch
		var err error
		if kids, kidsChange, err = game.SyncKids(r.Context(), tx, t, p.UserID, false); err != nil {
			return err
		}
		cur, err := store.GetSettings(r.Context(), tx, p.UserID, t.ID)
		if err != nil {
			return err
		}
		st.LearnTrainer, st.Skin, st.FamilyRadius, st.KidsMode = cur.LearnTrainer, cur.Skin, cur.FamilyRadius, cur.KidsMode
		st.ChatPush, st.ChatMail = cur.ChatPush, cur.ChatMail
		if in.ChatPush != nil {
			st.ChatPush = *in.ChatPush
		}
		if in.ChatMail != nil {
			st.ChatMail = *in.ChatMail
		}
		if in.FamilyRadius != nil && t.IsFamily() { // the effective radius is clamped to the tenant max (Tenant.FamilyRadius)
			if r := *in.FamilyRadius; r == 0 {
				st.FamilyRadius = nil
			} else {
				st.FamilyRadius = &r
			}
		}
		// the client sends the full settings object: an unchanged kidsMode (vs. the stored switch) is a no-op
		if in.KidsMode != nil && *in.KidsMode != cur.KidsMode {
			switch {
			case *in.KidsMode && !kids.Eligible: // family tenants only, linked person under 14 by the birth date
				kidsRejected = true
				return nil
			case *in.KidsMode:
				st.KidsMode = true
			case kids.Active: // switching it off by hand: the kids score stops counting – needs a confirmation
				sc, err := store.GetKidsScores(r.Context(), tx, p.UserID)
				if err != nil {
					return err
				}
				if !in.ForfeitPoints {
					forfeitNeeded = &sc.Kids
					return nil
				}
				switchedOff, st.KidsMode = &sc.Kids, false
			default:
				st.KidsMode = false
			}
		}
		// a new skin must be allowed by the tenant; resending the stored one is fine (the tenant may have
		// restricted skins since – the effective skin then falls back to the tenant default anyway)
		if in.Skin != nil && *in.Skin != cur.Skin {
			if *in.Skin != "" && !slices.Contains(allowedSkins, *in.Skin) {
				skinRejected = true
				return nil
			}
			st.Skin = *in.Skin
		}
		if in.LearnTrainer != nil {
			st.LearnTrainer = *in.LearnTrainer
		}
		if err := store.SaveSettings(r.Context(), tx, st); err != nil {
			return err
		}
		if st.KidsMode != cur.KidsMode { // the score that counts follows the new effective flag
			var ch game.KidsChange
			if kids, ch, err = game.SyncKids(r.Context(), tx, t, p.UserID, false); err != nil {
				return err
			}
			kidsChange = kidsChange.Or(ch)
		}
		// Learning trainer turned off → delete learning progress (privacy; the UI asks first)
		if cur.LearnTrainer && !st.LearnTrainer {
			if _, err := store.DeleteKnowledge(r.Context(), tx, p.UserID); err != nil {
				return err
			}
		}
		if in.UserOptOut != nil {
			if !*in.UserOptOut { // opting back in takes a player seat again (plan limit)
				u, err := store.GetUser(r.Context(), tx, p.UserID)
				if err != nil {
					return err
				}
				after := u
				after.UserOptOut = false
				if err := plans.CheckUserChange(r.Context(), tx, t, u, after); err != nil {
					return err
				}
			}
			if err := store.SetUserOptOut(r.Context(), tx, p.UserID, *in.UserOptOut); err != nil {
				return err
			}
			familyOptOut(r.Context(), tx, t, p.UserID, *in.UserOptOut) // family: person excluded from questions
			// Opt-out: no longer appear in any question (own questions disabled) and delete all game data
			if *in.UserOptOut {
				purged = true
				if _, err := store.PurgeGameData(r.Context(), tx, p.UserID); err != nil {
					return err
				}
			} else if _, err := store.RestoreOptOutQuestions(r.Context(), tx, p.UserID); err != nil {
				return err // opt-in: own questions active again
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.AfterKidsChange(r.Context(), t, p.UserID, kidsChange)
	if skinRejected {
		writeErr(w, 400, "skin_not_allowed")
		return
	}
	if kidsRejected {
		writeErr(w, 400, "kids_mode_unavailable")
		return
	}
	if forfeitNeeded != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "kids_mode_forfeit_required", "points": *forfeitNeeded})
		return
	}
	if switchedOff != nil {
		slog.InfoContext(r.Context(), "audit: kids mode switched off", "tenant", t.ID, "user", p.UserID, "points", *switchedOff)
	} else if in.KidsMode != nil && kidsChange.ModeChanged {
		slog.InfoContext(r.Context(), "kids mode changed", "tenant", t.ID, "user", p.UserID, "on", st.KidsMode)
	}
	s.Engine.InvalidateTrainer(p.UserID)
	if in.UserOptOut != nil {
		// opting out deletes the person's game data (privacy) → kept long
		slog.InfoContext(r.Context(), "audit: user opt-out changed", "tenant", t.ID, "user", p.UserID, "optOut", *in.UserOptOut,
			"purged", purged, "critical", purged)
	}
	if purged {
		s.Engine.AfterPurge(r.Context(), t.ID, p.UserID)
	}
	if in.UserOptOut != nil {
		s.Engine.InvalidateDirectory(t.ID)
	}
	writeJSON(w, 200, settingsJSON(t, st, kids))
}

func oneOf(v string, opts ...string) bool {
	for _, o := range opts {
		if v == o {
			return true
		}
	}
	return false
}

// media streams photos/images from the object storage – only within the caller's own tenant.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	key := chi.URLParam(r, "*")
	if strings.Contains(key, "..") || (!strings.HasPrefix(key, p.TenantID.String()+"/") && !p.IsSuperAdmin()) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	// originals/crop sidecars only via the authorized photo endpoints (photo_crop.go): they may show more than the crop;
	// chat photos only member-checked via /api/chat/media/{messageId} (chat.go)
	if storage.IsPhotoSidecar(key) || strings.Contains(key, "/chat/") || !s.photoAllowed(r, p, key) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.streamMedia(w, r, key, "private, max-age=86400")
}

// questionMedia: image of a served question via a handle (game.MediaHandle) – only for the person the
// question belongs to, while it is open or shortly after answering. The real key doesn't reveal who is being sought.
func (s *Server) questionMedia(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	n, nerr := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || nerr != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	key, err := s.Engine.InstanceMedia(r.Context(), tenantFrom(r.Context()), p.UserID, id, n)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found")
		} else {
			s.fail(w, r, err)
		}
		return
	}
	s.streamMedia(w, r, key, "private, max-age=600")
}

func (s *Server) streamMedia(w http.ResponseWriter, r *http.Request, key, cache string) {
	rc, size, ct, err := s.Storage.Get(r.Context(), key)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	defer rc.Close()
	if ct == "" {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", itoa(size))
	w.Header().Set("Cache-Control", cache)
	_, _ = io.Copy(w, rc)
}

// photoAllowed: profile photos ("<tenant>/photos/<user-id>[-v].jpg") of disabled or opted-out accounts are
// visible only to the person themselves and admins. Result cached for 60 s (media requests are numerous).
func (s *Server) photoAllowed(r *http.Request, p auth.Principal, key string) bool {
	rest, ok := strings.CutPrefix(key, p.TenantID.String()+"/photos/")
	if !ok || p.IsTenantAdmin() {
		return true // not a profile photo of the caller's tenant, or admin
	}
	if len(rest) < 36 {
		return false
	}
	owner, err := uuid.Parse(rest[:36])
	if err != nil {
		return false
	}
	if owner == p.UserID {
		return true
	}
	s.userMu.Lock()
	e, hit := s.photoCache[owner]
	s.userMu.Unlock()
	if hit && time.Since(e.loaded) < time.Minute {
		return e.visible
	}
	var visible bool
	if err := s.DB.InTenant(r.Context(), p.TenantID, func(tx pgx.Tx) error {
		var e error
		visible, e = store.PhotoVisible(r.Context(), tx, owner)
		return e
	}); err != nil {
		return false
	}
	s.userMu.Lock()
	if s.photoCache == nil {
		s.photoCache = map[uuid.UUID]photoEntry{}
	}
	s.photoCache[owner] = photoEntry{visible: visible, loaded: time.Now()}
	s.userMu.Unlock()
	return visible
}

type photoEntry struct {
	visible bool
	loaded  time.Time
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// monthOf formats a date as "2019-03" (profile card: with the company since).
func monthOf(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := t.Format("2006-01")
	return &v
}

// upload accepts a question image (max. 8 MB), scales it and strips EXIF data.
// Super admins can upload for another tenant via ?tenant=<id> (e.g. the image of a company question).
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := adminTenantID(r)
	if !ok {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "file_missing")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		writeErr(w, 400, "file_too_large")
		return
	}
	img, err := storage.NormalizeImage(data, 1200)
	if errors.Is(err, storage.ErrImageTooLarge) {
		writeErr(w, 400, "image_too_large")
		return
	}
	if err != nil {
		writeErr(w, 400, "invalid_image")
		return
	}
	// optional (image editor): the unedited original and the editor state, for editing again later
	var orig, edit []byte
	if of, _, err := r.FormFile("original"); err == nil {
		raw, err := io.ReadAll(of)
		of.Close()
		if err != nil {
			writeErr(w, 400, "file_too_large")
			return
		}
		if orig, err = storage.NormalizeImage(raw, 2000); err != nil {
			writeErr(w, 400, "invalid_image")
			return
		}
		if e := r.FormValue("edit"); e != "" {
			if len(e) > 8<<10 || !json.Valid([]byte(e)) {
				writeErr(w, 400, "bad_edit")
				return
			}
			edit = []byte(e)
		}
	}
	key := storage.UploadKey(tenantID)
	if err := s.Storage.Put(r.Context(), key, img, "image/jpeg"); err != nil {
		s.fail(w, r, err)
		return
	}
	if orig != nil {
		if err := s.Storage.Put(r.Context(), storage.UploadOriginalKey(key), orig, "image/jpeg"); err != nil {
			s.fail(w, r, err)
			return
		}
		if edit != nil {
			if err := s.Storage.Put(r.Context(), storage.UploadEditKey(key), edit, "application/json"); err != nil {
				s.fail(w, r, err)
				return
			}
		}
	}
	writeJSON(w, 200, map[string]string{"key": key})
}

// uploadSidecarKey: the question image of ?key= (own tenant, or ?tenant= for super admins) – "" = refused (responded).
func uploadSidecarKey(w http.ResponseWriter, r *http.Request) string {
	tenantID, ok := adminTenantID(r)
	key := r.URL.Query().Get("key")
	if !ok || strings.Contains(key, "..") || !strings.HasPrefix(key, storage.UploadPrefix(tenantID)) || storage.UploadBaseKey(key) != key {
		writeErr(w, http.StatusForbidden, "forbidden")
		return ""
	}
	return key
}

// uploadSource: GET /api/uploads/source?key= → {original: bool, edit: <editor state> | null} – whether the image
// editor can start again from the unedited original.
func (s *Server) uploadSource(w http.ResponseWriter, r *http.Request) {
	key := uploadSidecarKey(w, r)
	if key == "" {
		return
	}
	out := map[string]any{"original": false, "edit": nil}
	if rc, _, _, err := s.Storage.Get(r.Context(), storage.UploadOriginalKey(key)); err == nil {
		rc.Close()
		out["original"] = true
		if ec, _, _, err := s.Storage.Get(r.Context(), storage.UploadEditKey(key)); err == nil {
			raw, err := io.ReadAll(io.LimitReader(ec, 8<<10))
			ec.Close()
			if err == nil && json.Valid(raw) {
				out["edit"] = json.RawMessage(raw)
			}
		}
	}
	writeJSON(w, 200, out)
}

// uploadOriginal: GET /api/uploads/original?key= → the unedited original of an edited question image (404 none).
func (s *Server) uploadOriginal(w http.ResponseWriter, r *http.Request) {
	key := uploadSidecarKey(w, r)
	if key == "" {
		return
	}
	rc, _, _, err := s.Storage.Get(r.Context(), storage.UploadOriginalKey(key))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, rc)
}

// ---- Game ----

// Game rate limits per person: at most 40 new questions per minute and at most one every 1.2 s
// (bots/scripts); on 429 too_fast the app waits briefly and retries.
const (
	nextPerMinute = 40
	nextMinGap    = 1200 * time.Millisecond
)

// nextTooFast checks the game rate limits; returns the recommended wait time (0 = allowed).
func (s *Server) nextTooFast(r *http.Request) time.Duration {
	if s.loadtestAuth(r) { // load test: clients "click like crazy"
		return 0
	}
	ctx, uid := r.Context(), principal(r).UserID.String()
	ok, err := s.RDB.SetNX(ctx, "gn:gap:"+uid, 1, nextMinGap).Result()
	if err == nil && !ok {
		wait, _ := s.RDB.PTTL(ctx, "gn:gap:"+uid).Result()
		return max(wait, 100*time.Millisecond)
	}
	if s.limit(ctx, "gn:min:"+uid, nextPerMinute, time.Minute) {
		wait, _ := s.RDB.PTTL(ctx, "gn:min:"+uid).Result()
		return max(wait, time.Second)
	}
	return 0
}

func (s *Server) gameNext(w http.ResponseWriter, r *http.Request) {
	if wait := s.nextTooFast(r); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too_fast", "retryAfterMs": wait.Milliseconds()})
		return
	}
	t := tenantFrom(r.Context())
	q, err := s.Engine.Next(r.Context(), t, principal(r).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, localizeQuestion(t, q))
}

// gameShown: the client has displayed the question and images – the clock starts here (idempotent).
func (s *Server) gameShown(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID uuid.UUID `json:"id"`
	}
	if err := decode(r, &in); err != nil || in.ID == uuid.Nil {
		writeErr(w, 400, "bad_request")
		return
	}
	set, err := s.Engine.Shown(r.Context(), tenantFrom(r.Context()), principal(r).UserID, in.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"set": set})
}

func (s *Server) gameAnswer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID              uuid.UUID `json:"id"`
		Choice          int       `json:"choice"`
		ClientElapsedMs *int      `json:"clientElapsedMs"` // display → click (performance.now())
		RTTMs           *int      `json:"rttMs"`           // round-trip time of the /game/shown request
	}
	if err := decode(r, &in); err != nil || in.Choice < -1 || in.Choice > 3 { // -1 = time expired
		writeErr(w, 400, "bad_request")
		return
	}
	t := tenantFrom(r.Context())
	res, err := s.Engine.AnswerWith(r.Context(), t, principal(r).UserID, in.ID, &in.Choice,
		game.AnswerOpts{ClientElapsedMs: in.ClientElapsedMs, RTTMs: in.RTTMs})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, localizeResult(t, res))
}

// gameInstance: result of an already answered own question (repeated answer → 409 already_answered).
func (s *Server) gameInstance(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	t := tenantFrom(r.Context())
	res, err := s.Engine.InstanceResult(r.Context(), t, principal(r).UserID, id)
	if errors.Is(err, game.ErrNotAnswered) {
		writeErr(w, http.StatusNotFound, "not_answered")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, localizeResult(t, res))
}

func (s *Server) gameSkip(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID uuid.UUID `json:"id"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	t := tenantFrom(r.Context())
	res, err := s.Engine.Answer(r.Context(), t, principal(r).UserID, in.ID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, localizeResult(t, res))
}

func (s *Server) qotd(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	st, err := s.Engine.QotD(r.Context(), t, principal(r).UserID, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, localizeQotD(t, st))
}

func (s *Server) qotdStart(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	st, err := s.Engine.QotD(r.Context(), t, principal(r).UserID, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if st.Played {
		writeErr(w, http.StatusConflict, "qotd_played")
		return
	}
	if st.Question == nil {
		writeErr(w, http.StatusNotFound, "qotd_unavailable")
		return
	}
	writeJSON(w, 200, localizeQotD(t, st))
}

func (s *Server) leaderboard(w http.ResponseWriter, r *http.Request) {
	period := leaderboard.NormalizePeriod(r.URL.Query().Get("period"))
	t, me := tenantFrom(r.Context()), principal(r).UserID
	// family visibility filter: only the people the viewer sees, ranks recomputed among them (nil = everyone)
	keep, err := s.Engine.UserFilter(r.Context(), t, me)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Board.TopFiltered(r.Context(), t, period, 50, me, keep)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kids, err := s.Engine.KidsSetOf(r.Context(), t) // kids mode: teddy next to the name
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range res.Rows {
		if res.Rows[i].PhotoKey != nil {
			res.Rows[i].Photo = *res.Rows[i].PhotoKey
		}
		res.Rows[i].Kids = kids[res.Rows[i].UserID]
	}
	if res.Me != nil {
		if res.Me.PhotoKey != nil {
			res.Me.Photo = *res.Me.PhotoKey
		}
		res.Me.Kids = kids[res.Me.UserID]
	}
	writeJSON(w, 200, res)
}

// duelLeaderboard: GET /api/leaderboard/duels?period=week|month|all – the "1:1" board: players by won duels (then
// fewer played) among the finished duels since the period start; family visibility filter like the player board.
// Top 50 plus the viewer's own row (me) when outside.
func (s *Server) duelLeaderboard(w http.ResponseWriter, r *http.Request) {
	t, me := tenantFrom(r.Context()), principal(r).UserID
	since := leaderboard.Since(leaderboard.NormalizePeriod(r.URL.Query().Get("period")), time.Now(), t.Location())
	keep, err := s.Engine.UserFilter(r.Context(), t, me)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var all []store.DuelBoardRow
	var kids map[uuid.UUID]bool
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if all, e = store.DuelLeaderboard(r.Context(), tx, since); e != nil {
			return e
		}
		kids, e = s.Engine.KidsSet(r.Context(), tx, t)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	rows := make([]store.DuelBoardRow, 0, len(all))
	var mine *store.DuelBoardRow
	for _, row := range all {
		if keep != nil && row.UserID != me && !keep(row.UserID) {
			continue
		}
		row.Rank = len(rows) + 1
		if n := len(rows); n > 0 && rows[n-1].Wins == row.Wins && rows[n-1].Played == row.Played {
			row.Rank = rows[n-1].Rank // same record → same place
		}
		if row.PhotoKey != nil {
			row.Photo = *row.PhotoKey
		}
		row.Kids = kids[row.UserID]
		rows = append(rows, row)
		if row.UserID == me {
			m := row
			mine = &m
		}
	}
	if len(rows) > 50 {
		rows = rows[:50]
	}
	writeJSON(w, 200, map[string]any{"rows": rows, "me": mine})
}

// deptLeaderboard: GET /api/leaderboard/departments?period=week|month|all&by=… – group ranking over the points
// earned in the period (default all time). Company: by=department (default) | location; family: by=residence
// (default) | surname of the linked person | family (household of the linked person, family.Graph.HouseholdOf:
// department = household surname, key = household id).
func (s *Server) deptLeaderboard(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	since := leaderboard.Since(leaderboard.NormalizePeriod(r.URL.Query().Get("period")), time.Now(), t.Location())
	by := r.URL.Query().Get("by")
	var rows []store.DeptRow
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if t.IsFamily() { // family: by residence (default), surname or household instead of departments
			if by != "surname" && by != "family" {
				by = "residence"
			}
			// family visibility filter: only players whose person the viewer sees count
			view, e := s.Engine.PersonFilter(r.Context(), tx, t, principal(r).UserID)
			if e != nil {
				return e
			}
			var persons []uuid.UUID
			if view != nil {
				persons = append([]uuid.UUID{}, view.IDs()...)
			}
			if by == "family" { // grouped on the kinship graph
				dir, e := s.Engine.Directory(r.Context(), tx, t.ID)
				if e != nil {
					return e
				}
				pts, e := store.FamilyPersonPoints(r.Context(), tx, since, persons)
				if e != nil {
					return e
				}
				var sees func(uuid.UUID) bool
				if view != nil {
					sees = view.Sees
				}
				rows = store.HouseholdLeaderboard(dir.Family(), pts, sees)
				return nil
			}
			rows, e = store.FamilyGroupLeaderboardFor(r.Context(), tx, since, by, game.MinorAgeQuestions, persons)
			return e
		}
		if by == "location" {
			rows, e = store.LocationLeaderboard(r.Context(), tx, since)
			return e
		}
		rows, e = store.DepartmentLeaderboard(r.Context(), tx, since)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"rows": rows})
}

// ---- Own questions ----

type myQuestion struct {
	store.Question
	Accuracy    float64          `json:"accuracy"`
	SkipRate    float64          `json:"skipRate"`
	Image       string           `json:"image,omitempty"`
	SuggestedBy *store.Suggester `json:"suggestedBy,omitempty"` // company question suggestion (admin moderation)
	// admin views: moderation thread with the creator (question_messages); omitted when there is none
	Thread *store.ThreadSummary `json:"thread,omitempty"`
	// admin views: the question repeats an automatic question type (game.QuestionOverlaps)
	AutoOverlap *game.AutoOverlap `json:"autoOverlap,omitempty"`
	// family "about someone else": the subject person (= correct answer)
	Subject *questionSubject `json:"subject,omitempty"`
}

func (s *Server) myQuestions(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var list []store.Question
	var subjects map[uuid.UUID]*questionSubject
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if list, e = store.ListQuestionsByCreator(r.Context(), tx, p.UserID); e != nil {
			return e
		}
		subjects, e = s.subjectsOf(r.Context(), tx, t, p.UserID, list)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]myQuestion, 0, len(list))
	for _, q := range list {
		st := game.QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
		m := myQuestion{Question: q, Accuracy: st.Accuracy(), SkipRate: st.SkipRate(), Subject: subjects[q.ID]}
		if q.ImageKey != nil {
			m.Image = *q.ImageKey
		}
		out = append(out, m)
	}
	// family: also the questions others asked about me (same items as GET /api/me/questions-about-me)
	aboutMe, err := s.Engine.QuestionsAboutMe(r.Context(), t, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"questions": out, "aboutMe": aboutMe})
}

func (s *Server) eligibility(w http.ResponseWriter, r *http.Request) {
	el, err := s.Engine.Eligibility(r.Context(), tenantFrom(r.Context()).ID, principal(r).UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, el)
}

func (s *Server) createQuestion(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	var in game.CreateInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	id, err := s.Engine.CreateQuestion(r.Context(), t.ID, principal(r).UserID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: t.ID, QuestionID: id},
		"mod:"+id.String(), time.Time{})
	writeJSON(w, 201, map[string]any{"id": id, "status": "pending"})
}

// questionOverlap: preflight of the question editor – does the text duplicate an automatic question type?
// {"overlap": null} or the structured notice (hard = refused on submit, else a warning to confirm).
func (s *Server) questionOverlap(w http.ResponseWriter, r *http.Request) {
	var in game.CreateInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if utf8.RuneCountInString(in.Text) > 300 {
		writeErr(w, 400, "text_length")
		return
	}
	ov, err := s.Engine.CheckAutoOverlap(r.Context(), tenantFrom(r.Context()).ID, principal(r).UserID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"overlap": ov})
}

// translatePreview: live translation in the question editor (translation only, hardened against prompt injection).
func (s *Server) translatePreview(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if t.Settings.QuestionLang() != "" { // single question language: no translations (and no AI call)
		writeErr(w, http.StatusConflict, "translation_disabled")
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(in.Text)); n == 0 || n > ai.MaxTranslateInput {
		writeErr(w, 400, "text_length")
		return
	}
	key := "tr:" + p.UserID.String() + ":" + time.Now().Format("2006010215")
	if n, _ := s.RDB.Incr(r.Context(), key).Result(); n == 1 {
		s.RDB.Expire(r.Context(), key, time.Hour)
	} else if n > 60 {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	settings := s.Engine.AISettings(r.Context(), t)
	if !settings.Enabled {
		writeErr(w, http.StatusServiceUnavailable, "ai_disabled")
		return
	}
	provider, err := s.Engine.Provider(settings.Fast()) // live preview: fast model (if configured)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "ai_unavailable")
		return
	}
	refund, err := s.Engine.ChargeAI(r.Context(), t, settings, p.UserID)
	var qe game.AIQuotaError
	if errors.As(err, &qe) && qe.Pool { // demo tenant: shared pool used up, no reset
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_pool_exhausted", "limit": qe.Limit})
		return
	}
	if errors.As(err, &qe) && qe.Monthly { // tenant's monthly plan quota used up (resets on the 1st)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_quota", "reason": "monthly", "limit": qe.Limit, "resetAt": qe.ResetAt})
		return
	}
	if errors.As(err, &qe) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_quota", "limit": qe.Limit, "resetAt": qe.ResetAt})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := ai.Translate(ctx, provider, in.Text, settings.Hints)
	if err != nil {
		refund() // failed calls don't count
		slog.WarnContext(r.Context(), "translate preview", "err", err)
		writeErr(w, http.StatusBadGateway, "translate_failed")
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) getOwnQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	q, opts, err := s.Engine.GetOwnQuestion(r.Context(), tenantFrom(r.Context()).ID, principal(r).UserID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	resp := map[string]any{"question": q, "options": opts}
	if q.ImageKey != nil {
		resp["image"] = *q.ImageKey
	}
	if q.SubjectPersonID != nil { // about someone else: the subject (also as the question's "subject")
		t := tenantFrom(r.Context())
		var subjects map[uuid.UUID]*questionSubject
		if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			var e error
			subjects, e = s.subjectsOf(r.Context(), tx, t, principal(r).UserID, []store.Question{q})
			return e
		}); err != nil {
			s.fail(w, r, err)
			return
		}
		resp["question"] = myQuestion{Question: q, Subject: subjects[q.ID]}
		resp["subject"] = subjects[q.ID]
	}
	writeJSON(w, 200, resp)
}

func (s *Server) updateQuestion(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in game.CreateInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if err := s.Engine.UpdateQuestion(r.Context(), t.ID, principal(r).UserID, id, in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.questionEdited(r.Context(), t, principal(r).UserID, id) // moderation thread: "edited" message + staff notification
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: t.ID, QuestionID: id},
		"mod:"+id.String()+":edit:"+time.Now().Format("20060102150405.000"), time.Time{})
	writeJSON(w, 200, map[string]any{"id": id, "status": "pending"})
}

func (s *Server) deleteQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	refunded, err := s.Engine.DeleteQuestion(r.Context(), tenantFrom(r.Context()).ID, principal(r).UserID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "creditRefunded": refunded})
}

func (s *Server) directoryUsers(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if searchTooShort(r.URL.Query().Get("q")) {
		writeErr(w, 400, "query_too_short")
		return
	}
	var users []store.User
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		users, e = store.SearchDirectory(r.Context(), tx, r.URL.Query().Get("q"), p.UserID)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// family visibility filter: only logins whose person the viewer sees
	if keep, err := s.Engine.UserFilter(r.Context(), t, p.UserID); err != nil {
		s.fail(w, r, err)
		return
	} else if keep != nil {
		kept := users[:0]
		for _, u := range users {
			if keep(u.ID) {
				kept = append(kept, u)
			}
		}
		users = kept
	}
	type row struct {
		ID         uuid.UUID `json:"id"`
		Name       string    `json:"name"`
		Department *string   `json:"department"`
		Photo      *string   `json:"photo"`
	}
	out := []row{}
	for _, u := range users {
		out = append(out, row{u.ID, u.DisplayName, u.DepartmentName, u.PhotoKey})
	}
	writeJSON(w, 200, map[string]any{"users": out})
}

// directoryPersons: GET /api/directory/persons?q= – family tenants: the persons (incl. persons without login, no
// pets) the viewer sees, as answers of own questions (game/person_options.go); 403 "edition" for company tenants.
func (s *Server) directoryPersons(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return
	}
	q := r.URL.Query().Get("q")
	if searchTooShort(q) {
		writeErr(w, 400, "query_too_short")
		return
	}
	list, err := s.Engine.SearchPersons(r.Context(), t, p.UserID, q, 20)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"persons": list})
}

// directoryRandom: sample colleagues for "random" answers in the question editor's preview (family tenants:
// visible persons incl. persons without login – ids are family_persons ids, exclude takes person ids).
func (s *Server) directoryRandom(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	n := queryInt(r, "n", 3)
	if n < 1 || n > 10 {
		n = 3
	}
	exclude := []uuid.UUID{p.UserID}
	for _, id := range r.URL.Query()["exclude"] {
		if u, err := uuid.Parse(id); err == nil {
			exclude = append(exclude, u)
		}
	}
	if t.IsFamily() {
		list, err := s.Engine.RandomPersons(r.Context(), t, p.UserID, n, exclude)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		type row struct {
			ID    uuid.UUID `json:"id"`
			Name  string    `json:"name"`
			Photo *string   `json:"photo"`
		}
		out := []row{}
		for _, x := range list {
			out = append(out, row{x.ID, x.Name, x.Photo})
		}
		writeJSON(w, 200, map[string]any{"users": out})
		return
	}
	keep, err := s.Engine.UserFilter(r.Context(), t, p.UserID) // family visibility filter (nil = everyone)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var users []store.User
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if keep == nil {
			users, e = store.RandomColleagues(r.Context(), tx, exclude, n)
			return e
		}
		all, e := store.RandomColleagues(r.Context(), tx, exclude, 500)
		for _, u := range all {
			if len(users) < n && keep(u.ID) {
				users = append(users, u)
			}
		}
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type row struct {
		ID    uuid.UUID `json:"id"`
		Name  string    `json:"name"`
		Photo *string   `json:"photo"`
	}
	out := []row{}
	for _, u := range users {
		out = append(out, row{u.ID, u.DisplayName, u.PhotoKey})
	}
	writeJSON(w, 200, map[string]any{"users": out})
}

func (s *Server) directoryDepartments(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	var depts []store.Department
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		depts, e = store.ListDepartments(r.Context(), tx)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"departments": depts})
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	// On every ping: session still present and account active? Otherwise close the connection
	// (disabled accounts lose all sessions in the process, as in requireAuth).
	valid := func(ctx context.Context) bool {
		if !s.Sessions.Exists(ctx, r) {
			return false
		}
		active, err := s.accountActive(ctx, p)
		if err == nil && !active {
			s.Sessions.DestroyUser(ctx, p.UserID)
			return false
		}
		return true
	}
	audience := realtime.AudiencePlayer // staff: admin to-do counter events (requireStaff roles)
	switch {
	case p.IsSuperAdmin():
		audience = realtime.AudiencePlatform
	case p.Role == store.RoleModerator || p.IsTenantAdmin():
		audience = realtime.AudienceStaff
	}
	s.Hub.Serve(w, r, p.UserID, p.TenantID, s.Sessions.CurrentRef(r), audience, valid)
}
