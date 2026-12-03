package game_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

func planAIEngine(t *testing.T) (*game.Engine, *db.DB, *redis.Client) {
	t.Helper()
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS set")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("no Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := game.NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)
	eng.RDB = rdb
	return eng, d, rdb
}

func planTenant(t *testing.T, d *db.DB, rdb *redis.Client, plan string, override *int, demo bool) store.Tenant {
	t.Helper()
	ctx := context.Background()
	slug := "aip-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Plan: plan, AIMonthlyOverride: override,
		Settings: store.TenantSettings{Demo: demo}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID)
		rdb.Del(ctx, game.AIMonthKey(tn.ID, time.Now(), tn.Location()))
	})
	return tn
}

// charge n times; returns the number of successful charges and the first quota error.
func chargeN(t *testing.T, eng *game.Engine, tn store.Tenant, s ai.Settings, n int) (int, *game.AIQuotaError) {
	t.Helper()
	ok := 0
	for i := 0; i < n; i++ {
		_, err := eng.ChargeAI(context.Background(), tn, s, uuid.New()) // new person each time: daily quota never hits
		var qe game.AIQuotaError
		if errors.As(err, &qe) {
			return ok, &qe
		} else if err != nil {
			t.Fatal(err)
		}
		ok++
	}
	return ok, nil
}

// TestAIMonthlyPlanQuota: tenant-wide monthly counter per plan, super admin override, refund, daily quota as
// additional guard, demo pool interplay (stricter wins).
func TestAIMonthlyPlanQuota(t *testing.T) {
	eng, d, rdb := planAIEngine(t)
	ctx := context.Background()
	s := ai.Settings{DailyLimit: 1000}

	// free: 50 per month across all people
	free := planTenant(t, d, rdb, "free", nil, false)
	if ok, qe := chargeN(t, eng, free, s, 60); ok != 50 || qe == nil || !qe.Monthly || qe.Limit != 50 || !qe.ToReview() ||
		qe.ReviewReason() != game.ReasonPlanAIQuota {
		t.Fatalf("free: %d %+v", ok, qe)
	}
	if eng.AIMonthUsed(ctx, free) != 50 {
		t.Errorf("used %d", eng.AIMonthUsed(ctx, free))
	}

	// override 3 (lower than the plan default) and refunds give the request back
	three := 3
	ov := planTenant(t, d, rdb, "pro", &three, false)
	refund, err := eng.ChargeAI(ctx, ov, s, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	refund()
	if ok, qe := chargeN(t, eng, ov, s, 5); ok != 3 || qe == nil || !qe.Monthly {
		t.Fatalf("override: %d %+v", ok, qe)
	}
	want := time.Date(time.Now().In(ov.Location()).Year(), time.Now().In(ov.Location()).Month()+1, 1, 0, 0, 0, 0, ov.Location())
	if _, qe := chargeN(t, eng, ov, s, 1); qe == nil || !qe.ResetAt.Equal(want) {
		t.Errorf("monthly reset: %+v, want %s", qe, want)
	}

	// daily per-person quota stays an additional guard (and doesn't consume the monthly quota when refused)
	daily := planTenant(t, d, rdb, "unlimited", nil, false)
	uid := uuid.New()
	for i := 0; i < 2; i++ {
		_, err := eng.ChargeAI(ctx, daily, ai.Settings{DailyLimit: 1}, uid)
		var qe game.AIQuotaError
		if i == 1 && (!errors.As(err, &qe) || qe.Monthly || qe.Pool) {
			t.Fatalf("daily guard: %v", err)
		}
	}
	rdb.Del(ctx, game.AIDayKey(uid, time.Now(), daily.Location()))
	if used := eng.AIMonthUsed(ctx, daily); used != 1 {
		t.Errorf("refused daily request must be refunded monthly: %d", used)
	}

	// demo tenant: shared pool of 25 vs. monthly plan quota – the stricter one applies
	demo := planTenant(t, d, rdb, "free", nil, true) // pool 25 < free 50
	if ok, qe := chargeN(t, eng, demo, s, 30); ok != game.DemoAIPool || qe == nil || !qe.Pool {
		t.Fatalf("demo pool: %d %+v", ok, qe)
	}
	if used := eng.AIMonthUsed(ctx, demo); used != game.DemoAIPool {
		t.Errorf("pool refusal must not consume the monthly quota: %d", used)
	}
	ten := 10
	demo2 := planTenant(t, d, rdb, "free", &ten, true) // override 10 < pool 25
	if ok, qe := chargeN(t, eng, demo2, s, 30); ok != 10 || qe == nil || !qe.Monthly {
		t.Fatalf("demo monthly: %d %+v", ok, qe)
	}
	if n, _ := store.DemoAIUsed(ctx, d.Sys, demo2.ID); n != 10 {
		t.Errorf("monthly refusal must refund the pool: %d", n)
	}
}
