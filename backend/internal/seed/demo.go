package seed

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// DemoDirectorySize: fictional colleagues generated for a demo tenant ("Generate demo data").
const DemoDirectorySize = 120

// demoEmailDomain: RFC 2606 example domain – the fictional colleagues' addresses never reach anybody.
const demoEmailDomain = "example.com"

// GenerateDemoDirectory replaces the fictional colleagues of a demo tenant: deletes the previously generated
// people (entra_oid "demo-…", incl. photos and all data about them) and creates n new ones with departments,
// titles, managers, locations, hire dates, portraits (embedded AI-generated faces) and a few own
// questions. Guests and all other accounts stay untouched. Re-runnable.
func GenerateDemoDirectory(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant, n int) (int, error) {
	var photos []string
	err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		ids, ph, err := store.DemoDirectoryUsers(ctx, tx)
		if err != nil {
			return err
		}
		photos = ph
		for _, id := range ids {
			if _, err := store.PurgeGameData(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = store.DeleteUsers(ctx, tx, ids)
		return err
	})
	if err != nil {
		return 0, err
	}
	for _, key := range photos {
		_ = storage.DeletePhoto(ctx, st, key) // incl. original + crop sidecar
	}
	// plan: only as many new people as the object limit still allows
	maxPeople := 0
	if err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		b, err := plans.NewObjectBudget(ctx, tx, t)
		if err == nil && b.Remaining() >= 0 {
			maxPeople = b.Remaining()
		}
		return err
	}); err != nil {
		return 0, err
	}
	if maxPeople == 0 && plans.Effective(t).Objects != nil {
		return 0, plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
	}
	now := time.Now()
	rng := rand.New(rand.NewPCG(uint64(now.UnixNano()), uint64(now.Unix())))
	// createOrg rounds department sizes down (≈ 10 % fewer people than requested) – compensate
	people, err := createOrg(ctx, d, st, t, deptsDE, locationsDE, n+n/10, demoEmailDomain, rng,
		orgOpts{photos: true, oidPrefix: store.DemoDirectoryOIDPrefix, demoDirectory: true, maxPeople: maxPeople})
	if err != nil {
		return 0, err
	}
	if len(people) > len(seedQuestionsList)+1 {
		if err := seedQuestions(ctx, d, t, people, rng); err != nil {
			return len(people), err
		}
	}
	slog.Info("demo directory generated", "tenant", t.Slug, "people", len(people), "oldPhotosDeleted", len(photos))
	return len(people), nil
}
