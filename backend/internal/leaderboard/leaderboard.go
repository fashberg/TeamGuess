// Package leaderboard keeps weekly, monthly and all-time leaderboards per tenant in Redis ZSETs.
// If a key is missing (restart, flush), it is rebuilt from Postgres.
package leaderboard

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/store"
)

type Board struct {
	rdb *redis.Client
	db  *db.DB
}

func New(rdb *redis.Client, d *db.DB) *Board { return &Board{rdb: rdb, db: d} }

// WeekStart returns Monday 00:00 of the current week in the tenant's time zone.
func WeekStart(now time.Time, loc *time.Location) time.Time {
	t := now.In(loc)
	wd := (int(t.Weekday()) + 6) % 7 // Monday = 0
	return time.Date(t.Year(), t.Month(), t.Day()-wd, 0, 0, 0, 0, loc)
}

// MonthStart returns the 1st of the current month 00:00 in the tenant's time zone.
func MonthStart(now time.Time, loc *time.Location) time.Time {
	t := now.In(loc)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
}

// Periods of the leaderboards (?period=…). Anything unknown means all time.
const (
	PeriodWeek  = "week"
	PeriodMonth = "month"
	PeriodAll   = "all"
)

// NormalizePeriod maps a query value to a known period (default all time).
func NormalizePeriod(p string) string {
	if p == PeriodWeek || p == PeriodMonth {
		return p
	}
	return PeriodAll
}

// Since returns the start of a period in the tenant's time zone (zero time = all time).
func Since(period string, now time.Time, loc *time.Location) time.Time {
	switch period {
	case PeriodWeek:
		return WeekStart(now, loc)
	case PeriodMonth:
		return MonthStart(now, loc)
	}
	return time.Time{}
}

func keyAll(tenant uuid.UUID) string { return "lb:" + tenant.String() + ":all" }
func keyWeek(tenant uuid.UUID, start time.Time) string {
	return fmt.Sprintf("lb:%s:w:%s", tenant, start.Format("2006-01-02"))
}
func keyMonth(tenant uuid.UUID, start time.Time) string {
	return fmt.Sprintf("lb:%s:m:%s", tenant, start.Format("2006-01"))
}

// periodKeys: the current Redis keys of all periods plus their start (nil = all time) and TTL (0 = none).
type periodKey struct {
	key   string
	since *time.Time
	ttl   time.Duration
}

func currentKeys(tenant store.Tenant, now time.Time) map[string]periodKey {
	loc := tenant.Location()
	week, month := WeekStart(now, loc), MonthStart(now, loc)
	return map[string]periodKey{
		PeriodAll:   {key: keyAll(tenant.ID)},
		PeriodWeek:  {key: keyWeek(tenant.ID, week), since: &week, ttl: 21 * 24 * time.Hour},
		PeriodMonth: {key: keyMonth(tenant.ID, month), since: &month, ttl: 70 * 24 * time.Hour},
	}
}

// Add credits points to all current leaderboards (all time, week, month).
func (b *Board) Add(ctx context.Context, tenant store.Tenant, userID uuid.UUID, points int) {
	if points == 0 {
		return
	}
	if b.IsHidden(ctx, tenant.ID, userID) { // bot detection/admin: points count, leaderboard doesn't
		return
	}
	keys := currentKeys(tenant, time.Now())
	rebuilt, err := b.ensure(ctx, tenant, keys)
	if err != nil {
		return
	}
	// Keys freshly built from the DB already contain the points just credited.
	pipe := b.rdb.TxPipeline()
	for _, spec := range keys {
		if !rebuilt[spec.key] {
			pipe.ZIncrBy(ctx, spec.key, float64(points), userID.String())
		}
	}
	_, _ = pipe.Exec(ctx)
}

