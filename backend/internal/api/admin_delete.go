package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Deleting people (tenant admins and platform admins) – always a soft delete first (store/softdelete.go):
//
//	DELETE /api/admin/users/{id}?tenant=               soft delete: account disabled + hidden everywhere, sessions end
//	POST   /api/admin/users/{id}/restore?tenant=       undo (plan limits apply like for a new person)
//	POST   /api/admin/users/{id}/purge?tenant=         {confirm: true} – final purge, only for soft-deleted accounts
//	GET    /api/admin/users?deleted=1                  the "deleted" section (deletedAt, purgeAt)
//	GET    /api/admin/family/deleted?tenant=           soft-deleted family persons
//	POST   /api/admin/family/persons/{id}/restore      undo (with a linked deleted login)
//	POST   /api/admin/family/persons/{id}/purge        {confirm: true} – final purge
//
// (DELETE /api/admin/family/persons/{id} and the person page soft-delete too, see delFamilyPerson.)
// Nobody deletes, restores or purges themselves; only platform admins handle admin accounts. Family tenants:
// a person and its login are deleted, restored and purged together. Entra tenants: the Graph sync keeps a
// deleted account deleted; a purged account is never re-imported until readmitted in the import preview.
// After store.DeletedRetention the daily privacy job purges automatically (game.Engine.PurgeDeleted).

// canManageDeletion: may the principal delete/restore/purge this account?
func canManageDeletion(p auth.Principal, u store.User) error {
	if u.ID == p.UserID {
		return errStatus(http.StatusBadRequest, "cannot_delete_self")
	}
	if store.IsAdminRole(u.Role) && !p.IsSuperAdmin() {
		return errStatus(http.StatusForbidden, "role_not_allowed")
	}
	if u.Guest {
		return errStatus(http.StatusBadRequest, "guest")
	}
	return nil
}

// afterUserDeleted: after the commit of a soft delete – end sessions/WebSockets, take the person off the
// leaderboards, refresh the directory cache and repair the question of the day.
func (s *Server) afterUserDeleted(ctx context.Context, tenantID, id uuid.UUID) {
	s.userMu.Lock()
	delete(s.activeCache, id)
	s.userMu.Unlock()
	s.Sessions.DestroyUser(ctx, id)
	if s.Board != nil {
		s.Board.SetHidden(ctx, tenantID, true, id)
	}
	s.afterPeopleChange(ctx, tenantID)
}

// afterPeopleChange: directory cache + question of the day after people appeared/disappeared.
func (s *Server) afterPeopleChange(ctx context.Context, tenantID uuid.UUID) {
	s.Engine.InvalidateDirectory(tenantID)
	if err := s.Engine.RepairQotD(ctx, tenantID); err != nil {
		slog.WarnContext(ctx, "qotd repair", "tenant", tenantID, "err", err)
	}
}

// deletionTarget parses {id} and loads the managed tenant.
func (s *Server) deletionTarget(w http.ResponseWriter, r *http.Request) (store.Tenant, uuid.UUID, bool) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return t, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return t, uuid.Nil, false
	}
	return t, id, true
}

