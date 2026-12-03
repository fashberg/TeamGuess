package api

// Family onboarding: "Wer bist du?" / "Bist du Anja Brandt?" – a fresh login claims an existing person
// (imported or entered by relatives) instead of creating a duplicate. Persons linked to a login that has
// never been used (created by an import/admin link) can be claimed too; the unused account is removed.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

const (
	claimCandidatesPerHour = 30 // GET /family/claim-candidates per user (no enumeration of the family via names)
	claimCandidatesMax     = 3
)

// claimNameKey: comparable form of a name – folded (umlauts/accents, case, no separators) and with
// "ae/oe/ue/ss" reduced, so "Müller", "Mueller" and "Muller" give the same key.
func claimNameKey(s string) string {
	return strings.NewReplacer("ae", "a", "oe", "o", "ue", "u", "ss", "s").Replace(game.FoldName(s))
}

func firstToken(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// claimScore: how well the entered name matches a person (0 = no match):
// 3 = same given name and same surname (or maiden name), 2 = same given name + similar surname or
// same surname + similar given name.
func claimScore(given, surname string, p *family.Person) int {
	given, surname = strings.TrimSpace(given), strings.TrimSpace(surname)
	if given == "" || surname == "" || claimNameKey(given) == "" || claimNameKey(surname) == "" {
		return 0
	}
	in := func(v string, set ...string) bool {
		k := claimNameKey(v)
		for _, s := range set {
			if s != "" && claimNameKey(s) == k {
				return true
			}
		}
		return false
	}
	// "Anna Maria" matches given "Anna" + middle "Maria" and plain "Anna"
	givenEq := in(given, p.GivenName, p.GivenName+" "+p.MiddleName) || in(firstToken(given), p.GivenName, firstToken(p.GivenName))
	surEq := in(surname, p.Surname, p.MaidenName)
	if givenEq && surEq {
		return 3
	}
	similar := func(v string, set ...string) bool {
		for _, s := range set {
			if s == "" {
				continue
			}
			if game.SimilarNames(v, s) {
				return true
			}
			// double names: "Müller-Lüdenscheidt" ↔ "Müller"
			for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || unicode.IsSpace(r) }) {
				if part != s && claimNameKey(part) == claimNameKey(v) {
					return true
				}
			}
			for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == '-' || unicode.IsSpace(r) }) {
				if part != v && claimNameKey(part) == claimNameKey(s) {
					return true
				}
			}
		}
		return false
	}
	if givenEq && similar(surname, p.Surname, p.MaidenName) {
		return 2
	}
	if surEq && similar(given, p.GivenName, firstToken(p.GivenName)) {
		return 2
	}
	return 0
}

// mergeableSelf: the viewer's own person is a fresh, empty self-record (created by the viewer, no
// relations) – it may be replaced by claiming an existing person.
func (c *famCtx) mergeableSelf() bool {
	if c.me == nil {
		return false
	}
	row := c.rows[c.me.ID]
	return row.CreatedBy != nil && *row.CreatedBy == c.userID && len(c.g.RelationsOf(c.me.ID)) == 0
}

// claimable: persons the viewer may claim – alive persons (no pets), not excluded, not the viewer's own
// person, without login or linked to a login that has never been used (and isn't the viewer's).
func (c *famCtx) claimable(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	var linked []uuid.UUID
	for _, id := range ids {
		if p := c.g.Person(id); p != nil && p.UserID != nil && *p.UserID != c.userID {
			linked = append(linked, *p.UserID)
		}
	}
	unused, err := store.UnusedLogins(ctx, tx, linked)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		p := c.g.Person(id)
		if p == nil || p.IsPet() || p.Deceased || p.Excluded || c.isMe(id) {
			continue
		}
		if p.UserID == nil || (*p.UserID != c.userID && unused[*p.UserID]) {
			out[id] = true
		}
	}
	return out, nil
}

// claimHint: one short line that helps recognising the person ("Tochter von Martin Hartmann",
// "Ehefrau von Christine Brandt") – parents first, then partner, children, siblings.
func (c *famCtx) claimHint(p *family.Person, lang string) string {
	type cand struct {
		prio  int
		label string
		other *family.Person
	}
	var best *cand
	for _, fr := range c.g.RelationsOf(p.ID) {
		r, ok := c.rels[fr.ID]
		if !ok {
			continue
		}
		otherID := r.AID
		if otherID == p.ID {
			otherID = r.BID
		}
		other := c.g.Person(otherID)
		if other == nil || other.IsPet() {
			continue
		}
		prio := 9
		switch {
		case r.Kind == family.RelParent && r.BID == p.ID:
			prio = 0 // p is a child of other
		case r.Kind == family.RelPartner && r.Status != family.StatusFormer:
			prio = 1
		case r.Kind == family.RelParent:
			prio = 2 // p is a parent of other
		case r.Kind == family.RelSibling:
			prio = 3
		default:
			continue
		}
		if other.Deceased || other.IsMinor(c.now) {
			prio += 4 // living adults are the better reference
		}
		label := c.g.Label(c.relationKinship(r, otherID), lang, p) // p's role relative to other
		if label == "" {
			continue
		}
		cd := cand{prio, label, other}
		if best == nil || cd.prio < best.prio || cd.prio == best.prio && other.DisplayName() < best.other.DisplayName() {
			best = &cd
		}
	}
	if best == nil {
		return ""
	}
	label := best.label
	if rr, n := utf8.DecodeRuneInString(label); n > 0 {
		label = string(unicode.ToUpper(rr)) + label[n:]
	}
	if lang == "en" {
		return label + " of " + best.other.DisplayName()
	}
	return label + " von " + best.other.DisplayName()
}

