package game

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Inferred genders (users.gender_inferred, company edition) are refreshed after directory changes: synchronously
// by the import jobs (AfterDirectoryChange), hourly by the lifecycle job, on API start for all tenants (backfill)
// and – with AsyncGenders – shortly after every InvalidateDirectory (manual add, profile edit, overrides, demo
// seed …). Readers compute a stale value on the fly anyway (store.InferredGender), so a delay is harmless.

// RefreshGenders recomputes the inferred genders of a company tenant whose names changed.
func (e *Engine) RefreshGenders(ctx context.Context, tenantID uuid.UUID) (int, error) {
	if fam, err := e.isFamily(ctx, tenantID); err != nil || fam {
		return 0, err
	}
	var n int
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		n, err = store.RefreshInferredGenders(ctx, tx)
		return err
	})
	return n, err
}

// BackfillGenders: RefreshGenders for all tenants (API start).
func (e *Engine) BackfillGenders(ctx context.Context) {
	tenants, err := store.ListTenants(ctx, e.DB.Sys)
	if err != nil {
		slog.Warn("gender backfill", "err", err)
		return
	}
	total := 0
	for _, t := range tenants {
		n, err := e.RefreshGenders(ctx, t.ID)
		if err != nil {
			slog.Warn("gender backfill", "tenant", t.Slug, "err", err)
			continue
		}
		total += n
	}
	if total > 0 {
		slog.Info("gender backfill", "users", total)
	}
}

var genderPending sync.Map // tenant id → struct{} (debounce of the async refresh)

// refreshGendersSoon: debounced asynchronous RefreshGenders (after the caller's transaction committed).
func (e *Engine) refreshGendersSoon(tenantID uuid.UUID) {
	if _, busy := genderPending.LoadOrStore(tenantID, struct{}{}); busy {
		return
	}
	go func() {
		time.Sleep(2 * time.Second)
		genderPending.Delete(tenantID)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if n, err := e.RefreshGenders(ctx, tenantID); err != nil {
			slog.Debug("gender refresh", "tenant", tenantID, "err", err)
		} else if n > 0 {
			e.InvalidateDirectoryOnly(tenantID)
		}
	}()
}
