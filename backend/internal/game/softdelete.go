package game

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Final purge of soft-deleted people (see store/softdelete.go): manual ("delete permanently" in the admin area)
// or automatic after store.DeletedRetention (daily privacy job, PurgeDeleted).

// PurgeDeletedUser deletes a soft-deleted account for good in its own transaction (store.PurgeDeletedUser), then
// its photo files, leaderboard entries and caches. store.ErrNotDeleted for live accounts.
func (e *Engine) PurgeDeletedUser(ctx context.Context, tenantID, id uuid.UUID) (store.UserPurge, error) {
	var res store.UserPurge
	var photos []string
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if res, err = store.PurgeDeletedUser(ctx, tx, tenantID, id); err != nil {
			return err
		}
		photos, err = unreferencedPhotos(ctx, tx, tenantID, res.Photos)
		return err
	})
	if err != nil {
		return res, err
	}
	e.deletePhotos(ctx, photos)
	e.AfterPurge(ctx, tenantID, id)
	e.InvalidateDirectory(tenantID)
	return res, nil
}

// PurgeDeletedFamilyPerson deletes a soft-deleted family person for good. A person whose linked login is
// soft-deleted too goes together with that account (PurgeDeletedUser). Returns the purged user id, if any.
func (e *Engine) PurgeDeletedFamilyPerson(ctx context.Context, tenantID, id uuid.UUID) (*uuid.UUID, error) {
	var userID *uuid.UUID
	var photos []string
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		p, err := store.GetDeletedFamilyPerson(ctx, tx, id)
		if err != nil {
			return err
		}
		if p.UserID != nil {
			if u, err := store.GetUser(ctx, tx, *p.UserID); err == nil && u.DeletedAt != nil {
				userID = p.UserID
				return nil // purged below together with the account
			}
		}
		photo, err := store.PurgeDeletedFamilyPerson(ctx, tx, id)
		if err != nil {
			return err
		}
		if photo != nil {
			photos, err = unreferencedPhotos(ctx, tx, tenantID, []string{*photo})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if userID != nil {
		_, err := e.PurgeDeletedUser(ctx, tenantID, *userID)
		return userID, err
	}
	e.deletePhotos(ctx, photos)
	e.InvalidateDirectory(tenantID)
	return nil, nil
}

// PurgeDeleted: daily auto purge of people soft-deleted more than store.DeletedRetention ago.
func (e *Engine) PurgeDeleted(ctx context.Context, tenantID uuid.UUID, now time.Time) (users, persons int, err error) {
	cutoff := now.Add(-store.DeletedRetention)
	var uids, pids []uuid.UUID
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if uids, err = store.DeletedUsersBefore(ctx, tx, cutoff); err != nil {
			return err
		}
		pids, err = store.DeletedFamilyPersonsBefore(ctx, tx, cutoff)
		return err
	}); err != nil {
		return 0, 0, err
	}
	for _, id := range uids {
		res, err := e.PurgeDeletedUser(ctx, tenantID, id)
		if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrNotDeleted) {
			return users, persons, err
		}
		if err == nil {
			users++
			if res.PersonID != nil {
				persons++
			}
		}
	}
	for _, id := range pids {
		uid, err := e.PurgeDeletedFamilyPerson(ctx, tenantID, id)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNotDeleted) {
			continue // already purged with its account above
		}
		if err != nil {
			return users, persons, err
		}
		persons++
		if uid != nil {
			users++
		}
	}
	if users > 0 || persons > 0 {
		slog.Info("audit: deleted people purged", "tenant", tenantID, "users", users, "persons", persons, "auto", true, "critical", true)
	}
	return users, persons, nil
}

// unreferencedPhotos: the tenant's photo keys among keys that no user/person references any more (shared keys,
// e.g. a family photo mirrored to the login, are deleted only once nobody uses them).
func unreferencedPhotos(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, keys []string) ([]string, error) {
	out := []string{}
	for _, k := range keys {
		if !strings.HasPrefix(k, tenantID.String()+"/photos/") {
			continue
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE photo_key=$1 OR overrides->>'photoKey'=$1
			OR imported->>'photoKey'=$1) OR EXISTS (SELECT 1 FROM family_persons WHERE photo_key=$1)`, k).Scan(&used); err != nil {
			return nil, err
		}
		if !used {
			out = append(out, k)
		}
	}
	return out, nil
}

func (e *Engine) deletePhotos(ctx context.Context, keys []string) {
	if e.Storage == nil {
		return
	}
	for _, k := range keys {
		if err := storage.DeletePhoto(ctx, e.Storage, k); err != nil {
			slog.Debug("purge photo delete", "key", k, "err", err)
		}
	}
}