// ensure builds missing keys from Postgres and reports which were rebuilt.
func (b *Board) ensure(ctx context.Context, tenant store.Tenant, keys map[string]periodKey) (map[string]bool, error) {
	rebuilt := map[string]bool{}
	for _, spec := range keys {
		n, err := b.rdb.Exists(ctx, spec.key).Result()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			continue
		}
		var scores map[uuid.UUID]int64
		err = b.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			var e error
			if spec.since == nil {
				scores, e = store.AllTimePoints(ctx, tx)
			} else {
				scores, e = store.PointsSince(ctx, tx, *spec.since)
			}
			return e
		})
		if err != nil {
			return nil, err
		}
		pipe := b.rdb.TxPipeline()
		// A placeholder prevents constant rebuilds for an empty leaderboard.
		pipe.ZAdd(ctx, spec.key, redis.Z{Score: 0, Member: "_"})
		for id, p := range scores {
			pipe.ZAdd(ctx, spec.key, redis.Z{Score: float64(p), Member: id.String()})
		}
		if spec.ttl > 0 {
			pipe.Expire(ctx, spec.key, spec.ttl)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, err
		}
		rebuilt[spec.key] = true
	}
	return rebuilt, nil
}

type Result struct {
	Rows []store.LeaderRow `json:"rows"`
	Me   *store.LeaderRow  `json:"me"`
}

// Top returns the best n players of a period (week | month | all) plus the own rank.
func (b *Board) Top(ctx context.Context, tenant store.Tenant, period string, n int64, me uuid.UUID) (Result, error) {
	return b.TopFiltered(ctx, tenant, period, n, me, nil)
}

// TopFiltered is Top restricted to the people keep accepts (family visibility filter; nil = everyone): all entries
// are fetched (family tenants are small), filtered, and the ranks – also me's – are recomputed among the kept ones.
// me is always kept.
func (b *Board) TopFiltered(ctx context.Context, tenant store.Tenant, period string, n int64, me uuid.UUID, keep func(uuid.UUID) bool) (Result, error) {
	spec := currentKeys(tenant, time.Now())[NormalizePeriod(period)]
	if _, err := b.ensure(ctx, tenant, map[string]periodKey{period: spec}); err != nil {
		return Result{}, err
	}
	key := spec.key
	// fetch a few more: opted-out accounts are filtered out below (filtered: everything)
	by := &redis.ZRangeBy{Min: "(0", Max: "+inf", Count: n + 25}
	if keep != nil {
		by.Count = 0
	}
	zs, err := b.rdb.ZRevRangeByScoreWithScores(ctx, key, by).Result()
	if err != nil {
		return Result{}, err
	}
	if keep != nil {
		kept := zs[:0]
		for _, z := range zs {
			if id, err := uuid.Parse(z.Member.(string)); err == nil && (id == me || keep(id)) {
				kept = append(kept, z)
			}
		}
		zs = kept
	}
	ids := []uuid.UUID{me}
	for _, z := range zs {
		if id, err := uuid.Parse(z.Member.(string)); err == nil {
			ids = append(ids, id)
		}
	}
	var info map[uuid.UUID]store.LeaderRow
	if err := b.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var e error
		info, e = store.LeaderInfo(ctx, tx, ids)
		return e
	}); err != nil {
		return Result{}, err
	}
	res := Result{Rows: []store.LeaderRow{}}
	for _, z := range zs {
		if int64(len(res.Rows)) >= n {
			break
		}
		id, err := uuid.Parse(z.Member.(string))
		if err != nil {
			continue
		}
		row, ok := info[id]
		if !ok {
			continue // opted out, deleted or another tenant – renumber ranks without gaps
		}
		row.Points, row.Rank = int64(z.Score), len(res.Rows)+1
		res.Rows = append(res.Rows, row)
	}
	if row, ok := info[me]; ok && keep != nil {
		for _, z := range zs { // rank among the visible people (ties share the rank, like ZCount above)
			if z.Member.(string) == me.String() && z.Score > 0 {
				rank := 0
				for _, o := range zs {
					if _, known := info[uuid.MustParse(o.Member.(string))]; known && o.Score > z.Score {
						rank++
					}
				}
				row.Points, row.Rank = int64(z.Score), rank+1
				res.Me = &row
			}
		}
	} else if ok {
		score, err := b.rdb.ZScore(ctx, key, me.String()).Result()
		if err == nil && score > 0 {
			rank, _ := b.rdb.ZCount(ctx, key, fmt.Sprintf("(%f", score), "+inf").Result()
			row.Points, row.Rank = int64(score), int(rank)+1
			res.Me = &row
		}
	}
	return res, nil
}

