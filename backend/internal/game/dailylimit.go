package game

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Daily limit: at most N served questions per person and period; 0 = off. The period is either the calendar
// day (tenant's local time, hours = 0) or a rolling window of 1–168 hours ("N questions per Y hours").
// Platform-wide default (platform_settings "game", default 200 per calendar day), overridable per tenant.
const (
	DefaultDailyQuestionLimit = 200
	MaxDailyLimitHours        = 168
)

// Penalty: from level 3 every wrong answer costs 3 % of the score (rounded half up), but never more than the
// question would have earned if answered correctly and fast (FastPoints) – a mistake must not wipe out the gain of
// many correct answers.
const (
	PenaltyFromLevel = 3
	PenaltyRate      = 0.03
)

// WrongPenalty computes the penalty for a wrong answer; maxPenalty caps it (the question's FastPoints).
func WrongPenalty(level int, points int64, maxPenalty int) int {
	if level < PenaltyFromLevel || points <= 0 || maxPenalty <= 0 {
		return 0
	}
	return min(int(math.Round(float64(points)*PenaltyRate)), maxPenalty) // Round = half up (0.5 upwards)
}

// FastPoints: what a correct answer within the full speed bonus (≤ 3 s) would earn at this difficulty and combo,
// × the family points factor (0 = 1) – without the daily and question-of-the-day bonuses. Caps WrongPenalty.
func FastPoints(difficulty, combo int, factor float64) int {
	base, speed := PointsDetailFor(difficulty, combo, 0, false)
	return scaled(base, factor) + scaled(speed, factor)
}

// GameSettings: platform-wide game defaults.
type GameSettings struct {
	DailyQuestionLimit *int `json:"dailyQuestionLimit,omitempty"`
	DailyLimitHours    *int `json:"dailyLimitHours,omitempty"` // 0/nil = calendar day, otherwise rolling window in hours
	// FaceMatch: platform default of Gesichts-Match ("" = local | off | local); tenants may override it
	FaceMatch string `json:"faceMatch,omitempty"`
}

var gameSettingsCache struct {
	sync.Mutex
	value  GameSettings
	loaded time.Time
}

// LoadGameSettings reads the platform defaults (cached for 30 s).
func (e *Engine) LoadGameSettings(ctx context.Context) GameSettings {
	gameSettingsCache.Lock()
	defer gameSettingsCache.Unlock()
	if time.Since(gameSettingsCache.loaded) < 30*time.Second {
		return gameSettingsCache.value
	}
	var gs GameSettings
	if raw, err := store.GetPlatformSetting(ctx, e.DB.Sys, "game"); err == nil {
		_ = json.Unmarshal(raw, &gs)
	}
	gameSettingsCache.value, gameSettingsCache.loaded = gs, time.Now()
	return gs
}

// InvalidateGameSettings after saving.
func InvalidateGameSettings() {
	gameSettingsCache.Lock()
	gameSettingsCache.loaded = time.Time{}
	gameSettingsCache.Unlock()
}

// LimitPolicy: effective question limit (0 = off) and period (0 = calendar day, otherwise hours).
type LimitPolicy struct{ Limit, Hours int }

func clampHours(h *int) int {
	if h == nil {
		return 0
	}
	return min(max(*h, 0), MaxDailyLimitHours)
}

// DailyLimit returns the effective limit policy (tenant, else platform, else 200 per calendar day), capped by
// the tenant's plan (plans.Limits.QuestionsPerDay). Limit and period are inherited together: a tenant with its
// own limit also uses its own period.
func (e *Engine) DailyLimit(ctx context.Context, tenant store.Tenant) LimitPolicy {
	return capByPlan(e.settingsLimit(ctx, tenant), tenant)
}

func (e *Engine) settingsLimit(ctx context.Context, tenant store.Tenant) LimitPolicy {
	if tenant.Settings.DailyQuestionLimit != nil {
		return LimitPolicy{max(*tenant.Settings.DailyQuestionLimit, 0), clampHours(tenant.Settings.DailyLimitHours)}
	}
	if gs := e.LoadGameSettings(ctx); gs.DailyQuestionLimit != nil {
		return LimitPolicy{max(*gs.DailyQuestionLimit, 0), clampHours(gs.DailyLimitHours)}
	}
	return LimitPolicy{Limit: DefaultDailyQuestionLimit}
}

// capByPlan applies the plan's questions-per-day cap: the stricter number wins. A configured rolling window
// is kept (the count is capped); without any limit ("off") the cap applies per calendar day.
func capByPlan(pol LimitPolicy, tenant store.Tenant) LimitPolicy {
	planCap := plans.Effective(tenant).QuestionsPerDay
	if planCap == nil {
		return pol
	}
	if pol.Limit == 0 {
		return LimitPolicy{Limit: *planCap}
	}
	pol.Limit = min(pol.Limit, *planCap)
	return pol
}

// DailyLimitError: limit reached until ResetAt.
type DailyLimitError struct{ Usage DailyUsage }

func (e DailyLimitError) Error() string {
	return fmt.Sprintf("question limit of %d reached until %s", e.Usage.Limit, e.Usage.ResetAt.Format(time.RFC3339))
}

// DailyUsage: questions served in the current period, the effective policy and – once the limit is
// reached – when the next question becomes available.
type DailyUsage struct {
	Used    int        `json:"used"`
	Limit   int        `json:"limit"` // 0 = no limit
	Hours   int        `json:"hours"` // 0 = calendar day
	ResetAt *time.Time `json:"resetAt,omitempty"`
}

// Reached: limit active and used up.
func (u DailyUsage) Reached() bool { return u.Limit > 0 && u.Used >= u.Limit }

// DailyUsage counts the served questions of the current period and computes the reset time.
func (e *Engine) DailyUsage(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (DailyUsage, error) {
	pol := e.DailyLimit(ctx, tenant)
	u := DailyUsage{Limit: pol.Limit, Hours: pol.Hours}
	now := time.Now()
	since, _ := dayStart(tenant, now)
	if pol.Hours > 0 {
		since = now.Add(-time.Duration(pol.Hours) * time.Hour)
	}
	var err error
	if u.Used, err = store.CountIssuedSince(ctx, tx, userID, since); err != nil || !u.Reached() {
		return u, err
	}
	var reset time.Time
	if pol.Hours > 0 {
		// rolling window: free again once enough of the oldest questions in the window have expired
		oldest, err := store.NthIssuedSince(ctx, tx, userID, since, u.Used-u.Limit)
		if err != nil {
			return u, err
		}
		reset = oldest.Add(time.Duration(pol.Hours) * time.Hour)
	} else {
		reset = since.AddDate(0, 0, 1) // next local midnight (DST-safe via AddDate on the local date)
	}
	reset = reset.UTC()
	u.ResetAt = &reset
	return u, nil
}
