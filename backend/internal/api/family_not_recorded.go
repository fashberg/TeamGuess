package api

// "Diese Beziehung nicht erfassen": facts about a person that are deliberately not part of the game
// (father unknown, no pets, no photo …). Stored per person + aspect (family_not_recorded, migration 00033);
// the to-do generator skips them for everyone in the tenant. Setting one is open to all writers (no points,
// audit-logged with the user); undo: admins, the person, guardians and whoever set the mark.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// not-recorded aspects (CHECK constraint of family_not_recorded)
const (
	aspectMother    = "mother"
	aspectFather    = "father"
	aspectParents   = "parents" // all (remaining) parents: both unknown, or the second one of unknown gender
	aspectPartner   = "partner"
	aspectBirthday  = "birthday"
	aspectPhoto     = "photo"
	aspectOwner     = "owner"     // pets: owner unknown
	aspectRelations = "relations" // isolated person: how they belong to the family stays open
	aspectInvite    = "invite"
	aspectWedding   = "wedding"
	aspectPets      = "pets" // own person: "I have no pets"
)

// loadNotRecorded (re)loads the tenant's not-recorded marks into the context.
func (c *famCtx) loadNotRecorded(ctx context.Context, tx pgx.Tx) error {
	list, err := store.ListFamilyNotRecorded(ctx, tx)
	if err != nil {
		return err
	}
	c.notRec = map[uuid.UUID]map[string]store.FamilyNotRecorded{}
	for _, n := range list {
		if c.notRec[n.PersonID] == nil {
			c.notRec[n.PersonID] = map[string]store.FamilyNotRecorded{}
		}
		c.notRec[n.PersonID][n.Aspect] = n
	}
	return nil
}

// notRecorded: is the aspect of the person marked as "not part of the game"?
func (c *famCtx) notRecorded(id uuid.UUID, aspect string) bool {
	_, ok := c.notRec[id][aspect]
	return ok
}

// canUndoNotRecorded: admins, the person, guardians (parents of minors, pet owners) and the setter.
func (c *famCtx) canUndoNotRecorded(p *family.Person, n store.FamilyNotRecorded) bool {
	if c.guest() {
		return false
	}
	return c.admin || c.isMe(p.ID) || c.guardian(p) || (n.CreatedBy != nil && *n.CreatedBy == c.userID)
}

// notRecordedJSON: the person's marks for the person page ("Vater: nicht erfasst" + undo).
func (c *famCtx) notRecordedJSON(p *family.Person) []map[string]any {
	out := []map[string]any{}
	for _, a := range store.FamilyNotRecordedAspects {
		n, ok := c.notRec[p.ID][a]
		if !ok {
			continue
		}
		out = append(out, map[string]any{"aspect": a, "by": c.creator(n.CreatedBy), "at": n.CreatedAt,
			"canUndo": c.canUndoNotRecorded(p, n)})
	}
	return out
}

// missingParentAspects: which parents are still open for the to-dos – "mother", "father" or "parent"
// (second parent when the known one has no gender); empty when complete or marked as not recorded.
func (c *famCtx) missingParentAspects(id uuid.UUID) []string {
	parents := c.g.Parents(id)
	if len(parents) >= 2 || c.notRecorded(id, aspectParents) {
		return nil
	}
	noMother, noFather := c.notRecorded(id, aspectMother), c.notRecorded(id, aspectFather)
	if len(parents) == 1 {
		switch c.g.Person(parents[0]).Gender {
		case family.GenderFemale:
			if !noFather {
				return []string{aspectFather}
			}
		case family.GenderMale:
			if !noMother {
				return []string{aspectMother}
			}
		default:
			if !noMother && !noFather {
				return []string{"parent"}
			}
		}
		return nil
	}
	var out []string
	if !noMother {
		out = append(out, aspectMother)
	}
	if !noFather {
		out = append(out, aspectFather)
	}
	return out
}

