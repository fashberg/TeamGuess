package store

import (
	"context"

	"github.com/google/uuid"
)

// ActiveDays: a player who played within this many days counts as recently active.
const ActiveDays = 30

// PlayerActivity: how much a login takes part in the game (distractor weighting of own questions).
type PlayerActivity struct {
	Played    bool // has played at all
	Recent    bool // played within ActiveDays
	Questions int  // own questions currently active
}

// LoadPlayerActivity: activity per user id of the tenant (users without any activity are missing).
func LoadPlayerActivity(ctx context.Context, q Q) (map[uuid.UUID]PlayerActivity, error) {
	rows, err := q.Query(ctx, `
		SELECT u.id,
		       COALESCE(ps.answered, 0) > 0,
		       COALESCE(ps.last_played_date >= current_date - $1::int, false),
		       (SELECT count(*) FROM questions qu WHERE qu.creator_id = u.id AND qu.status = 'active')
		FROM users u LEFT JOIN player_stats ps ON ps.user_id = u.id
		WHERE ps.user_id IS NOT NULL OR EXISTS (SELECT 1 FROM questions qu WHERE qu.creator_id = u.id AND qu.status = 'active')`,
		ActiveDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]PlayerActivity{}
	for rows.Next() {
		var id uuid.UUID
		var a PlayerActivity
		if err := rows.Scan(&id, &a.Played, &a.Recent, &a.Questions); err != nil {
			return nil, err
		}
		if a.Played || a.Recent || a.Questions > 0 {
			out[id] = a
		}
	}
	return out, rows.Err()
}

// RecentlyActiveUsers: logins of the tenant (no guests, not deleted) that used the app or played within ActiveDays
// (users.last_active_at or player_stats.last_played_date).
func RecentlyActiveUsers(ctx context.Context, q Q) (map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `SELECT u.id FROM users u LEFT JOIN player_stats ps ON ps.user_id = u.id
		WHERE NOT u.guest AND u.deleted_at IS NULL
		  AND (u.last_active_at >= now() - make_interval(days => $1) OR ps.last_played_date >= current_date - $1::int)`, ActiveDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
