package api

// Family moderation queue (Admin → Moderation in family tenants; moderators + admins, requireStaff; platform admins
// via ?tenant=). Queue = persons and relations entered by players that no moderator has looked at yet
// (mod_pending, migration 00042) plus disputed relations ("Stimmt nicht"). Edits of existing persons are not
// tracked as contributions and therefore not part of the queue.
//
//   - Bestätigen (approve): the entry stays. Relations become confirmed (a dispute is dismissed, the concerned
//     person's "Stimmt das?" to-do disappears); persons without login count as confirmed.
//   - Ablehnen (reject): soft delete like an admin delete (relation: deleted_at; person: soft delete incl. all its
//     relations, restorable under Admin → Family → Deleted). The contributor loses the points booked for it; the
//     contribution fingerprint stays, so re-adding the same fact never pays again. A person with a login can't be
//     rejected here (409 has_login – that is an account matter, Admin → Users). A rejection needs a reason and is
//     recorded (family_mod_rejections): the "Rejected" list shows it and a restore undoes it – the entry is back
//     in the queue and the reverted points are booked again.
//
// A confirmation by the concerned person ("Stimmt") also takes a relation out of the queue (store.ConfirmFamilyRelation).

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

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// maxModerationItems: at most this many items per response (count is the full queue size).
const maxModerationItems = 200

// maxRejectReason: maximum length of a rejection reason (characters).
const maxRejectReason = 500

// familyModItem: one entry of the moderation queue.
type familyModItem struct {
	Type       string         `json:"type"` // person | relation | claim (id = the claimed person)
	ID         uuid.UUID      `json:"id"`
	Reason     string         `json:"reason"` // new | disputed | claim
	Kind       string         `json:"kind"`   // person: person | pet; relation: family_relations.kind
	Text       string         `json:"text"`   // "Klaus Hoffmann ist der Vater von Jana Hoffmann."
	TextEn     string         `json:"textEn"`
	Persons    []famModPerson `json:"persons"`   // relation: [a, b] in the order of the sentence; person: [p]
	CreatedBy  *famRef        `json:"createdBy"` // claim: the claiming login
	CreatedAt  time.Time      `json:"createdAt"`
	DisputedBy *famRef        `json:"disputedBy,omitempty"`
	DisputedAt *time.Time     `json:"disputedAt,omitempty"`
	Confirmed  bool           `json:"confirmed"` // relation already confirmed (e.g. no other login concerned)
	HasLogin   bool           `json:"hasLogin,omitempty"`
}

type famModPerson struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Deceased bool      `json:"deceased"`
}

func (c *famCtx) modPerson(id uuid.UUID) famModPerson {
	p := c.g.Person(id)
	if p == nil {
		return famModPerson{ID: id}
	}
	return famModPerson{ID: id, Name: p.DisplayName(), Kind: p.Kind, Deceased: p.Deceased}
}

// articleDE: definite article for "X ist <article> <label> von Y" ("der Vater", "die Freundin", "das Patenkind");
// neutral genders get none ("ist Partner:in von").
func articleDE(r store.FamilyRelation, subject *family.Person) string {
	switch {
	case r.Kind == family.RelGodparent && subject.ID == r.BID, r.Kind == family.RelOwner && subject.ID == r.BID:
		return "das " // Patenkind, Haustier
	case subject.IsPet():
		return ""
	case subject.Gender == family.GenderMale:
		return "der "
	case subject.Gender == family.GenderFemale:
		return "die "
	}
	return ""
}

// relationSentence: "A ist der Vater von B." / "A is B's father." (A = a side of the edge, its role seen from B).
func (c *famCtx) relationSentence(r store.FamilyRelation) (de, en string) {
	a, b := c.g.Person(r.AID), c.g.Person(r.BID)
	if a == nil || b == nil {
		return "", ""
	}
	k := c.relationKinship(r, r.BID)
	de = a.DisplayName() + " ist " + articleDE(r, a) + c.g.Label(k, "de", a) + " von " + b.DisplayName() + "."
	en = a.DisplayName() + " is " + b.DisplayName() + "'s " + c.g.Label(k, "en", a) + "."
	return de, en
}

