package game

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// AIDailyLimit: AI requests (provider calls) per employee and calendar day (tenant's local time).
// Live translation = 1, moderation of a question = 1. Admin actions don't count.
const AIDailyLimit = 25

// ReasonAIQuota: question stays pending until the creator's daily quota is free again.
const ReasonAIQuota = "ai_quota"

// DemoAIPool: AI requests a demo tenant gets per day – one pool shared by all guests. The nightly demo reset
// (api demo_reset.go) refills it; when it is used up, AI features are unavailable in the tenant until then (or until
// a super admin resets the pool).
const DemoAIPool = 25

// DemoAIPerAccount: AI requests one account (guest) may take from the demo pool per day, so a single visitor can't
// drain the shared pool for everybody.
const DemoAIPerAccount = 5

// ReasonDemoAIPool: demo tenant's shared AI pool is used up → the question goes to manual review.
const ReasonDemoAIPool = "demo_ai_pool"

// ReasonPlanAIQuota: the tenant's monthly AI requests (plan) are used up → the question goes to manual review.
const ReasonPlanAIQuota = "plan_ai_quota"

// AIQuotaError: daily quota exhausted; ResetAt is the next midnight (tenant's local time).
// Pool: the demo tenant's shared pool is used up (no automatic reset, ResetAt is zero).
// Monthly: the tenant's monthly plan quota is used up; ResetAt is the first of the next month.
type AIQuotaError struct {
	Limit   int
	ResetAt time.Time
	Pool    bool
	Monthly bool
}

// ToReview: exhausted for longer than a day (demo pool, monthly plan quota) → questions go to manual review
// instead of waiting for the next day.
func (e AIQuotaError) ToReview() bool { return e.Pool || e.Monthly }

// ReviewReason: status reason for questions moved to manual review (only meaningful if ToReview).
func (e AIQuotaError) ReviewReason() string {
	if e.Pool {
		return ReasonDemoAIPool
	}
	return ReasonPlanAIQuota
}

func (e AIQuotaError) Error() string { return "ai_quota" }

// AIQuota is the quota state for GET /api/me (demo tenants: the shared pool of the day).
type AIQuota struct {
	Used    int       `json:"used"`
	Limit   int       `json:"limit"`
	ResetAt time.Time `json:"resetAt"`
	Pool    bool      `json:"pool,omitempty"` // demo tenant: shared pool of all guests, no reset (ResetAt zero)
}

// AILimit returns the daily limit from the effective AI settings (dailyLimit, 0 = default).
func AILimit(s ai.Settings) int {
	if s.DailyLimit > 0 {
		return s.DailyLimit
	}
	return AIDailyLimit
}

// AIDayKey: Redis key of the counter, e.g. "aiq:<user>:20261024" (calendar day in loc).
func AIDayKey(userID uuid.UUID, now time.Time, loc *time.Location) string {
	return fmt.Sprintf("aiq:%s:%s", userID, now.In(loc).Format("20060102"))
}

// AIMonthKey: Redis key of the tenant-wide monthly counter, e.g. "aim:<tenant>:202610" (calendar month in loc).
func AIMonthKey(tenantID uuid.UUID, now time.Time, loc *time.Location) string {
	return fmt.Sprintf("aim:%s:%s", tenantID, now.In(loc).Format("200601"))
}

// NextAIMonth: first of the next month, midnight in loc.
func NextAIMonth(now time.Time, loc *time.Location) time.Time {
	l := now.In(loc)
	return time.Date(l.Year(), l.Month()+1, 1, 0, 0, 0, 0, loc)
}

// AIMonthUsed: the tenant's AI requests in the current calendar month (without Redis: 0).
func (e *Engine) AIMonthUsed(ctx context.Context, t store.Tenant) int {
	if e.RDB == nil {
		return 0
	}
	n, _ := e.RDB.Get(ctx, AIMonthKey(t.ID, time.Now(), t.Location())).Int()
	return n
}

// NextAIReset: next midnight in loc (DST-safe via time.Date).
func NextAIReset(now time.Time, loc *time.Location) time.Time {
	l := now.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, loc)
}

// GetAIQuota reads the current state (without Redis: 0 used).
func (e *Engine) GetAIQuota(ctx context.Context, t store.Tenant, userID uuid.UUID) AIQuota {
	if t.Settings.Demo {
		q := AIQuota{Limit: DemoAIPool, Pool: true}
		q.Used, _ = store.DemoAIUsed(ctx, e.DB.Sys, t.ID)
		return q
	}
	now, loc := time.Now(), t.Location()
	q := AIQuota{Limit: AILimit(e.AISettings(ctx, t)), ResetAt: NextAIReset(now, loc)}
	if e.RDB != nil {
		q.Used, _ = e.RDB.Get(ctx, AIDayKey(userID, now, loc)).Int()
	}
	return q
}

