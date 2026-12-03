package game

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// InactivePurgeAfter: game data of deactivated accounts is deleted if the last activity was more than
// four weeks ago (daily job, see jobs.KindPrivacyCleanup).
const InactivePurgeAfter = 28 * 24 * time.Hour

// AnswerRetention: individual answers are deleted after 30 days, old point entries aggregated.
const AnswerRetention = 30 * 24 * time.Hour

// CleanupAnswers deletes answers older than AnswerRetention, aggregates old point entries and deletes question
// reports resolved more than ReportRetention ago.
func (e *Engine) CleanupAnswers(ctx context.Context, tenantID uuid.UUID, now time.Time) (instances, ledger int64, err error) {
	before := now.Add(-AnswerRetention)
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if instances, err = store.DeleteOldInstances(ctx, tx, before); err != nil {
			return err
		}
		if _, err = store.DeleteOldDuels(ctx, tx, before); err != nil { // live duels incl. their answers
			return err
		}
		if ledger, err = store.CompactLedger(ctx, tx, before); err != nil {
			return err
		}
		// personal questions of the day (family visibility filter): only today's is ever used
		if _, err = store.DeleteOldPersonalQotD(ctx, tx, now.AddDate(0, 0, -2)); err != nil {
			return err
		}
		// resolved question reports (reporter, comment) are deleted ReportRetention after their resolution
		_, err = store.DeleteOldResolvedReports(ctx, tx, now.Add(-ReportRetention))
		return err
	})
	return instances, ledger, err
}

// PurgeGameData deletes the people's game data in its own transaction (store.PurgeGameData) and
// then cleans up leaderboards and caches.
func (e *Engine) PurgeGameData(ctx context.Context, tenantID uuid.UUID, ids ...uuid.UUID) (int64, error) {
	var rows int64
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		for _, id := range ids {
			n, err := store.PurgeGameData(ctx, tx, id)
			if err != nil {
				return err
			}
			rows += n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	e.AfterPurge(ctx, tenantID, ids...)
	return rows, nil
}

// AfterPurge: after the commit of a transaction with store.PurgeGameData – remove people from the Redis leaderboards
// and discard the learning trainer cache.
func (e *Engine) AfterPurge(ctx context.Context, tenantID uuid.UUID, ids ...uuid.UUID) {
	for _, id := range ids {
		e.trainer.drop(id)
	}
	if e.Board != nil {
		e.Board.Remove(ctx, tenantID, ids...)
	}
}

// CleanupInactive deletes the game data of deactivated accounts (last activity > 4 weeks ago) as well as
// remaining data of opted-out accounts. Accounts, roles and credentials stay untouched.
func (e *Engine) CleanupInactive(ctx context.Context, tenantID uuid.UUID, now time.Time) (users int, rows int64, err error) {
	var ids []uuid.UUID
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		ids, err = store.PurgeCandidates(ctx, tx, now.Add(-InactivePurgeAfter))
		return err
	})
	if err != nil || len(ids) == 0 {
		return 0, 0, err
	}
	rows, err = e.PurgeGameData(ctx, tenantID, ids...)
	return len(ids), rows, err
}

// ClearTrainerCache: tenant's learning trainer disabled (data deleted) – discard all cache entries.
func (e *Engine) ClearTrainerCache() {
	e.trainer.mu.Lock()
	clear(e.trainer.m)
	e.trainer.mu.Unlock()
}

// GuestRetention: demo guests are deleted (incl. all game data) after 7 days without activity.
const GuestRetention = 7 * 24 * time.Hour

// CleanupGuests deletes guests of a tenant whose last activity is older than GuestRetention: first their game
// data (store.PurgeGameData, leaderboards/caches), then the users row itself (own questions cascade).
func (e *Engine) CleanupGuests(ctx context.Context, tenantID uuid.UUID, now time.Time) (int, error) {
	var ids []uuid.UUID
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if ids, err = store.StaleGuests(ctx, tx, now.Add(-GuestRetention)); err != nil || len(ids) == 0 {
			return err
		}
		for _, id := range ids {
			if _, err := store.PurgeGameData(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = store.DeleteUsers(ctx, tx, ids)
		return err
	})
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	e.AfterPurge(ctx, tenantID, ids...)
	return len(ids), nil
}

// DemoGuestGrace: extra time after a demo guest's session end (auth.DemoSessionAge after the creation) before the
// account is purged – lets a request that started just before the end finish.
const DemoGuestGrace = 2 * time.Minute

// DemoGuestCleanup: what CleanupExpiredGuests removed.
type DemoGuestCleanup struct {
	Guests    int
	Questions int64
	Files     int
}

// CleanupExpiredGuests purges the demo guests of a demo tenant whose session has ended (created more than
// auth.DemoSessionAge + DemoGuestGrace ago; guests have no credentials, so they can never sign in again): their
// questions and suggestions, all game data, the account itself, and the files they uploaded (question images,
// chat photos). No-op for other tenants.
func (e *Engine) CleanupExpiredGuests(ctx context.Context, t store.Tenant, now time.Time) (DemoGuestCleanup, error) {
	var rep DemoGuestCleanup
	if !t.Settings.Demo {
		return rep, nil
	}
	var ids []uuid.UUID
	var keys []string
	err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var err error
		if ids, err = store.GuestsCreatedBefore(ctx, tx, now.Add(-auth.DemoSessionAge-DemoGuestGrace)); err != nil || len(ids) == 0 {
			return err
		}
		if keys, err = store.QuestionUploadsOf(ctx, tx, ids); err != nil {
			return err
		}
		if rep.Questions, err = store.DeleteQuestionsOf(ctx, tx, ids); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := store.PurgeGameData(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = store.DeleteUsers(ctx, tx, ids)
		return err
	})
	if err != nil || len(ids) == 0 {
		return rep, err
	}
	rep.Guests = len(ids)
	e.AfterPurge(ctx, t.ID, ids...)
	if e.Storage == nil {
		return rep, nil
	}
	// question images of the deleted questions – unless another question still uses the same file
	if len(keys) > 0 {
		refs, err := store.ReferencedUploads(ctx, e.DB.Sys, t.ID, keys)
		if err != nil {
			return rep, err
		}
		for _, k := range keys {
			if refs[k] {
				continue
			}
			if e.Storage.Delete(ctx, k) == nil {
				rep.Files++
			}
			_ = e.Storage.Delete(ctx, storage.UploadOriginalKey(k))
			_ = e.Storage.Delete(ctx, storage.UploadEditKey(k))
		}
	}
	// chat photos the guests uploaded (stored per account)
	if l, ok := e.Storage.(storage.Lister); ok {
		for _, id := range ids {
			objs, err := l.List(ctx, storage.ChatUserPrefix(t.ID, id))
			if err != nil {
				return rep, err
			}
			for _, o := range objs {
				if e.Storage.Delete(ctx, o.Key) == nil {
					rep.Files++
				}
			}
		}
	}
	return rep, nil
}