func (c *famCtx) nameOr(id *uuid.UUID, fallback string) string {
	if n := c.names[derefID(id)]; n != "" {
		return n
	}
	return fallback
}

// modQueue: the current moderation queue, oldest entries first. Moderators get only the entries about persons
// within their visibility radius (famCtx.view; admins see everything).
func (c *famCtx) modQueue() []familyModItem {
	out := []familyModItem{}
	for id, row := range c.rows {
		if !row.ModPending || c.person(id) == nil {
			continue
		}
		p := c.g.Person(id)
		by, byEn := c.nameOr(row.CreatedBy, "Jemand"), c.nameOr(row.CreatedBy, "Someone")
		what, whatEn := "neue Person", "new person"
		if p.IsPet() {
			what, whatEn = "neues Haustier", "new pet"
		}
		out = append(out, familyModItem{Type: "person", ID: id, Reason: "new", Kind: row.Kind,
			Text:    by + " hat eingetragen: " + p.DisplayName() + " (" + what + ").",
			TextEn:  byEn + " added: " + p.DisplayName() + " (" + whatEn + ").",
			Persons: []famModPerson{c.modPerson(id)}, CreatedBy: c.creator(row.CreatedBy), CreatedAt: row.CreatedAt,
			Confirmed: row.ConfirmedAt != nil, HasLogin: row.UserID != nil})
	}
	// pending claims (confirmClaims): "Maria Muster hat sich als Maria Schmidt zugeordnet."
	for id, row := range c.rows {
		if !row.ClaimPending || row.UserID == nil || c.person(id) == nil {
			continue
		}
		p := c.g.Person(id)
		by, byEn := c.nameOr(row.UserID, "Jemand"), c.nameOr(row.UserID, "Someone")
		out = append(out, familyModItem{Type: "claim", ID: id, Reason: "claim", Kind: row.Kind,
			Text:    by + " hat sich als " + p.DisplayName() + " zugeordnet.",
			TextEn:  byEn + " claimed to be " + p.DisplayName() + ".",
			Persons: []famModPerson{c.modPerson(id)}, CreatedBy: c.creator(row.UserID), CreatedAt: row.UpdatedAt,
			Confirmed: false, HasLogin: true})
	}
	for id, rel := range c.rels {
		if !rel.ModPending && rel.DisputedBy == nil {
			continue
		}
		if _, ok := c.relation(id); !ok {
			continue
		}
		de, en := c.relationSentence(rel)
		if de == "" {
			continue
		}
		it := familyModItem{Type: "relation", ID: id, Reason: "new", Kind: rel.Kind,
			Persons: []famModPerson{c.modPerson(rel.AID), c.modPerson(rel.BID)}, CreatedBy: c.creator(rel.CreatedBy),
			CreatedAt: rel.CreatedAt, Confirmed: rel.ConfirmedAt != nil}
		if rel.DisputedBy != nil {
			it.Reason, it.DisputedBy, it.DisputedAt = "disputed", c.creator(rel.DisputedBy), rel.DisputedAt
			it.Text = c.nameOr(rel.DisputedBy, "Jemand") + " bestreitet: " + de
			it.TextEn = c.nameOr(rel.DisputedBy, "Someone") + " disputes: " + en
		} else {
			it.Text = c.nameOr(rel.CreatedBy, "Jemand") + " hat eingetragen: " + de
			it.TextEn = c.nameOr(rel.CreatedBy, "Someone") + " added: " + en
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out
}

// adminFamilyModeration: GET /api/admin/family-moderation – {count, items}.
func (s *Server) adminFamilyModeration(w http.ResponseWriter, r *http.Request) {
	var items []familyModItem
	if !s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		items = c.modQueue()
		return nil
	}) {
		return
	}
	count := len(items)
	if len(items) > maxModerationItems {
		items = items[:maxModerationItems]
	}
	writeOK(w, map[string]any{"count": count, "items": items})
}

// modTarget: one queue entry of an approve/reject request.
type modTarget struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