// ChargeAI charges one AI request. If the quota is exhausted, nothing is charged and
// AIQuotaError is returned. refund reverts the charge (e.g. if the provider call fails).
// s are the tenant's effective AI settings (limit). Redis errors don't block (fail-open).
//
// Every request is also charged against the tenant-wide monthly plan quota (plans.Limits.AIMonthly); the
// stricter of both applies. Demo tenants charge their shared pool instead of the daily quota (plus the monthly
// plan quota).
func (e *Engine) ChargeAI(ctx context.Context, t store.Tenant, s ai.Settings, userID uuid.UUID) (refund func(), err error) {
	noop := func() {}
	refundMonth, err := e.chargeMonthly(ctx, t)
	if err != nil {
		return noop, err
	}
	var refundRest func()
	if t.Settings.Demo {
		refundRest, err = e.chargeDemoPool(ctx, t, userID)
	} else {
		refundRest, err = e.chargeDaily(ctx, t, s, userID)
	}
	if err != nil {
		refundMonth()
		return noop, err
	}
	return func() { refundRest(); refundMonth() }, nil
}

// chargeMonthly charges the tenant-wide monthly plan quota (Redis, fail-open like the daily quota).
func (e *Engine) chargeMonthly(ctx context.Context, t store.Tenant) (refund func(), err error) {
	noop := func() {}
	if e.RDB == nil {
		return noop, nil
	}
	now, loc := time.Now(), t.Location()
	key, limit := AIMonthKey(t.ID, now, loc), plans.Effective(t).AIMonthly
	var incr *redis.IntCmd
	if _, err := e.RDB.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, key)
		p.Expire(ctx, key, 40*24*time.Hour)
		return nil
	}); err != nil {
		slog.Warn("ai monthly quota", "err", err)
		return noop, nil
	}
	refund = func() { e.RDB.Decr(context.WithoutCancel(ctx), key) }
	if incr.Val() > int64(limit) {
		refund()
		return noop, AIQuotaError{Limit: limit, ResetAt: NextAIMonth(now, loc), Monthly: true}
	}
	return refund, nil
}

// chargeDaily charges the person's daily quota.
func (e *Engine) chargeDaily(ctx context.Context, t store.Tenant, s ai.Settings, userID uuid.UUID) (refund func(), err error) {
	noop := func() {}
	if e.RDB == nil {
		return noop, nil
	}
	now, loc := time.Now(), t.Location()
	key, limit := AIDayKey(userID, now, loc), AILimit(s)
	var incr *redis.IntCmd
	if _, err := e.RDB.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, key)
		p.Expire(ctx, key, 48*time.Hour)
		return nil
	}); err != nil {
		slog.Warn("ai quota", "err", err)
		return noop, nil
	}
	refund = func() { e.RDB.Decr(context.WithoutCancel(ctx), key) }
	if incr.Val() > int64(limit) {
		refund()
		return noop, AIQuotaError{Limit: limit, ResetAt: NextAIReset(now, loc)}
	}
	return refund, nil
}

// chargeDemoPool charges one request against the account's demo share (DemoAIPerAccount per day, Redis; skipped
// for uuid.Nil = system/staff work and without Redis) and then the demo tenant's shared pool (Postgres, atomic). Unlike the normal
// quotas this fails closed: demo tenants are public, so an AI call is only made when the charge succeeded.
func (e *Engine) chargeDemoPool(ctx context.Context, t store.Tenant, userID uuid.UUID) (refund func(), err error) {
	noop := func() {}
	refundUser := noop
	if userID != uuid.Nil && e.RDB != nil { // without Redis (tests): the pool alone
		key := fmt.Sprintf("aiqdemo:%s:%s", userID, time.Now().In(t.Location()).Format("20060102"))
		var incr *redis.IntCmd
		if _, err := e.RDB.TxPipelined(ctx, func(p redis.Pipeliner) error {
			incr = p.Incr(ctx, key)
			p.Expire(ctx, key, 48*time.Hour)
			return nil
		}); err != nil {
			slog.Warn("demo ai quota", "err", err)
			return noop, AIQuotaError{Limit: DemoAIPerAccount, Pool: true}
		}
		refundUser = func() { e.RDB.Decr(context.WithoutCancel(ctx), key) }
		if incr.Val() > DemoAIPerAccount {
			refundUser()
			return noop, AIQuotaError{Limit: DemoAIPerAccount, Pool: true}
		}
	}
	_, ok, err := store.ChargeDemoAI(ctx, e.DB.Sys, t.ID, DemoAIPool)
	if err != nil || !ok {
		if err != nil {
			slog.Warn("demo ai pool", "err", err)
		}
		refundUser()
		return noop, AIQuotaError{Limit: DemoAIPool, Pool: true}
	}
	return func() { _ = store.RefundDemoAI(context.WithoutCancel(ctx), e.DB.Sys, t.ID); refundUser() }, nil
}

// ChargeDemoAI: AI work that normally doesn't count against any quota (staff actions, system jobs) is charged
// against the demo pool in demo tenants (no-op elsewhere) – in a public demo no AI call may bypass the pool.
func (e *Engine) ChargeDemoAI(ctx context.Context, t store.Tenant, s ai.Settings) (refund func(), err error) {
	if !t.Settings.Demo {
		return func() {}, nil
	}
	return e.ChargeAI(ctx, t, s, uuid.Nil)
}
