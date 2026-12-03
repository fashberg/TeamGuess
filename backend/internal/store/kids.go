package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
)

// ---- Kids mode (family edition, game/kids.go) ----

// LinkedBirth: the birth date of the live family person linked to the user (nil = no linked person or no birth date).
func LinkedBirth(ctx context.Context, q Q, userID uuid.UUID) (*family.PDate, error) {
	rows, err := q.Query(ctx, `SELECT birth_date, birth_year, birth_month, birth_day FROM family_persons
		WHERE user_id=$1 AND deleted_at IS NULL LIMIT 1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var birth *family.PDate
	for rows.Next() {
		var full *time.Time
		var y, m, d *int
		if err := rows.Scan(&full, &y, &m, &d); err != nil {
			return nil, err
		}
		birth = family.PDateFromParts(full, y, m, d)
	}
	return birth, rows.Err()
}

// KidsModeBirths: the users with the kids mode switch on (user_settings.kids_mode) and the birth date of their linked
// family person (nil value = no linked person / no birth date). Only accounts that are enabled.
func KidsModeBirths(ctx context.Context, q Q) (map[uuid.UUID]*family.PDate, error) {
	rows, err := q.Query(ctx, `SELECT s.user_id, fp.birth_date, fp.birth_year, fp.birth_month, fp.birth_day
		FROM user_settings s JOIN users u ON u.id = s.user_id
		LEFT JOIN family_persons fp ON fp.user_id = s.user_id AND fp.deleted_at IS NULL
		WHERE s.kids_mode AND u.account_enabled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]*family.PDate{}
	for rows.Next() {
		var id uuid.UUID
		var full *time.Time
		var y, m, d *int
		if err := rows.Scan(&id, &full, &y, &m, &d); err != nil {
			return nil, err
		}
		if b := family.PDateFromParts(full, y, m, d); b != nil || out[id] == nil {
			out[id] = b
		}
	}
	return out, rows.Err()
}

// KidsModeSetting: the user's kids mode switch (false without a settings row).
func KidsModeSetting(ctx context.Context, q Q, userID uuid.UUID) (bool, error) {
	var on bool
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT kids_mode FROM user_settings WHERE user_id=$1), false)`, userID).Scan(&on)
	return on, err
}

// ---- Two scores: normal and kids mode ----
//
// player_stats.points is always the score of the player's current mode (player_stats.kids_mode), so every existing
// reader (/me, result card, AllTimePoints, wrong-answer penalty) shows the right one; parked_points holds the score of
// the other mode. points_ledger.kids marks the mode a booking was made in (AddPoints: the mode of player_stats at
// booking time); period and group boards count only the rows of the player's current mode (ledgerModeJoin).

// KidsScores: the player's two scores and the current mode.
type KidsScores struct {
	KidsMode bool  // points = the kids score
	Normal   int64 // normal score
	Kids     int64 // kids score
}

// GetKidsScores loads the two scores (zero without a stats row).
func GetKidsScores(ctx context.Context, q Q, userID uuid.UUID) (KidsScores, error) {
	var on bool
	var points, parked int64
	err := q.QueryRow(ctx, `SELECT kids_mode, points, parked_points FROM player_stats WHERE user_id=$1`, userID).Scan(&on, &points, &parked)
	if errors.Is(err, pgx.ErrNoRows) {
		return KidsScores{}, nil
	}
	if on {
		return KidsScores{KidsMode: true, Normal: parked, Kids: points}, err
	}
	return KidsScores{Normal: points, Kids: parked}, err
}

// SetScoreMode switches the score shown/booked to kids (true) or normal (false): points and parked_points swap.
// Returns whether anything changed. The caller rebuilds the player's leaderboard entries after the commit
// (leaderboard.Board.RebuildUser).
func SetScoreMode(ctx context.Context, q Q, tenantID, userID uuid.UUID, kids bool) (bool, error) {
	if _, err := q.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, userID, tenantID); err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, `UPDATE player_stats SET points=parked_points, parked_points=points, kids_mode=$2, updated_at=now()
		WHERE user_id=$1 AND kids_mode<>$2`, userID, kids)
	return tag.RowsAffected() == 1, err
}

// MergeKidsPoints: the 14th birthday – the kids score is added to the normal score (kids score 0, normal mode), the
// player's kids ledger rows become normal ones, the kids mode switch goes off (kids_mode_ended_at = now when it was
// on). Idempotent: returns the merged kids points and whether anything changed.
func MergeKidsPoints(ctx context.Context, q Q, userID uuid.UUID) (int64, bool, error) {
	sc, err := GetKidsScores(ctx, q, userID)
	if err != nil {
		return 0, false, err
	}
	changed := false
	if sc.KidsMode || sc.Kids != 0 {
		if _, err := q.Exec(ctx, `UPDATE player_stats SET points=points+parked_points, parked_points=0, kids_mode=false, updated_at=now()
			WHERE user_id=$1`, userID); err != nil {
			return 0, false, err
		}
		changed = true
	}
	tag, err := q.Exec(ctx, `UPDATE points_ledger SET kids=false WHERE user_id=$1 AND kids`, userID)
	if err != nil {
		return 0, false, err
	}
	changed = changed || tag.RowsAffected() > 0
	tag, err = q.Exec(ctx, `UPDATE user_settings SET kids_mode=false, kids_mode_ended_at=now(), updated_at=now()
		WHERE user_id=$1 AND kids_mode`, userID)
	if err != nil {
		return 0, false, err
	}
	return sc.Kids, changed || tag.RowsAffected() > 0, nil
}

// KidsModeEndedAt: when the 14 rule switched the player's kids mode off (nil = never).
func KidsModeEndedAt(ctx context.Context, q Q, userID uuid.UUID) (*time.Time, error) {
	var at *time.Time
	err := q.QueryRow(ctx, `SELECT (SELECT kids_mode_ended_at FROM user_settings WHERE user_id=$1)`, userID).Scan(&at)
	return at, err
}

// KidsSyncCandidates: family players whose kids state may need a sync (switch on, kids score mode, kids points or
// kids ledger rows) – input of the daily kids job.
func KidsSyncCandidates(ctx context.Context, q Q) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT user_id FROM user_settings WHERE kids_mode
		UNION SELECT user_id FROM player_stats WHERE kids_mode OR parked_points <> 0
		UNION SELECT DISTINCT user_id FROM points_ledger WHERE kids`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// UserPoints: the player's score of the current mode since since (nil = all time: player_stats.points), for