// moderate approves or rejects one queue entry inside the request transaction; concerned collects the users whose
// family views/to-dos change (linked persons, contributor, disputer).
func (s *Server) moderate(ctx context.Context, tx pgx.Tx, c *famCtx, t modTarget, approve bool, reason string,
	res *familyWriteResult, concerned map[uuid.UUID]bool) error {
	addUser := func(id *uuid.UUID) {
		if id != nil && *id != uuid.Nil {
			concerned[*id] = true
		}
	}
	addPerson := func(id uuid.UUID) {
		if p := c.g.Person(id); p != nil {
			addUser(p.UserID)
		}
	}
	var by *uuid.UUID
	if c.userID != uuid.Nil {
		by = &c.userID
	}
	// record a rejection with the queue sentence as it was (the entry disappears from the family data)
	reject := func(personIDs, refs []uuid.UUID, claimUser *uuid.UUID) error {
		rj := store.FamilyRejection{Type: t.Type, TargetID: t.ID, PersonIDs: personIDs, Refs: refs, ClaimUser: claimUser,
			Reason: reason, RejectedBy: by}
		for _, it := range c.modQueue() {
			if it.Type == t.Type && it.ID == t.ID {
				rj.Text, rj.TextEn = it.Text, it.TextEn
			}
		}
		return store.InsertFamilyRejection(ctx, tx, c.t.ID, rj)
	}
	switch t.Type {
	case "relation":
		rel, ok := c.relation(t.ID)
		if !ok {
			return store.ErrNotFound
		}
		if !rel.ModPending && rel.DisputedBy == nil {
			return errStatus(409, "not_pending")
		}
		addPerson(rel.AID)
		addPerson(rel.BID)
		addUser(rel.CreatedBy)
		addUser(rel.DisputedBy)
		res.changed = true
		if approve {
			return store.ConfirmFamilyRelation(ctx, tx, t.ID)
		}
		if err := reject([]uuid.UUID{rel.AID, rel.BID}, []uuid.UUID{t.ID}, nil); err != nil {
			return err
		}
		a, b, rid := rel.AID, rel.BID, rel.ID
		if err := store.AuditFamily(ctx, tx,
			store.FamilyAuditEntry{PersonID: a, Action: store.AuditModerationRejected, Field: "relation", RelationID: &rid, OtherPersonID: &b, Note: reason},
			store.FamilyAuditEntry{PersonID: b, Action: store.AuditModerationRejected, Field: "relation", RelationID: &rid, OtherPersonID: &a, Note: reason},
		); err != nil {
			return err
		}
		// the contribution keeps its ref (unlike a plain delete): a restore gives the points back
		if err := s.revertFamilyPoints(ctx, tx, c, []uuid.UUID{t.ID}, res); err != nil {
			return err
		}
		return store.DeleteFamilyRelation(ctx, tx, t.ID, by)
	case "person":
		row, ok := c.rows[t.ID]
		if !ok || c.person(t.ID) == nil {
			return store.ErrNotFound
		}
		if !row.ModPending {
			return errStatus(409, "not_pending")
		}
		addUser(row.CreatedBy)
		addUser(row.UserID)
		res.changed = true
		if approve {
			return store.ApproveFamilyPerson(ctx, tx, t.ID)
		}
		if row.UserID != nil {
			return errStatus(409, "has_login")
		}
		refs := []uuid.UUID{t.ID}
		for _, fr := range c.g.RelationsOf(t.ID) {
			refs = append(refs, fr.ID)
			rel := c.rels[fr.ID]
			addPerson(rel.AID)
			addPerson(rel.BID)
			addUser(rel.CreatedBy)
		}
		if err := reject([]uuid.UUID{t.ID}, refs, nil); err != nil {
			return err
		}
		if err := store.AuditFamily(ctx, tx, store.FamilyAuditEntry{PersonID: t.ID, Action: store.AuditModerationRejected,
			Field: "person", Note: reason}); err != nil {
			return err
		}
		if err := s.revertFamilyPoints(ctx, tx, c, refs, res); err != nil {
			return err
		}
		return store.SoftDeleteFamilyPerson(ctx, tx, t.ID, by, false)
	case "claim": // approve: the link counts; reject: the login is unlinked again (back to "no person")
		row, ok := c.rows[t.ID]
		if !ok || c.person(t.ID) == nil {
			return store.ErrNotFound
		}
		if !row.ClaimPending || row.UserID == nil {
			return errStatus(409, "not_pending")
		}
		addUser(row.UserID)
		res.changed = true
		if approve {
			slog.InfoContext(ctx, "audit: family claim confirmed", "tenant", c.t.Slug, "person", t.ID, "user", row.UserID, "by", c.userID)
			return store.SetFamilyClaimPending(ctx, tx, t.ID, false)
		}
		slog.InfoContext(ctx, "audit: family claim rejected", "tenant", c.t.Slug, "person", t.ID, "user", row.UserID, "by", c.userID,
			"critical", true)
		if err := reject([]uuid.UUID{t.ID}, nil, row.UserID); err != nil {
			return err
		}
		if err := store.AuditFamily(ctx, tx, store.FamilyAuditEntry{PersonID: t.ID, Action: store.AuditModerationRejected,
			Field: "claim", Note: reason}); err != nil {
			return err
		}
		return store.LinkFamilyPerson(ctx, tx, t.ID, nil)
	}
	return errStatus(400, "bad_type")
}