// aspectAllowed: which aspects make sense for the person (pets: owner/photo; own person: pets).
func (c *famCtx) aspectAllowed(p *family.Person, aspect string) error {
	if !slices.Contains(store.FamilyNotRecordedAspects, aspect) {
		return errStatus(400, "invalid_aspect")
	}
	switch aspect {
	case aspectOwner:
		if !p.IsPet() {
			return errStatus(400, "invalid_aspect")
		}
	case aspectPhoto:
	case aspectPets:
		if p.IsPet() {
			return errStatus(400, "invalid_aspect")
		}
		if !c.isMe(p.ID) && !c.admin { // "I have no pets" is said by the person (or an admin)
			return errStatus(403, "forbidden")
		}
	default:
		if p.IsPet() {
			return errStatus(400, "invalid_aspect")
		}
	}
	return nil
}

// clearFilledAspects: a new edge fills what was marked as not recorded (adding a pet removes "no pets",
// a mother removes "mother: not recorded" …).
func (c *famCtx) clearFilledAspects(ctx context.Context, tx pgx.Tx, r store.FamilyRelation) error {
	drop := map[uuid.UUID][]string{r.AID: {aspectRelations}, r.BID: {aspectRelations}}
	switch r.Kind {
	case family.RelParent:
		if p := c.g.Person(r.AID); p != nil {
			switch p.Gender {
			case family.GenderFemale:
				drop[r.BID] = append(drop[r.BID], aspectMother)
			case family.GenderMale:
				drop[r.BID] = append(drop[r.BID], aspectFather)
			}
		}
		if len(c.g.Parents(r.BID)) >= 2 {
			drop[r.BID] = append(drop[r.BID], aspectMother, aspectFather, aspectParents)
		}
	case family.RelPartner:
		drop[r.AID] = append(drop[r.AID], aspectPartner)
		drop[r.BID] = append(drop[r.BID], aspectPartner)
	case family.RelOwner:
		drop[r.AID] = append(drop[r.AID], aspectPets)
		drop[r.BID] = append(drop[r.BID], aspectOwner)
	}
	for id, aspects := range drop {
		if _, err := store.ClearFamilyNotRecorded(ctx, tx, id, aspects...); err != nil {
			return err
		}
	}
	return c.loadNotRecorded(ctx, tx)
}

// ---- handlers ----

// setFamilyNotRecorded: POST /api/family/persons/{id}/not-recorded {"aspect": "father"}.
func (s *Server) setFamilyNotRecorded(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Aspect string `json:"aspect"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !s.familyWriteAllowed(w, r, false) {
		return
	}
	var out map[string]any
	var res familyWriteResult
	var slug string
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		slug = c.t.Slug
		if err := c.requireWriter(); err != nil {
			return err
		}
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if err := c.aspectAllowed(p, in.Aspect); err != nil {
			return err
		}
		var by *uuid.UUID
		if c.user.ID != uuid.Nil {
			by = &c.userID
		}
		if err := store.SetFamilyNotRecorded(ctx, tx, c.t.ID, id, in.Aspect, by); err != nil {
			return err
		}
		if err := c.loadNotRecorded(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"notRecorded": c.notRecordedJSON(p)}
		return nil
	}) {
		slog.InfoContext(r.Context(), "audit: family aspect not recorded", "tenant", slug, "person", id, "aspect", in.Aspect, "by", principal(r).UserID)
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}

// deleteFamilyNotRecorded: DELETE /api/family/persons/{id}/not-recorded/{aspect} (undo).
func (s *Server) deleteFamilyNotRecorded(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	aspect := chi.URLParam(r, "aspect")
	var out map[string]any
	var res familyWriteResult
	var slug string
	if s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		slug = c.t.Slug
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		n, ok := c.notRec[id][aspect]
		if !ok {
			return store.ErrNotFound
		}
		if !c.canUndoNotRecorded(p, n) {
			return errStatus(403, "forbidden")
		}
		if _, err := store.ClearFamilyNotRecorded(ctx, tx, id, aspect); err != nil {
			return err
		}
		if err := c.loadNotRecorded(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"notRecorded": c.notRecordedJSON(p)}
		return nil
	}) {
		slog.InfoContext(r.Context(), "audit: family aspect recorded again", "tenant", slug, "person", id, "aspect", aspect, "by", principal(r).UserID)
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}
