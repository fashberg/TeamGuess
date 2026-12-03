package game

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/store"
)

func TestAIDayKeyAndReset(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	user := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	// 23:30 UTC on 24.10. is already 25.10. in Berlin (01:30 CEST)
	now := time.Date(2026, 10, 24, 23, 30, 0, 0, time.UTC)
	if got := AIDayKey(user, now, berlin); got != "aiq:"+user.String()+":20261025" {
		t.Fatalf("day key must use tenant timezone: %s", got)
	}
	if got := AIDayKey(user, now, time.UTC); got != "aiq:"+user.String()+":20261024" {
		t.Fatalf("got %s", got)
	}
	// DST change: the night to 25.10.2026 has 25 hours; reset is still local midnight
	reset := NextAIReset(time.Date(2026, 10, 24, 12, 0, 0, 0, berlin), berlin)
	if want := time.Date(2026, 10, 25, 0, 0, 0, 0, berlin); !reset.Equal(want) {
		t.Fatalf("reset %v want %v", reset, want)
	}
	reset = NextAIReset(time.Date(2026, 10, 25, 12, 0, 0, 0, berlin), berlin)
	if reset.Format(time.RFC3339) != "2026-10-26T00:00:00+01:00" {
		t.Fatalf("reset after DST change: %v", reset.Format(time.RFC3339))
	}
}

func TestAILimit(t *testing.T) {
	if AILimit(ai.Settings{}) != AIDailyLimit {
		t.Fatal("default limit expected")
	}
	if AILimit(ai.Settings{DailyLimit: 3}) != 3 {
		t.Fatal("tenant limit expected")
	}
}

func TestChargeAI(t *testing.T) {
	ctx := context.Background()
	if _, err := (&Engine{}).ChargeAI(ctx, store.Tenant{}, ai.Settings{}, uuid.New()); err != nil {
		t.Fatal("without redis there is no limit")
	}
	opt, err := redis.ParseURL(config.Load().RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("kein Redis: %v", err)
	}
	e := &Engine{RDB: rdb}
	tn, s, user := store.Tenant{}, ai.Settings{DailyLimit: 2}, uuid.New()
	used := func() int { n, _ := rdb.Get(ctx, AIDayKey(user, time.Now(), tn.Location())).Int(); return n }
	defer rdb.Del(ctx, AIDayKey(user, time.Now(), tn.Location()))
	if _, err := e.ChargeAI(ctx, tn, s, user); err != nil {
		t.Fatal(err)
	}
	refund, err := e.ChargeAI(ctx, tn, s, user)
	if err != nil {
		t.Fatal(err)
	}
	var qe AIQuotaError
	if _, err := e.ChargeAI(ctx, tn, s, user); !errors.As(err, &qe) || qe.Limit != 2 || !qe.ResetAt.After(time.Now()) {
		t.Fatalf("quota error expected, got %v", err)
	}
	if n := used(); n != 2 {
		t.Fatalf("rejected call must not be counted: %d", n)
	}
	refund()
	if n := used(); n != 1 {
		t.Fatalf("refund expected: %d", n)
	}
	if ttl := rdb.TTL(ctx, AIDayKey(user, time.Now(), tn.Location())).Val(); ttl <= 0 || ttl > 48*time.Hour {
		t.Fatalf("ttl %v", ttl)
	}
}