// afterModeration: leaderboard/directory refresh plus a "family_changed" event to the concerned users and the
// tenant admins (their family pages and "Stimmt das?"/dispute to-dos refetch).
func (s *Server) afterModeration(r *http.Request, res familyWriteResult, concerned map[uuid.UUID]bool, approve bool, n int) {
	s.afterFamilyWrite(r, res)
	tid, _ := adminTenantID(r)
	_ = s.DB.InTenant(r.Context(), tid, func(tx pgx.Tx) error {
		admins, err := store.TenantAdminIDs(r.Context(), tx)
		for _, a := range admins {
			concerned[a] = true
		}
		return err
	})
	delete(concerned, principal(r).UserID)
	for u := range concerned {
		s.Hub.ToUser(r.Context(), u, realtime.Event{Type: "family_changed", Data: map[string]any{"moderated": true}})
	}
	slog.InfoContext(r.Context(), "audit: family moderation", "tenant", tid, "by", principal(r).UserID, "approve", approve, "items", n)
}

// adminModerateFamily: POST /api/admin/family-moderation/{type}/{id}/approve|reject.
func (s *Server) adminModerateFamily(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeErr(w, 400, "bad_id")
			return
		}
		t := modTarget{Type: chi.URLParam(r, "type"), ID: id}
		var in struct {
			Reason string `json:"reason"`
		}
		if !approve { // a rejection needs a reason (no accidental rejects; shown in the "Rejected" list)
			if err := decode(r, &in); err != nil {
				writeErr(w, 400, "bad_request")
				return
			}
			in.Reason = strings.TrimSpace(in.Reason)
			if in.Reason == "" {
				writeErr(w, 400, "reason_required")
				return
			}
			if len([]rune(in.Reason)) > maxRejectReason {
				writeErr(w, 400, "reason_too_long")
				return
			}
		}
		var res familyWriteResult
		concerned := map[uuid.UUID]bool{}
		if !s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
			return s.moderate(ctx, tx, c, t, approve, in.Reason, &res, concerned)
		}) {
			return
		}
		s.afterModeration(r, res, concerned, approve, 1)
		writeOK(w, map[string]any{"ok": true, "approved": approve})
	}
}

// adminApproveAllFamily: POST /api/admin/family-moderation/approve-all {"items": [{type, id}]} – approves the listed
// entries (the ones the moderator saw); entries handled meanwhile are skipped.
func (s *Server) adminApproveAllFamily(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []modTarget `json:"items"`
	}
	if err := decode(r, &in); err != nil || len(in.Items) == 0 || len(in.Items) > maxModerationItems {
		writeErr(w, 400, "bad_request")
		return
	}
	var res familyWriteResult
	concerned := map[uuid.UUID]bool{}
	n := 0
	if !s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		for _, t := range in.Items {
			err := s.moderate(ctx, tx, c, t, true, "", &res, concerned)
			var he httpErr
			if (errors.As(err, &he) && he.code == "not_pending") || errors.Is(err, store.ErrNotFound) {
				continue
			} else if err != nil {
				return err
			}
			n++
		}
		return nil
	}) {
		return
	}
	s.afterModeration(r, res, concerned, true, n)
	writeOK(w, map[string]any{"ok": true, "approved": n})
}