// requireConfirm: final purges need {"confirm": true} (the UI asks the admin to type the name).
func requireConfirm(w http.ResponseWriter, r *http.Request) bool {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &in); err != nil || !in.Confirm {
		writeErr(w, 400, "confirm_required")
		return false
	}
	return true
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.deletionTarget(w, r)
	if !ok {
		return
	}
	p := principal(r)
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUser(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if err := canManageDeletion(p, u); err != nil {
			return err
		}
		if u.DeletedAt != nil {
			return errStatus(http.StatusConflict, "already_deleted")
		}
		if err := store.SoftDeleteUser(r.Context(), tx, id, &p.UserID); err != nil {
			return err
		}
		if t.IsFamily() { // the linked person goes with the login (link kept for the restore)
			if fp, err := store.GetFamilyPersonByUser(r.Context(), tx, id); err == nil {
				return store.SoftDeleteFamilyPerson(r.Context(), tx, fp.ID, &p.UserID, false)
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.afterUserDeleted(r.Context(), t.ID, id)
	slog.InfoContext(r.Context(), "audit: person deleted", "tenant", t.ID, "by", p.UserID, "user", id, "critical", true)
	writeJSON(w, 200, map[string]any{"ok": true, "purgeAt": store.PurgeAt(time.Now())})
}

func (s *Server) adminRestoreUser(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.deletionTarget(w, r)
	if !ok {
		return
	}
	p := principal(r)
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUser(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if err := canManageDeletion(p, u); err != nil {
			return err
		}
		if u.DeletedAt == nil {
			return store.ErrNotDeleted
		}
		if err := plans.CheckRestore(r.Context(), tx, t, u); err != nil {
			return err
		}
		if err := store.RestoreUser(r.Context(), tx, id); err != nil {
			return err
		}
		if t.IsFamily() {
			return restoreLinkedPerson(r.Context(), tx, id)
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.Board != nil {
		s.Board.SetHidden(r.Context(), t.ID, false, id) // leaderboards are rebuilt with the person
	}
	s.afterPeopleChange(r.Context(), t.ID)
	slog.InfoContext(r.Context(), "audit: person restored", "tenant", t.Slug, "by", p.UserID, "user", id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// restoreLinkedPerson: family tenants – the soft-deleted person linked to a restored login comes back too.
func restoreLinkedPerson(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	var pid uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM family_persons WHERE user_id=$1 AND deleted_at IS NOT NULL`, userID).Scan(&pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return store.RestoreFamilyPerson(ctx, tx, pid)
}

func (s *Server) adminPurgeUser(w http.ResponseWriter, r *http.Request) {
	t, id, ok := s.deletionTarget(w, r)
	if !ok || !requireConfirm(w, r) {
		return
	}
	p := principal(r)
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		u, err := store.GetUser(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if err := canManageDeletion(p, u); err != nil {
			return err
		}
		if u.DeletedAt == nil {
			return store.ErrNotDeleted // only soft-deleted accounts are purged
		}
		return nil
	})
	if err == nil {
		_, err = s.Engine.PurgeDeletedUser(r.Context(), t.ID, id)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: person purged", "tenant", t.ID, "by", p.UserID, "user", id, "critical", true)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- family persons ----

// adminDeletedFamilyPersons: GET /api/admin/family/deleted – the "deleted" list of Admin → Family.
func (s *Server) adminDeletedFamilyPersons(w http.ResponseWriter, r *http.Request) {
	t, ok := s.familyTenant(w, r, true)
	if !ok {
		return
	}
	var list []store.DeletedFamilyPerson
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		list, err = store.ListDeletedFamilyPersons(r.Context(), tx)
		return err
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		out = append(out, map[string]any{"id": p.ID, "name": p.DisplayName(), "kind": p.Kind, "photo": p.PhotoKey,
			"birthDate": family.PDateString(p.Birth), "birthPrecision": family.PDatePrecision(p.Birth), "hasLogin": p.UserID != nil, "deletedAt": p.DeletedAt,
			"purgeAt": store.PurgeAt(p.DeletedAt), "deletedBy": p.ByName})
	}
	writeJSON(w, 200, map[string]any{"persons": out, "retentionDays": int(store.DeletedRetention.Hours() / 24)})
}

func (s *Server) adminRestoreFamilyPerson(w http.ResponseWriter, r *http.Request) {
	t, ok := s.familyTenant(w, r, true)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	pr := principal(r)
	var account *uuid.UUID
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		fp, err := store.GetDeletedFamilyPerson(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if fp.UserID != nil {
			u, err := store.GetUser(r.Context(), tx, *fp.UserID)
			if err != nil {
				return err
			}
			if u.DeletedAt != nil { // deleted together → restored together
				if err := canManageDeletion(pr, u); err != nil {
					return err
				}
				if err := plans.CheckRestore(r.Context(), tx, t, u); err != nil {
					return err
				}
				if err := store.RestoreUser(r.Context(), tx, u.ID); err != nil {
					return err
				}
				account = &u.ID
			}
		} else if err := plans.CheckNewObject(r.Context(), tx, t); err != nil {
			return err
		}
		return store.RestoreFamilyPerson(r.Context(), tx, id)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if account != nil && s.Board != nil {
		s.Board.SetHidden(r.Context(), t.ID, false, *account)
	}
	s.afterPeopleChange(r.Context(), t.ID)
	slog.InfoContext(r.Context(), "audit: family person restored", "tenant", t.Slug, "by", pr.UserID, "person", id, "account", account)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) adminPurgeFamilyPerson(w http.ResponseWriter, r *http.Request) {
	t, ok := s.familyTenant(w, r, true)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if !requireConfirm(w, r) {
		return
	}
	pr := principal(r)
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		fp, err := store.GetDeletedFamilyPerson(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if fp.UserID != nil {
			if u, err := store.GetUser(r.Context(), tx, *fp.UserID); err == nil && u.DeletedAt != nil {
				return canManageDeletion(pr, u)
			}
		}
		return nil
	})
	var account *uuid.UUID
	if err == nil {
		account, err = s.Engine.PurgeDeletedFamilyPerson(r.Context(), t.ID, id)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: family person purged", "tenant", t.ID, "by", pr.UserID, "person", id, "account", account,
		"critical", true)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