// familyClaimCandidates: GET /api/family/claim-candidates?given=&surname= – persons matching the entered
// name that the viewer may claim (max 3, best first). Only for viewers without own person or with a fresh,
// empty self-record; rate-limited (lookupLimit) so names can't be used to enumerate the family.
func (s *Server) familyClaimCandidates(w http.ResponseWriter, r *http.Request) {
	given := strings.TrimSpace(r.URL.Query().Get("given"))
	surname := strings.TrimSpace(r.URL.Query().Get("surname"))
	if utf8.RuneCountInString(given) > 80 || utf8.RuneCountInString(surname) > 80 {
		writeErr(w, 400, "bad_request")
		return
	}
	lang := langOf(r)
	out := []map[string]any{}
	_ = s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		if c.guest() {
			return errStatus(403, "guest")
		}
		if c.me != nil && !c.mergeableSelf() {
			return errStatus(409, "already_linked")
		}
		if utf8.RuneCountInString(given) < 1 || utf8.RuneCountInString(surname) < 2 {
			return nil
		}
		type hit struct {
			p     *family.Person
			score int
		}
		var hits []hit
		var ids []uuid.UUID
		for id := range c.rows {
			p := c.g.Person(id)
			if sc := claimScore(given, surname, p); sc > 0 {
				hits = append(hits, hit{p, sc})
				ids = append(ids, id)
			}
		}
		ok, err := c.claimable(ctx, tx, ids)
		if err != nil {
			return err
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].score != hits[j].score {
				return hits[i].score > hits[j].score
			}
			return hits[i].p.DisplayName() < hits[j].p.DisplayName()
		})
		for _, h := range hits {
			if !ok[h.p.ID] || len(out) >= claimCandidatesMax {
				continue
			}
			p := h.p
			// the claimer is not (yet) a guardian: private fields stay hidden, minors never show a residence
			cand := map[string]any{"id": p.ID, "displayName": p.DisplayName(), "givenName": p.GivenName, "surname": p.Surname,
				"photo": nilIfBlank(p.PhotoKey), "birthYear": family.PDateYear(p.Birth), "residence": p.Residence,
				"hint": c.claimHint(p, lang), "hasLogin": p.UserID != nil, "exact": h.score == 3}
			if p.IsPrivate(family.FieldPhoto) {
				cand["photo"] = nil
			}
			if p.IsPrivate(family.FieldBirthDate) {
				cand["birthYear"] = nil
			}
			if p.IsPrivate(family.FieldResidence) || p.IsMinor(c.now) {
				cand["residence"] = ""
			}
			out = append(out, cand)
		}
		return nil
	}) && writeOK(w, map[string]any{"candidates": out})
}