// maxRejectionItems: at most this many rejections in the "Rejected" list.
const maxRejectionItems = 100

// rejectionsBy: moderators see and restore only their own rejections, admins all.
func rejectionsBy(c *famCtx) *uuid.UUID {
	if c.admin {
		return nil
	}
	return &c.userID
}

// adminFamilyRejections: GET /api/admin/family-moderation/rejected – {items} (not restored, within DeletedRetention).
func (s *Server) adminFamilyRejections(w http.ResponseWriter, r *http.Request) {
	var items []store.FamilyRejection
	if !s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		var err error
		items, err = store.ListFamilyRejections(ctx, tx, rejectionsBy(c), maxRejectionItems)
		return err
	}) {
		return
	}
	writeOK(w, map[string]any{"items": items})
}

// adminRestoreFamilyRejection: POST /api/admin/family-moderation/rejected/{id}/restore – undoes a rejection: the
// person/relation is restored (claim: the login linked again) and back in the queue; reverted points are booked again.
func (s *Server) adminRestoreFamilyRejection(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var res familyWriteResult
	concerned := map[uuid.UUID]bool{}
	if !s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		rj, err := store.GetFamilyRejection(ctx, tx, id)
		if err != nil {
			return err
		}
		if by := rejectionsBy(c); by != nil && (rj.RejectedBy == nil || *rj.RejectedBy != *by) {
			return errStatus(403, "forbidden")
		}
		if !rj.Restorable {
			return errStatus(409, "not_restorable")
		}
		switch rj.Type {
		case "person":
			if err := plans.CheckNewObject(ctx, tx, c.t); err != nil {
				return err
			}
			err = store.RestoreFamilyPerson(ctx, tx, rj.TargetID)
		case "relation":
			if err = store.RestoreFamilyRelation(ctx, tx, rj.TargetID); errors.Is(err, store.ErrRelationExists) {
				return errStatus(409, family.ErrRelationExists)
			}
		case "claim":
			if rj.ClaimUser == nil {
				return errStatus(409, "not_restorable")
			}
			if err = store.LinkFamilyPerson(ctx, tx, rj.TargetID, rj.ClaimUser); errors.Is(err, store.ErrConflict) {
				return errStatus(409, "already_linked") // the login claimed another person meanwhile
			} else if err == nil {
				err = store.SetFamilyClaimPending(ctx, tx, rj.TargetID, true) // back in the queue
			}
			concerned[*rj.ClaimUser] = true
		default:
			return errStatus(400, "bad_type")
		}
		if err != nil {
			return err
		}
		if len(rj.Refs) > 0 {
			byUser, err := store.UnrevertFamilyContributions(ctx, tx, rj.Refs)
			if err != nil {
				return err
			}
			for user, pts := range byUser {
				if err := bookPoints(ctx, tx, c.t.ID, user, pts, "family_restore"); err != nil {
					return err
				}
				res.credit(user, pts)
				concerned[user] = true
			}
		}
		for _, pid := range rj.PersonIDs {
			if row, ok := c.rows[pid]; ok && row.UserID != nil {
				concerned[*row.UserID] = true
			}
		}
		res.changed = true
		var by *uuid.UUID
		if c.userID != uuid.Nil {
			by = &c.userID
		}
		slog.InfoContext(ctx, "audit: family rejection restored", "tenant", c.t.Slug, "type", rj.Type, "target", rj.TargetID,
			"by", c.userID)
		return store.MarkFamilyRejectionRestored(ctx, tx, id, by)
	}) {
		return
	}
	s.afterModeration(r, res, concerned, false, 1)
	writeOK(w, map[string]any{"ok": true})
}