// rebuilding the player's leaderboard entries.
func UserPoints(ctx context.Context, q Q, userID uuid.UUID, since *time.Time) (int64, error) {
	var p int64
	if since == nil {
		err := q.QueryRow(ctx, `SELECT coalesce((SELECT points FROM player_stats WHERE user_id=$1), 0)`, userID).Scan(&p)
		return p, err
	}
	err := q.QueryRow(ctx, `SELECT coalesce(sum(l.points), 0)::bigint FROM points_ledger l `+ledgerModeJoin+`
		WHERE l.user_id=$1 AND l.created_at >= $2 AND `+ledgerModeCond, userID, *since).Scan(&p)
	return p, err
}

// EnableKidsModeOnJoin switches kids mode on for a player who just linked their family person – only if it was never
// used before (switch off and never ended by the 14 rule). Reports whether the switch changed.
func EnableKidsModeOnJoin(ctx context.Context, q Q, tenantID, userID uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO user_settings (user_id, tenant_id, kids_mode) VALUES ($1, $2, true)
		ON CONFLICT (user_id) DO UPDATE SET kids_mode = true, updated_at = now()
		WHERE NOT user_settings.kids_mode AND user_settings.kids_mode_ended_at IS NULL`, userID, tenantID)
	return tag.RowsAffected() > 0, err
}

// SetSkinIfUnset stores a skin as the player's choice only while they have none ("" = tenant default) – used to
// give new kids-mode players the kids skin without ever overriding an explicit choice. Reports whether it changed.
func SetSkinIfUnset(ctx context.Context, q Q, tenantID, userID uuid.UUID, skin string) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO user_settings (user_id, tenant_id, skin) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET skin = EXCLUDED.skin, updated_at = now() WHERE user_settings.skin = ''`,
		userID, tenantID, skin)
	return tag.RowsAffected() > 0, err
}

// LoginBirths: the birth dates of all persons linked to a login (user id → birth; persons without a birth date are
// missing) – chat: who is under 14.
func LoginBirths(ctx context.Context, q Q) (map[uuid.UUID]*family.PDate, error) {
	rows, err := q.Query(ctx, `SELECT user_id, birth_date, birth_year, birth_month, birth_day FROM family_persons
		WHERE user_id IS NOT NULL AND deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]*family.PDate{}
	for rows.Next() {
		var id uuid.UUID
		var full *time.Time
		var y, m, d *int
		if err := rows.Scan(&id, &full, &y, &m, &d); err != nil {
			return nil, err
		}
		if b := family.PDateFromParts(full, y, m, d); b != nil {
			out[id] = b
		}
	}
	return out, rows.Err()
}