// Reset deletes a tenant's Redis keys (e.g. after admin corrections).
func (b *Board) Reset(ctx context.Context, tenantID uuid.UUID) {
	keys, _ := b.rdb.Keys(ctx, "lb:"+tenantID.String()+":*").Result()
	if len(keys) > 0 {
		b.rdb.Del(ctx, keys...)
	}
}

// Remove takes people off all leaderboards of a tenant (all-time, all weeks and months), e.g. after deleting
// their game data. If a key is missing, ensure rebuilds it from Postgres anyway (without the deleted points).
func (b *Board) Remove(ctx context.Context, tenantID uuid.UUID, userIDs ...uuid.UUID) {
	if len(userIDs) == 0 {
		return
	}
	keys, _ := b.rdb.Keys(ctx, "lb:"+tenantID.String()+":*").Result()
	members := make([]any, len(userIDs))
	for i, id := range userIDs {
		members[i] = id.String()
	}
	pipe := b.rdb.TxPipeline()
	for _, k := range keys {
		pipe.ZRem(ctx, k, members...)
	}
	_, _ = pipe.Exec(ctx)
}

// RebuildUser recomputes a player's entries on the current leaderboards from Postgres (all time: player_stats.points,
// week/month: the ledger rows of the player's current score mode) – after a kids mode switch changed which score
// counts. Older period keys lose the player (they are not shown any more). Missing keys are rebuilt by ensure anyway.
func (b *Board) RebuildUser(ctx context.Context, tenant store.Tenant, userID uuid.UUID) {
	b.Remove(ctx, tenant.ID, userID)
	if b.IsHidden(ctx, tenant.ID, userID) {
		return
	}
	for _, spec := range currentKeys(tenant, time.Now()) {
		if n, err := b.rdb.Exists(ctx, spec.key).Result(); err != nil || n == 0 {
			continue
		}
		var p int64
		if err := b.db.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			var e error
			p, e = store.UserPoints(ctx, tx, userID, spec.since)
			return e
		}); err != nil {
			continue
		}
		if spec.since == nil && p <= 0 { // like AllTimePoints: only positive all-time scores are listed
			continue
		}
		b.rdb.ZAdd(ctx, spec.key, redis.Z{Score: float64(p), Member: userID.String()})
	}
}

// keyHidden: set of hidden people (placeholder "_" = loaded). Deliberately not under "lb:…",
// so that Reset/Remove don't touch it.
func keyHidden(tenant uuid.UUID) string { return "lbhidden:" + tenant.String() }

// IsHidden: person is hidden from the leaderboards (users.leaderboard_hidden). The set is loaded from
// Postgres on demand and discarded after changes (SetHidden) – cheap enough for every answer. Error → not hidden
// (Top filters via store.LeaderInfo anyway).
func (b *Board) IsHidden(ctx context.Context, tenantID, userID uuid.UUID) bool {
	key := keyHidden(tenantID)
	pipe := b.rdb.Pipeline()
	exists := pipe.Exists(ctx, key)
	member := pipe.SIsMember(ctx, key, userID.String())
	if _, err := pipe.Exec(ctx); err != nil {
		return false
	}
	if exists.Val() > 0 {
		return member.Val()
	}
	var ids []uuid.UUID
	if err := b.db.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var e error
		ids, e = store.HiddenUsers(ctx, tx)
		return e
	}); err != nil {
		return false
	}
	members := []any{"_"}
	hidden := false
	for _, id := range ids {
		members = append(members, id.String())
		hidden = hidden || id == userID
	}
	p := b.rdb.TxPipeline()
	p.SAdd(ctx, key, members...)
	p.Expire(ctx, key, 24*time.Hour)
	_, _ = p.Exec(ctx)
	return hidden
}

// SetHidden: after the commit of store.SetLeaderboardHidden – discard the cache and adjust the leaderboards
// (hide: remove from all keys; unhide: discard keys, ensure rebuilds them from Postgres).
func (b *Board) SetHidden(ctx context.Context, tenantID uuid.UUID, hidden bool, userIDs ...uuid.UUID) {
	b.rdb.Del(ctx, keyHidden(tenantID))
	if hidden {
		b.Remove(ctx, tenantID, userIDs...)
	} else {
		b.Reset(ctx, tenantID)
	}
}
