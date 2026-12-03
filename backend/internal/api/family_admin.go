package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// adminLinkFamilyPerson: POST /api/admin/family/persons/{id}/link {userId} | {email} | {userId: null} –
// link the person to an existing login, create a login for an email (role employee, unlocked by the
// invitation – POST /api/admin/users/{id}/invite) or unlink.
func (s *Server) adminLinkFamilyPerson(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		UserID *uuid.UUID `json:"userId"`
		Email  string     `json:"email"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	var out map[string]any
	var res familyWriteResult
	if s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.g.Person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if p.IsPet() {
			return errStatus(409, "invalid_kind")
		}
		var target *uuid.UUID
		switch {
		case in.UserID != nil:
			u, err := store.GetUser(ctx, tx, *in.UserID)
			if err != nil {
				return err
			}
			if u.Guest {
				return errStatus(400, "invalid_user")
			}
			if u.DeletedAt != nil {
				return errStatus(409, "user_deleted")
			}
			target = &u.ID
		case email != "":
			if !directory.ValidEmail(email) || !store.HasMailbox(email) {
				return errStatus(400, "invalid_email")
			}
			u, err := store.GetUserByEmail(ctx, tx, c.t.ID, email)
			if errors.Is(err, store.ErrNotFound) {
				// the person record already counts as a plan object; on link the user row takes over the count
				uid, err := store.CreateUser(ctx, tx, c.t.ID, nil, email, p.DisplayName(), s.roleFor(email, store.RoleEmployee))
				if err != nil {
					return err
				}
				target = &uid
			} else if err != nil {
				return err
			} else if u.DeletedAt != nil {
				return errStatus(409, "user_deleted") // restore the account first (Admin → Users → Deleted)
			} else {
				target = &u.ID
			}
		}
		if target != nil {
			if other := c.g.PersonByUser(*target); other != nil && other.ID != id {
				return errStatus(409, "already_linked")
			}
		}
		if err := store.LinkFamilyPerson(ctx, tx, id, target); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errStatus(409, "already_linked")
			}
			return err
		}
		if err := c.reload(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"person": c.personJSON(c.g.Person(id)), "userId": target}
		return nil
	}) {
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}

// adminMergeFamilyPerson: POST /api/admin/family/persons/{id}/merge {into} – re-point the duplicate's
// relations to `into`, take over missing fields, login and photo, delete the duplicate.
func (s *Server) adminMergeFamilyPerson(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Into uuid.UUID `json:"into"`
	}
	if err := decode(r, &in); err != nil || in.Into == id {
		writeErr(w, 400, "bad_request")
		return
	}
	var out map[string]any
	var photo *string
	var res familyWriteResult
	if s.withFamily(w, r, true, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		dup, into := c.g.Person(id), c.g.Person(in.Into)
		if dup == nil || into == nil {
			return store.ErrNotFound
		}
		if dup.Kind != into.Kind {
			return errStatus(409, "invalid_kind")
		}
		if dup.UserID != nil && into.UserID != nil {
			return errStatus(409, "both_linked")
		}
		if err := store.RepointFamilyRelations(ctx, tx, id, in.Into); err != nil {
			return err
		}
		d, t := c.rows[id], c.rows[in.Into]
		fill := func(dst *string, src string) {
			if *dst == "" {
				*dst = src
			}
		}
		fill(&t.MiddleName, d.MiddleName)
		fill(&t.MaidenName, d.MaidenName)
		if t.Nickname == "" {
			t.Nickname, t.ShowNickname = d.Nickname, d.ShowNickname
		}
		fill(&t.Residence, d.Residence)
		fill(&t.Profession, d.Profession)
		fill(&t.Species, d.Species)
		if t.Gender == family.GenderNeutral {
			t.Gender = d.Gender
		}
		if t.Birth == nil {
			t.Birth = d.Birth
		}
		if t.Death == nil {
			t.Death = d.Death
		}
		if err := store.RepointFamilyAnchors(ctx, tx, id, in.Into); err != nil {
			return err
		}
		if err := store.ClearFamilyContributionRef(ctx, tx, id); err != nil {
			return err
		}
		// stored questions naming the duplicate as an answer refer to the kept person (before the purge drops them)
		if _, err := store.RewritePersonOptions(ctx, tx, id, &in.Into); err != nil {
			return err
		}
		userID, dupPhoto := d.UserID, d.PhotoKey
		// the duplicate's change history moves to the kept person (before the delete purges it)
		if err := store.MergeFamilyAudit(ctx, tx, id, in.Into); err != nil {
			return err
		}
		var err error
		if photo, err = store.DeleteFamilyPerson(ctx, tx, id); err != nil {
			return err
		}
		if _, err := store.UpdateFamilyPerson(ctx, tx, t); err != nil {
			return err
		}
		if userID != nil {
			if err := store.LinkFamilyPerson(ctx, tx, in.Into, userID); err != nil {
				return err
			}
		}
		if t.PhotoKey == nil && dupPhoto != nil {
			if err := store.SetFamilyPersonPhoto(ctx, tx, in.Into, dupPhoto); err != nil {
				return err
			}
			photo = nil // taken over, keep the file
		}
		if err := c.reload(ctx, tx); err != nil {
			return err
		}
		res.changed = true
		out = map[string]any{"person": c.personJSON(c.g.Person(in.Into))}
		return nil
	}) {
		if photo != nil {
			s.deleteOldPhoto(r.Context(), tenantIDOf(r, true), photo, "")
		}
		s.afterFamilyWrite(r, res)
		writeJSON(w, 200, out)
	}
}

// ---- photos ----

func (s *Server) putFamilyPhoto(w http.ResponseWriter, r *http.Request) {
	s.familyPhoto(w, r, false, true)
}
func (s *Server) deleteFamilyPhoto(w http.ResponseWriter, r *http.Request) {
	s.familyPhoto(w, r, false, false)
}
func (s *Server) adminPutFamilyPhoto(w http.ResponseWriter, r *http.Request) {
	s.familyPhoto(w, r, true, true)
}
func (s *Server) adminDeleteFamilyPhoto(w http.ResponseWriter, r *http.Request) {
	s.familyPhoto(w, r, true, false)
}

// familyPhoto: multipart "file" like PUT /me/photo; persons with login are keyed by the user id (so the
// person always sees their own photo), others by the person id.
func (s *Server) familyPhoto(w http.ResponseWriter, r *http.Request, admin, upload bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	t, ok := s.familyTenant(w, r, admin)
	if !ok {
		return
	}
	// permission check first (before reading the upload)
	var keyOwner uuid.UUID
	if !s.withFamily(w, r, admin, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		p := c.person(id)
		if p == nil {
			return store.ErrNotFound
		}
		if !c.canPhoto(p) {
			return errStatus(403, "forbidden")
		}
		keyOwner = id
		if p.UserID != nil {
			keyOwner = *p.UserID
		}
		return nil
	}) {
		return
	}
	var key *string
	autoCrop := false
	if upload {
		img, ok := readPhotoUpload(w, r)
		if !ok {
			return
		}
		autoCrop = s.applyAutoCrop(r, t, &img)
		k := storage.VersionedPhotoKey(t.ID, keyOwner)
		if err := storage.PutPhoto(r.Context(), s.Storage, k, img, true); err != nil {
			s.fail(w, r, err)
			return
		}
		key = &k
	}
	var old *string
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		cur, err := store.GetFamilyPerson(r.Context(), tx, id)
		if err != nil {
			return err
		}
		old = cur.PhotoKey
		if key != nil { // a photo after all: drop a "photo: not recorded" mark
			if _, err := store.ClearFamilyNotRecorded(r.Context(), tx, id, aspectPhoto); err != nil {
				return err
			}
		}
		return store.SetFamilyPersonPhoto(r.Context(), tx, id, key)
	}); err != nil {
		if key != nil {
			_ = storage.DeletePhoto(r.Context(), s.Storage, *key)
		}
		s.fail(w, r, err)
		return
	}
	cur := ""
	if key != nil {
		cur = *key
	}
	s.deleteOldPhoto(r.Context(), t.ID, old, cur)
	if key != nil {
		s.photoUploaded(r.Context(), t.ID, *key, autoCrop)
	}
	s.invalidatePhotoCache(keyOwner)
	s.afterFamilyWrite(r, familyWriteResult{changed: true})
	writeJSON(w, 200, map[string]any{"photo": key})
}

func (s *Server) invalidatePhotoCache(owner uuid.UUID) {
	s.userMu.Lock()
	delete(s.photoCache, owner)
	s.userMu.Unlock()
}

// familyOptOut: the existing settings opt-out of a linked person additionally excludes their person
// from family questions (and re-includes it on opt-in).
func familyOptOut(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID, optOut bool) {
	if !t.IsFamily() {
		return
	}
	if err := store.SetFamilyPersonExcludedByUser(ctx, tx, userID, optOut); err != nil {
		slog.WarnContext(ctx, "family opt-out", "err", err)
	}
}
