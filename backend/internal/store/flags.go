package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Bot detection: anomalies (player_flags) and hiding from leaderboards ----

// AnswerSample: an answered question (correct/wrong) for bot detection.
type AnswerSample struct {
	UserID     uuid.UUID
	IssuedAt   time.Time
	ElapsedMs  int // score_ms, otherwise answered_at − issued_at
	Correct    bool
	Difficulty int
	AckMissing bool
}

// RecentAnswerSamples returns, per person (with at least minAnswered answers since since), the answered
// questions in chronological order. Skipped/expired questions don't count.
func RecentAnswerSamples(ctx context.Context, q Q, since time.Time, minAnswered int) (map[uuid.UUID][]AnswerSample, error) {
	rows, err := q.Query(ctx, `WITH active AS (
			SELECT user_id FROM question_instances
			WHERE issued_at >= $1 AND result IN ('correct','wrong') AND answered_at IS NOT NULL
			GROUP BY user_id HAVING count(*) >= $2)
		SELECT qi.user_id, qi.issued_at,
			coalesce(qi.score_ms, (extract(epoch FROM qi.answered_at - qi.issued_at) * 1000)::int) AS elapsed,
			qi.result = 'correct', qi.difficulty, qi.ack_missing
		FROM question_instances qi JOIN active a ON a.user_id = qi.user_id
		WHERE qi.issued_at >= $1 AND qi.result IN ('correct','wrong') AND qi.answered_at IS NOT NULL
		ORDER BY qi.user_id, qi.issued_at`, since, minAnswered)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]AnswerSample{}
	for rows.Next() {
		var s AnswerSample
		if err := rows.Scan(&s.UserID, &s.IssuedAt, &s.ElapsedMs, &s.Correct, &s.Difficulty, &s.AckMissing); err != nil {
			return nil, err
		}
		out[s.UserID] = append(out[s.UserID], s)
	}
	return out, rows.Err()
}

// UpsertOpenFlag creates an open anomaly or updates the metrics of the open one. If the same
// rule was resolved for the person within quietAfterResolve (admin reviewed the data), no new one is created.
// created = new anomaly created.
func UpsertOpenFlag(ctx context.Context, q Q, tenantID, userID uuid.UUID, rule string, details any, quietAfterResolve time.Duration) (created bool, err error) {
	raw, err := json.Marshal(details)
	if err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, `UPDATE player_flags SET details=$3 WHERE user_id=$1 AND rule=$2 AND resolved_at IS NULL`, userID, rule, raw)
	if err != nil || tag.RowsAffected() > 0 {
		return false, err
	}
	tag, err = q.Exec(ctx, `INSERT INTO player_flags (tenant_id, user_id, rule, details)
		SELECT $1, $2, $3, $4 WHERE NOT EXISTS (SELECT 1 FROM player_flags
			WHERE user_id=$2 AND rule=$3 AND resolved_at > now() - $5::interval)
		ON CONFLICT (user_id, rule) WHERE resolved_at IS NULL DO NOTHING`,
		tenantID, userID, rule, raw, fmt.Sprintf("%d seconds", int(quietAfterResolve.Seconds())))
	return err == nil && tag.RowsAffected() > 0, err
}

// UsersToHide: people with at least minRules different open rules who aren't hidden yet.
func UsersToHide(ctx context.Context, q Q, minRules int) ([]uuid.UUID, error) {
	rows, _ := q.Query(ctx, `SELECT f.user_id FROM player_flags f JOIN users u ON u.id = f.user_id
		WHERE f.resolved_at IS NULL AND NOT u.leaderboard_hidden
		GROUP BY f.user_id HAVING count(DISTINCT f.rule) >= $1`, minRules)
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// SetLeaderboardHidden hides or unhides a person in the leaderboards.
func SetLeaderboardHidden(ctx context.Context, q Q, userID uuid.UUID, hidden bool) error {
	tag, err := q.Exec(ctx, `UPDATE users SET leaderboard_hidden=$2 WHERE id=$1`, userID, hidden)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// HiddenUsers: IDs of all hidden people of the tenant (leaderboard filter).
func HiddenUsers(ctx context.Context, q Q) ([]uuid.UUID, error) {
	rows, _ := q.Query(ctx, `SELECT id FROM users WHERE leaderboard_hidden OR deleted_at IS NOT NULL`)
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// PlayerFlag: anomaly for the admin view.
type PlayerFlag struct {
	ID             uuid.UUID       `db:"id" json:"id"`
	UserID         uuid.UUID       `db:"user_id" json:"userId"`
	UserName       string          `db:"user_name" json:"userName"`
	PhotoKey       *string         `db:"photo_key" json:"photo"`
	Hidden         bool            `db:"leaderboard_hidden" json:"leaderboardHidden"`
	Rule           string          `db:"rule" json:"rule"`
	Details        json.RawMessage `db:"details" json:"details"`
	CreatedAt      time.Time       `db:"created_at" json:"createdAt"`
	ResolvedAt     *time.Time      `db:"resolved_at" json:"resolvedAt"`
	ResolvedByName *string         `db:"resolved_by_name" json:"resolvedBy"`
}

// ListFlags: open (resolved=false) or resolved anomalies, newest first.
func ListFlags(ctx context.Context, q Q, resolved bool, limit int) ([]PlayerFlag, error) {
	rows, _ := q.Query(ctx, `SELECT f.id, f.user_id, u.display_name AS user_name, u.photo_key, u.leaderboard_hidden,
		f.rule, f.details, f.created_at, f.resolved_at, r.display_name AS resolved_by_name
		FROM player_flags f JOIN users u ON u.id = f.user_id LEFT JOIN users r ON r.id = f.resolved_by
		WHERE (f.resolved_at IS NOT NULL) = $1
		ORDER BY coalesce(f.resolved_at, f.created_at) DESC LIMIT $2`, resolved, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[PlayerFlag])
}

// ResolveFlag marks an open anomaly as resolved and returns the affected person.
func ResolveFlag(ctx context.Context, q Q, id, by uuid.UUID) (uuid.UUID, error) {
	var userID uuid.UUID
	err := q.QueryRow(ctx, `UPDATE player_flags SET resolved_at=now(), resolved_by=$2
		WHERE id=$1 AND resolved_at IS NULL RETURNING user_id`, id, by).Scan(&userID)
	if err == pgx.ErrNoRows {
		return uuid.Nil, ErrNotFound
	}
	return userID, err
}

// HiddenUserRow: hidden person for the admin view.
type HiddenUserRow struct {
	UserID    uuid.UUID `db:"id" json:"userId"`
	Name      string    `db:"display_name" json:"name"`
	PhotoKey  *string   `db:"photo_key" json:"photo"`
	OpenFlags int       `db:"open_flags" json:"openFlags"`
}

func ListHiddenUsers(ctx context.Context, q Q) ([]HiddenUserRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.display_name, u.photo_key,
		(SELECT count(*) FROM player_flags f WHERE f.user_id = u.id AND f.resolved_at IS NULL)::int AS open_flags
		FROM users u WHERE u.leaderboard_hidden ORDER BY u.display_name`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[HiddenUserRow])
}

// DeleteOldResolvedFlags: delete resolved anomalies before before (privacy; open ones stay until reviewed).
func DeleteOldResolvedFlags(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM player_flags WHERE resolved_at < $1`, before)
	return tag.RowsAffected(), err
}