// claimFamilyPerson: POST /api/family/persons/{id}/claim – "That's me": link the current login to the person
// (with the tenant setting familyVisibility.confirmClaims the link of someone else's person stays claim_pending –
// response "claimPending": true – until it is confirmed, see confirmFamilyClaim).
//   - person without login → linked;
//   - person linked to a login that has never been used (import/admin link) → the person is relinked to the
//     caller and the unused account is deleted (it has no game data; the caller keeps email and role);
//   - caller already created an empty self-record moments ago (no relations) → that record is deleted
//     (photo/birth date/gender are taken over if the claimed person lacks them).
//
// 409 already_claimed if the person's login has been used, 409 already_linked if the caller has a real person.
func (s *Server) claimFamilyPerson(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	p := principal(r)
	t := tenantFrom(r.Context())
	var out map[string]any
	var res familyWriteResult
	var oldPhoto *string
	var kidsCh game.KidsChange
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		target := c.g.Person(id)
		if target == nil {
			return store.ErrNotFound
		}
		switch {
		case c.guest():
			return errStatus(403, "guest")
		case c.isMe(id):
			out = map[string]any{"person": c.personJSON(target)} // idempotent
			return nil
		case c.me != nil && !c.mergeableSelf():
			return errStatus(409, "already_linked")
		case target.IsPet() || target.Deceased:
			return errStatus(409, "invalid_kind")
		}
		var dropUser *uuid.UUID
		if target.UserID != nil {
			unused, err := store.UnusedLogins(ctx, tx, []uuid.UUID{*target.UserID})
			if err != nil {
				return err
			}
			if !unused[*target.UserID] {
				return errStatus(409, "already_claimed")
			}
			dropUser = target.UserID
		}
		// 1. the caller's empty self-record (frees the unique user link)
		if c.me != nil {
			self := c.rows[c.me.ID]
			if err := store.ClearFamilyContributionRef(ctx, tx, self.ID); err != nil {
				return err
			}
			if err := store.MergeFamilyAudit(ctx, tx, self.ID, id); err != nil { // keep the history of the own record
				return err
			}
			photo, err := store.DeleteFamilyPerson(ctx, tx, self.ID)
			if err != nil {
				return err
			}
			row := c.rows[id]
			changed := false
			if row.Birth == nil && self.Birth != nil {
				row.Birth, changed = self.Birth, true
			}
			if row.Gender == family.GenderNeutral && self.Gender != family.GenderNeutral {
				row.Gender, changed = self.Gender, true
			}
			if changed {
				if _, err := store.UpdateFamilyPerson(ctx, tx, row); err != nil {
					return err
				}
			}
			if photo != nil && (row.PhotoKey == nil || *row.PhotoKey == "") {
				if err := store.SetFamilyPersonPhoto(ctx, tx, id, photo); err != nil {
					return err
				}
			} else {
				oldPhoto = photo
			}
			slog.InfoContext(r.Context(), "audit: family person claimed (replaced own empty person)", "tenant", t.Slug, "person", id,
				"removedPerson", self.ID, "by", p.UserID)
		}
		// 2. the unused login: game data (none expected) + account; family_persons.user_id is set NULL by the FK
		if dropUser != nil {
			if _, err := store.PurgeGameData(ctx, tx, *dropUser); err != nil {
				return err
			}
			if _, err := store.DeleteUsers(ctx, tx, []uuid.UUID{*dropUser}); err != nil {
				return err
			}
			slog.InfoContext(r.Context(), "audit: family person claimed (merged unused login)", "tenant", t.Slug, "person", id,
				"removedUser", *dropUser, "by", p.UserID)
		}
		if err := store.LinkFamilyPerson(store.WithAuditClaim(ctx), tx, id, &p.UserID); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errStatus(409, "already_linked")
			}
			return err
		}
		if err := store.ConfirmFamilyPerson(ctx, tx, id); err != nil {
			return err
		}
		// a new player under 14 starts in kids mode
		var err error
		if kidsCh, err = game.KidsOnJoin(ctx, tx, c.t, p.UserID); err != nil {
			return err
		}
		// confirmClaims: someone else's person – the link waits for a moderator/admin or the person's creator
		// (moderation queue, confirm_claim to-do); until then the visibility filter ignores it
		pending := c.t.FamilyConfirmClaims() && (target.CreatedBy == nil || *target.CreatedBy != p.UserID)
		if pending {
			if err := store.SetFamilyClaimPending(ctx, tx, id, true); err != nil {
				return err
			}
			slog.InfoContext(r.Context(), "audit: family person claimed (waiting for confirmation)", "tenant", t.Slug, "person", id, "by", p.UserID)
		}
		if err := c.reload(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"person": c.personJSON(c.g.Person(id)), "merged": dropUser != nil, "claimPending": pending}
		return nil
	}) {
		if oldPhoto != nil {
			s.deleteOldPhoto(r.Context(), t.ID, oldPhoto, "")
		}
		s.afterFamilyWrite(r, res)
		s.Engine.AfterKidsChange(r.Context(), t, p.UserID, kidsCh)
		writeJSON(w, 200, out)
	}
}

// canConfirmClaim: staff and the login that entered the person may confirm (or, staff only, reject) a pending claim.
func (c *famCtx) canConfirmClaim(p *family.Person) bool {
	if c.guest() {
		return false
	}
	return c.staff() || (p.CreatedBy != nil && *p.CreatedBy == c.userID && !c.isMe(p.ID))
}

// confirmFamilyClaim: POST /api/family/persons/{id}/confirm-claim – the person's creator (or staff) confirms that the
// claiming login really is that person; 409 not_pending when there is nothing to confirm.
func (s *Server) confirmFamilyClaim(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var res familyWriteResult
	var slug string
	var claimer *uuid.UUID
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		slug = c.t.Slug
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if !c.canConfirmClaim(p) {
			return errStatus(403, "forbidden")
		}
		if !p.ClaimPending || p.UserID == nil {
			return errStatus(409, "not_pending")
		}
		claimer, res.changed = p.UserID, true
		return store.SetFamilyClaimPending(ctx, tx, id, false)
	}) {
		slog.InfoContext(r.Context(), "audit: family claim confirmed", "tenant", slug, "person", id, "user", claimer, "by", principal(r).UserID)
		s.afterFamilyWrite(r, res)
		s.Hub.ToUser(r.Context(), *claimer, realtime.Event{Type: "family_changed", Data: map[string]any{"claimConfirmed": true}})
		writeJSON(w, 200, map[string]any{"confirmed": true})
	}
}
