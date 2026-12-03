package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
)

// ---- Player stats ----

const statsCols = `user_id, tenant_id, xp, level, points, answered, correct, skipped, combo, best_combo,
	streak_days, best_streak, last_played_date, credits, credit_progress, credits_earned, daily_bonus_date, updated_at`

// GetStatsForUpdate loads (and creates if needed) a player's stats with a row lock.
func GetStatsForUpdate(ctx context.Context, q Q, userID, tenantID uuid.UUID) (PlayerStats, error) {
	if _, err := q.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`,
		userID, tenantID); err != nil {
		return PlayerStats{}, err
	}
	rows, _ := q.Query(ctx, `SELECT `+statsCols+` FROM player_stats WHERE user_id=$1 FOR UPDATE`, userID)
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[PlayerStats])
	s.CreditNeeded = CreditsNeeded(s.CreditsEarned)
	return s, err
}

// CreditsNeeded: correct answers for the next credit – 10, 15, 20 … at most 50.
func CreditsNeeded(earned int) int {
	return min(10+5*max(earned, 0), 50)
}

func GetStats(ctx context.Context, q Q, userID uuid.UUID) (PlayerStats, error) {
	rows, _ := q.Query(ctx, `SELECT `+statsCols+` FROM player_stats WHERE user_id=$1`, userID)
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[PlayerStats])
	if err == pgx.ErrNoRows {
		return PlayerStats{UserID: userID, Level: 1, CreditNeeded: CreditsNeeded(0)}, nil
	}
	s.CreditNeeded = CreditsNeeded(s.CreditsEarned)
	return s, err
}

func SaveStats(ctx context.Context, q Q, s PlayerStats) error {
	_, err := q.Exec(ctx, `UPDATE player_stats SET xp=$2, level=$3, points=$4, answered=$5, correct=$6, skipped=$7,
		combo=$8, best_combo=$9, streak_days=$10, best_streak=$11, last_played_date=$12, credits=$13,
		credit_progress=$14, daily_bonus_date=$15, credits_earned=$16, updated_at=now() WHERE user_id=$1`,
		s.UserID, s.XP, s.Level, s.Points, s.Answered, s.Correct, s.Skipped, s.Combo, s.BestCombo,
		s.StreakDays, s.BestStreak, s.LastPlayedDate, s.Credits, s.CreditProgress, s.DailyBonusDate, s.CreditsEarned)
	return err
}

// CountIssuedSince counts questions served since since (answered, wrong, skipped, open), excluding the question of the day.
func CountIssuedSince(ctx context.Context, q Q, userID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM question_instances WHERE user_id=$1 AND issued_at >= $2 AND NOT is_qotd`,
		userID, since).Scan(&n)
	return n, err
}

// NthIssuedSince returns the issue time of the (n+1)-th oldest question served since since (excluding the
// question of the day) – used to compute when a rolling-window limit frees up again.
func NthIssuedSince(ctx context.Context, q Q, userID uuid.UUID, since time.Time, n int) (time.Time, error) {
	var t time.Time
	err := q.QueryRow(ctx, `SELECT issued_at FROM question_instances WHERE user_id=$1 AND issued_at >= $2 AND NOT is_qotd
		ORDER BY issued_at OFFSET $3 LIMIT 1`, userID, since, n).Scan(&t)
	return t, err
}

// HasPointsReason: is there already a points entry with this reason (e.g. first penalty → hint)?
func HasPointsReason(ctx context.Context, q Q, userID uuid.UUID, reason string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM points_ledger WHERE user_id=$1 AND reason=$2)`, userID, reason).Scan(&ok)
	return ok, err
}

// CountAnsweredSince counts answered (not skipped) questions since since.
func CountAnsweredSince(ctx context.Context, q Q, userID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM question_instances WHERE user_id=$1 AND answered_at >= $2
		AND result IN ('correct','wrong')`, userID, since).Scan(&n)
	return n, err
}

func AddPoints(ctx context.Context, q Q, tenantID, userID uuid.UUID, points int, reason string) error {
	if points == 0 {
		return nil
	}
	// kids: booked in the player's current score mode (store/kids.go)
	_, err := q.Exec(ctx, `INSERT INTO points_ledger (tenant_id, user_id, points, reason, kids) VALUES ($1,$2,$3,$4,
		coalesce((SELECT kids_mode FROM player_stats WHERE user_id=$2), false))`,
		tenantID, userID, points, reason)
	return err
}

// ---- Instances ----

const instanceCols = `id, tenant_id, user_id, kind, question_id, template, subject_id, payload, correct_index,
	difficulty, is_qotd, issued_at, answered_at, chosen_index, result, points, shown_at, client_elapsed_ms, score_ms, ack_missing,
	missed_points, penalty, answer_ttl_ms`

type NewInstance struct {
	TenantID     uuid.UUID
	UserID       uuid.UUID
	Kind         string
	QuestionID   *uuid.UUID
	Template     *string
	SubjectID    *uuid.UUID
	Payload      StoredPayload
	CorrectIndex int
	Difficulty   int
	IsQotd       bool
	AnswerTTLMs  *int // answer time (nil = the normal 60 s; kids mode: 120 s)
}

func InsertInstance(ctx context.Context, q Q, n NewInstance) (uuid.UUID, error) {
	if len(n.Payload.OptionRefs) == 0 {
		for _, o := range n.Payload.Options {
			if o.Ref != nil {
				n.Payload.OptionRefs = append(n.Payload.OptionRefs, *o.Ref)
			}
		}
	}
	payload, err := json.Marshal(n.Payload)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = q.QueryRow(ctx, `INSERT INTO question_instances (tenant_id, user_id, kind, question_id, template, subject_id,
		payload, correct_index, difficulty, is_qotd, answer_ttl_ms) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		n.TenantID, n.UserID, n.Kind, n.QuestionID, n.Template, n.SubjectID, payload, n.CorrectIndex,
		n.Difficulty, n.IsQotd, n.AnswerTTLMs).Scan(&id)
	if err != nil || n.QuestionID == nil {
		return id, err
	}
	// the "already seen" marker survives deletion of the instance after AnswerRetention
	_, err = q.Exec(ctx, `INSERT INTO question_seen (tenant_id, user_id, question_id) VALUES ($1,$2,$3)
		ON CONFLICT DO NOTHING`, n.TenantID, n.UserID, *n.QuestionID)
	return id, err
}

// DeleteOldInstances deletes individual answers/served questions issued before before
// (privacy: only counters, points and the "already seen" marker remain).
func DeleteOldInstances(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM question_instances WHERE issued_at < $1`, before)
	return tag.RowsAffected(), err
}

// CompactLedger aggregates points entries before before per person and reason into a single sum
// (total points and leaderboards stay the same, individual answers can no longer be read off).
func CompactLedger(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `WITH old AS (
			DELETE FROM points_ledger WHERE created_at < $1
				AND (user_id, reason, kids) IN (SELECT user_id, reason, kids FROM points_ledger WHERE created_at < $1
					GROUP BY user_id, reason, kids HAVING count(*) > 1)
			RETURNING tenant_id, user_id, points, reason, kids, created_at)
		INSERT INTO points_ledger (tenant_id, user_id, points, reason, kids, created_at)
		SELECT tenant_id, user_id, sum(points), reason, kids, max(created_at) FROM old GROUP BY tenant_id, user_id, reason, kids`, before)
	return tag.RowsAffected(), err
}

func GetInstanceForUpdate(ctx context.Context, q Q, id, userID uuid.UUID) (Instance, error) {
	rows, _ := q.Query(ctx, `SELECT `+instanceCols+` FROM question_instances WHERE id=$1 AND user_id=$2 FOR UPDATE`, id, userID)
	i, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Instance])
	return i, notFound(err)
}

// instanceTTL: SQL interval of an instance's answer time (answer_ttl_ms, NULL = defaultAnswerTTLMs).
const instanceTTL = `(coalesce(answer_ttl_ms, ` + defaultAnswerTTLMs + `) * interval '1 millisecond')`

// defaultAnswerTTLMs: the normal answer time (game.answerTTL) for instances without answer_ttl_ms.
const defaultAnswerTTLMs = "60000"

// maxAnswerTTL: the longest answer time an instance can have (kids mode) – lower bound for index-friendly scans.
const maxAnswerTTL = 10 * time.Minute

// GetOpenInstance returns a still open, non-expired question at now (prevents reload farming); the deadline is the
// instance's own answer time.
func GetOpenInstance(ctx context.Context, q Q, userID uuid.UUID, qotd bool, now time.Time) (Instance, error) {
	rows, _ := q.Query(ctx, `SELECT `+instanceCols+` FROM question_instances
		WHERE user_id=$1 AND result IS NULL AND is_qotd=$2 AND issued_at > $4 AND issued_at + `+instanceTTL+` > $3
		ORDER BY issued_at DESC LIMIT 1`,
		userID, qotd, now, now.Add(-maxAnswerTTL))
	i, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Instance])
	return i, notFound(err)
}

// AnswerTiming: timing of an answer (columns from migration 00015, contract with bot detection).
type AnswerTiming struct {
	ClientMs   *int // reported by the client (display → click)
	ScoreMs    *int // used for scoring
	AckMissing bool // no display confirmation → time from issued_at
}

// missed/penalty: what a wrong answer cost (missed = points a correct answer would have earned, penalty = deducted
// wrong-answer penalty) – refunded when a report on the question turns out to be justified (game.ResolveReports).
func CloseInstance(ctx context.Context, q Q, id uuid.UUID, result string, chosen *int, points int, at time.Time, tm AnswerTiming, missed, penalty int) error {
	_, err := q.Exec(ctx, `UPDATE question_instances SET result=$2, chosen_index=$3, points=$4, answered_at=$5,
		client_elapsed_ms=$6, score_ms=$7, ack_missing=$8, missed_points=$9, penalty=$10 WHERE id=$1`,
		id, result, chosen, points, at, tm.ClientMs, tm.ScoreMs, tm.AckMissing, missed, penalty)
	return err
}

// MarkShown sets shown_at once (client displayed question and images): at most issued_at + maxDelay,
// only for the person's open, non-expired questions (the instance's own answer time). Returns true if it was set.
func MarkShown(ctx context.Context, q Q, id, userID uuid.UUID, maxDelay time.Duration) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE question_instances SET shown_at = least(now(), issued_at + make_interval(secs => $3))
		WHERE id=$1 AND user_id=$2 AND result IS NULL AND shown_at IS NULL AND issued_at + `+instanceTTL+` > now()`,
		id, userID, maxDelay.Seconds())
	return tag.RowsAffected() == 1, err
}

// GetInstance returns an instance of the person (without lock).
func GetInstance(ctx context.Context, q Q, id, userID uuid.UUID) (Instance, error) {
	rows, _ := q.Query(ctx, `SELECT `+instanceCols+` FROM question_instances WHERE id=$1 AND user_id=$2`, id, userID)
	i, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Instance])
	return i, notFound(err)
}

// AbandonedInstances: the person's open questions issued after since whose answer time (own answer_ttl_ms) plus
// grace has passed at now (time expired, never answered). userID = uuid.Nil → all people of the tenant (lifecycle job).
type Abandoned struct {
	ID     uuid.UUID `db:"id"`
	UserID uuid.UUID `db:"user_id"`
}

func AbandonedInstances(ctx context.Context, q Q, userID uuid.UUID, since, now time.Time, grace time.Duration) ([]Abandoned, error) {
	sql := `SELECT id, user_id FROM question_instances WHERE result IS NULL AND issued_at > $1
		AND issued_at + ` + instanceTTL + ` + make_interval(secs => $3) <= $2`
	args := []any{since, now, grace.Seconds()}
	if userID != uuid.Nil {
		sql += ` AND user_id = $4`
		args = append(args, userID)
	}
	rows, _ := q.Query(ctx, sql+` ORDER BY issued_at`, args...)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Abandoned])
}

// ExpireOpenInstances marks old open tickets as expired.
func ExpireOpenInstances(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE question_instances SET result='expired' WHERE result IS NULL AND issued_at < $1`, before)
	return tag.RowsAffected(), err
}

// RecentAutogenSeen returns template|subject combinations the player has seen since since.
func RecentAutogenSeen(ctx context.Context, q Q, userID uuid.UUID, since time.Time) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT template, subject_id FROM question_instances
		WHERE user_id=$1 AND kind='auto' AND issued_at > $2`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var t string
		var s uuid.UUID
		if err := rows.Scan(&t, &s); err != nil {
			return nil, err
		}
		seen[t+"|"+s.String()] = true
	}
	return seen, rows.Err()
}

// RecentPersons: people (subject, shown person, creator) of a player's last n questions.
func RecentPersons(ctx context.Context, q Q, userID uuid.UUID, n int) (map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `SELECT i.subject_id, nullif(i.payload->'reveal'->>'userId','')::uuid, x.creator_id
		FROM (SELECT subject_id, payload, question_id FROM question_instances WHERE user_id=$1 ORDER BY issued_at DESC LIMIT $2) i
		LEFT JOIN questions x ON x.id = i.question_id`, userID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var a, b, c *uuid.UUID
		if err := rows.Scan(&a, &b, &c); err != nil {
			return nil, err
		}
		for _, id := range []*uuid.UUID{a, b, c} {
			if id != nil {
				out[*id] = true
			}
		}
	}
	return out, rows.Err()
}

// ---- Autogen stats ----

type AutogenStat struct {
	Template       string     `db:"template" json:"template"`
	SubjectID      uuid.UUID  `db:"subject_id" json:"subjectId"`
	SubjectName    *string    `db:"subject_name" json:"subjectName"`
	Plays          int        `db:"plays" json:"plays"`
	Correct        int        `db:"correct" json:"correct"`
	Skips          int        `db:"skips" json:"skips"`
	LastShownAt    *time.Time `db:"last_shown_at" json:"lastShownAt"`
	Disabled       bool       `db:"disabled" json:"disabled"`
	DisabledReason *string    `db:"disabled_reason" json:"disabledReason"`
}

func TouchAutogenShown(ctx context.Context, q Q, tenantID uuid.UUID, template string, subject uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO autogen_stats (tenant_id, template, subject_id, last_shown_at) VALUES ($1,$2,$3,now())
		ON CONFLICT (tenant_id, template, subject_id) DO UPDATE SET last_shown_at=now()`, tenantID, template, subject)
	return err
}

func RecordAutogenResult(ctx context.Context, q Q, tenantID uuid.UUID, template string, subject uuid.UUID, result string) (AutogenStat, error) {
	rows, _ := q.Query(ctx, `INSERT INTO autogen_stats (tenant_id, template, subject_id, plays, correct, skips, last_shown_at)
		VALUES ($1,$2,$3, ($4 <> 'skipped')::int, ($4 = 'correct')::int, ($4 = 'skipped')::int, now())
		ON CONFLICT (tenant_id, template, subject_id) DO UPDATE SET
			plays = autogen_stats.plays + ($4 <> 'skipped')::int,
			correct = autogen_stats.correct + ($4 = 'correct')::int,
			skips = autogen_stats.skips + ($4 = 'skipped')::int
		RETURNING template, subject_id, NULL::text AS subject_name, plays, correct, skips, last_shown_at, disabled, disabled_reason`,
		tenantID, template, subject, result)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[AutogenStat])
}

func SetAutogenDisabled(ctx context.Context, q Q, tenantID uuid.UUID, template string, subject uuid.UUID, disabled bool, reason *string) error {
	_, err := q.Exec(ctx, `INSERT INTO autogen_stats (tenant_id, template, subject_id, disabled, disabled_reason)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (tenant_id, template, subject_id)
		DO UPDATE SET disabled=$4, disabled_reason=$5`, tenantID, template, subject, disabled, reason)
	return err
}

func DisabledAutogen(ctx context.Context, q Q) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT template, subject_id FROM autogen_stats WHERE disabled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var t string
		var s uuid.UUID
		if err := rows.Scan(&t, &s); err != nil {
			return nil, err
		}
		out[t+"|"+s.String()] = true
	}
	return out, rows.Err()
}

func ListAutogenStats(ctx context.Context, q Q, template string, limit, offset int) ([]AutogenStat, int, error) {
	var total int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM autogen_stats WHERE ($1 = '' AND template NOT LIKE 'special:%' OR template = $1)`, template).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, _ := q.Query(ctx, `SELECT a.template, a.subject_id, u.display_name AS subject_name, a.plays, a.correct, a.skips,
		a.last_shown_at, a.disabled, a.disabled_reason
		FROM autogen_stats a LEFT JOIN users u ON u.id = a.subject_id
		WHERE ($1 = '' AND a.template NOT LIKE 'special:%' OR a.template = $1)
		ORDER BY a.disabled DESC, a.plays DESC LIMIT $2 OFFSET $3`, template, limit, offset)
	stats, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[AutogenStat])
	return stats, total, err
}

// AllAutogenStats for the lifecycle job.
func AllAutogenStats(ctx context.Context, q Q) ([]AutogenStat, error) {
	rows, _ := q.Query(ctx, `SELECT template, subject_id, NULL::text AS subject_name, plays, correct, skips, last_shown_at,
		disabled, disabled_reason FROM autogen_stats WHERE NOT disabled AND template NOT LIKE 'special:%'`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[AutogenStat])
}

// ---- Question of the Day ----

type QotD struct {
	TenantID     uuid.UUID   `db:"tenant_id"`
	Day          time.Time   `db:"day"`
	QuestionID   *uuid.UUID  `db:"question_id"`
	Template     *string     `db:"template"`
	SubjectID    *uuid.UUID  `db:"subject_id"`
	Payload      []byte      `db:"payload"` // StoredPayload (nil = legacy without freezing)
	CorrectIndex *int        `db:"correct_index"`
	Difficulty   int         `db:"difficulty"`
	OptionRefs   []uuid.UUID `db:"option_refs"` // uuid.Nil = answer without a person
}

const qotdCols = `tenant_id, day, question_id, template, subject_id, payload, correct_index, difficulty,
	coalesce(option_refs, '{}') AS option_refs`

func GetQotD(ctx context.Context, q Q, day time.Time) (QotD, error) {
	rows, _ := q.Query(ctx, `SELECT `+qotdCols+` FROM question_of_day WHERE day=$1`, day)
	x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[QotD])
	return x, notFound(err)
}

// SetQotD creates or replaces the question of the day (repair after import / legacy).
// CurrentPhotoKeys: the current photo key per owner (user or family person id; a family person with a login is
// keyed by the user id) – admin override photos first. Owners without a photo are missing.
func CurrentPhotoKeys(ctx context.Context, q Q, owners []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, `SELECT o, k FROM unnest($1::uuid[]) AS o, LATERAL (SELECT coalesce(
			(SELECT coalesce(u.overrides->>'photoKey', u.photo_key) FROM users u WHERE u.id = o),
			(SELECT p.photo_key FROM family_persons p WHERE (p.id = o OR p.user_id = o) AND p.photo_key IS NOT NULL LIMIT 1)) AS k) x
		WHERE k IS NOT NULL`, owners)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var o uuid.UUID
		var k string
		if err := rows.Scan(&o, &k); err != nil {
			return nil, err
		}
		out[o] = k
	}
	return out, rows.Err()
}

func SetQotD(ctx context.Context, q Q, x QotD, replace bool) error {
	conflict := `DO NOTHING`
	if replace {
		conflict = `DO UPDATE SET question_id=EXCLUDED.question_id, template=EXCLUDED.template, subject_id=EXCLUDED.subject_id,
			payload=EXCLUDED.payload, correct_index=EXCLUDED.correct_index, difficulty=EXCLUDED.difficulty,
			option_refs=EXCLUDED.option_refs, repaired_at=now()`
	}
	_, err := q.Exec(ctx, `INSERT INTO question_of_day (tenant_id, day, question_id, template, subject_id, payload, correct_index,
		difficulty, option_refs) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (tenant_id, day) `+conflict,
		x.TenantID, x.Day, x.QuestionID, x.Template, x.SubjectID, x.Payload, x.CorrectIndex, x.Difficulty, x.OptionRefs)
	return err
}

// QotDResult returns the player's result for today's QotD (nil = not played yet).
func QotDResult(ctx context.Context, q Q, userID uuid.UUID, since time.Time) (*Instance, error) {
	rows, _ := q.Query(ctx, `SELECT `+instanceCols+` FROM question_instances
		WHERE user_id=$1 AND is_qotd AND issued_at >= $2 ORDER BY issued_at DESC LIMIT 1`, userID, since)
	i, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Instance])
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &i, err
}

// ---- Leaderboard ----

type LeaderRow struct {
	UserID     uuid.UUID `db:"user_id" json:"userId"`
	Name       string    `db:"display_name" json:"name"`
	Department *string   `db:"department_name" json:"department"`
	PhotoKey   *string   `db:"photo_key" json:"-"`
	Photo      string    `db:"-" json:"photo,omitempty"`
	Level      int       `db:"level" json:"level"`
	Points     int64     `db:"points" json:"points"`
	Rank       int       `db:"-" json:"rank"`
	Kids       bool      `db:"-" json:"kids,omitempty"` // kids mode on (teddy next to the name; set by the handler)
}

// ledgerModeJoin / ledgerModeCond: only the points_ledger rows (alias l) of the player's current score mode count
// (kids mode: two scores, store/kids.go; company tenants: always the normal rows).
const (
	ledgerModeJoin = `LEFT JOIN player_stats lm ON lm.user_id = l.user_id`
	ledgerModeCond = `l.kids = coalesce(lm.kids_mode, false)`
)

// PointsSince/AllTimePoints/LeaderInfo/DepartmentLeaderboard: hidden people (leaderboard_hidden) don't count.
func PointsSince(ctx context.Context, q Q, since time.Time) (map[uuid.UUID]int64, error) {
	rows, err := q.Query(ctx, `SELECT l.user_id, sum(l.points) FROM points_ledger l JOIN users u ON u.id = l.user_id `+ledgerModeJoin+`
		WHERE l.created_at >= $1 AND `+ledgerModeCond+` AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL GROUP BY l.user_id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int64{}
	for rows.Next() {
		var id uuid.UUID
		var p int64
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

func AllTimePoints(ctx context.Context, q Q) (map[uuid.UUID]int64, error) {
	rows, err := q.Query(ctx, `SELECT s.user_id, s.points FROM player_stats s JOIN users u ON u.id = s.user_id
		WHERE s.points > 0 AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int64{}
	for rows.Next() {
		var id uuid.UUID
		var p int64
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

func LeaderInfo(ctx context.Context, q Q, ids []uuid.UUID) (map[uuid.UUID]LeaderRow, error) {
	rows, _ := q.Query(ctx, `SELECT u.id AS user_id, u.display_name, d.name AS department_name, u.photo_key,
		coalesce(s.level, 1) AS level, 0::bigint AS points
		FROM users u LEFT JOIN departments d ON d.id=u.department_id LEFT JOIN player_stats s ON s.user_id=u.id
		WHERE u.id = ANY($1) AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL`, ids)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[LeaderRow])
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]LeaderRow, len(list))
	for _, r := range list {
		out[r.UserID] = r
	}
	return out, nil
}

type DeptRow struct {
	Key        string  `db:"-" json:"key,omitempty"` // stable group key where names may repeat (family by=family: household id)
	Department string  `db:"department" json:"department"`
	Points     int64   `db:"points" json:"points"`
	Players    int     `db:"players" json:"players"`
	PerPlayer  float64 `db:"per_player" json:"perPlayer"`
}

// FamilyGroupLeaderboard: family edition counterpart of the department ranking – players grouped by the residence
// (public and not of minors, like the residence questions) or by the surname of their linked person. The group name
// is returned in DeptRow.Department.
func FamilyGroupLeaderboard(ctx context.Context, q Q, since time.Time, by string, minorAge int) ([]DeptRow, error) {
	return FamilyGroupLeaderboardFor(ctx, q, since, by, minorAge, nil)
}

// FamilyGroupLeaderboardFor: FamilyGroupLeaderboard counting only players whose linked person is in persons (family
// visibility filter: the viewer's visible persons; nil = everyone).
func FamilyGroupLeaderboardFor(ctx context.Context, q Q, since time.Time, by string, minorAge int, persons []uuid.UUID) ([]DeptRow, error) {
	col, args := `NULLIF(trim(p.surname), '')`, []any{since, persons}
	if by == "residence" {
		args = append(args, minorAge)
		// minors: year-only birth dates count from January 1 (family/partialdate.go); NULL (unknown) never matches
		col = `CASE WHEN 'residence' = ANY(p.private_fields) OR COALESCE(p.birth_date, make_date(p.birth_year::int, 1, 1)) > (now() - make_interval(years => $3))::date
			THEN NULL ELSE NULLIF(trim(p.residence), '') END`
	}
	rows, _ := q.Query(ctx, `SELECT g.name AS department, sum(l.points)::bigint AS points,
		count(DISTINCT l.user_id)::int AS players, (sum(l.points)::float / count(DISTINCT l.user_id)) AS per_player
		FROM points_ledger l JOIN users u ON u.id=l.user_id `+ledgerModeJoin+`
		JOIN LATERAL (SELECT `+col+` AS name FROM family_persons p WHERE p.user_id=u.id AND p.deleted_at IS NULL
			AND ($2::uuid[] IS NULL OR p.id = ANY($2::uuid[]))) g ON g.name IS NOT NULL
		WHERE l.created_at >= $1 AND `+ledgerModeCond+` AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL
		GROUP BY g.name ORDER BY points DESC LIMIT 20`, args...)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[DeptRow])
}

// PersonPoints: points of one player in a period together with their linked family person.
type PersonPoints struct {
	UserID   uuid.UUID `db:"user_id"`
	PersonID uuid.UUID `db:"person_id"`
	Points   int64     `db:"points"`
}

// FamilyPersonPoints: points per player (with a linked family person) earned since `since` – the input of the
// household ranking (by=family), which is grouped in Go on the kinship graph. Only players whose linked person is
// in persons count (family visibility filter; nil = everyone).
func FamilyPersonPoints(ctx context.Context, q Q, since time.Time, persons []uuid.UUID) ([]PersonPoints, error) {
	rows, _ := q.Query(ctx, `SELECT l.user_id, p.id AS person_id, sum(l.points)::bigint AS points
		FROM points_ledger l JOIN users u ON u.id=l.user_id `+ledgerModeJoin+`
		JOIN family_persons p ON p.user_id=u.id AND p.deleted_at IS NULL AND ($2::uuid[] IS NULL OR p.id = ANY($2::uuid[]))
		WHERE l.created_at >= $1 AND `+ledgerModeCond+` AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL
		GROUP BY l.user_id, p.id`, since, persons)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[PersonPoints])
}

// HouseholdLeaderboard: players grouped by the household ("Familie <Surname>", family.Graph.HouseholdOf) of their
// linked person – top 20 by points. Department = the household's surname (may be ""), Key = the household id: the
// head's person id, or the first member sees() accepts when the head is outside the viewer's range (nil sees =
// everyone), so no invisible person id leaks.
func HouseholdLeaderboard(g *family.Graph, pts []PersonPoints, sees func(uuid.UUID) bool) []DeptRow {
	type agg struct {
		row     DeptRow
		players map[uuid.UUID]bool
	}
	groups := map[uuid.UUID]*agg{}
	var order []uuid.UUID
	for _, p := range pts {
		h := g.HouseholdOf(p.PersonID)
		if h == nil {
			continue
		}
		a := groups[h.ID]
		if a == nil {
			key := h.Head
			if sees != nil && !sees(key) {
				key = p.PersonID
				for _, m := range h.Members {
					if sees(m) {
						key = m
						break
					}
				}
			}
			a = &agg{row: DeptRow{Key: key.String(), Department: h.Surname}, players: map[uuid.UUID]bool{}}
			groups[h.ID] = a
			order = append(order, h.ID)
		}
		a.row.Points += p.Points
		a.players[p.UserID] = true
	}
	// several households with the same surname: "Brandt (Bernd)" – the head's given name, only when the viewer sees him
	count := map[string]int{}
	for _, id := range order {
		count[strings.ToLower(groups[id].row.Department)]++
	}
	out := make([]DeptRow, 0, len(groups))
	for _, id := range order {
		a := groups[id]
		a.row.Players = len(a.players)
		a.row.PerPlayer = float64(a.row.Points) / float64(a.row.Players)
		if h := g.HouseholdOf(id); h != nil && a.row.Department != "" && count[strings.ToLower(a.row.Department)] > 1 &&
			(sees == nil || sees(h.Head)) {
			if head := g.Person(h.Head); head != nil && head.GivenName != "" {
				a.row.Department += " (" + head.GivenName + ")"
			}
		}
		out = append(out, a.row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Points != out[j].Points {
			return out[i].Points > out[j].Points
		}
		if out[i].Department != out[j].Department {
			return out[i].Department < out[j].Department
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// LocationLeaderboard: company players grouped by their location (users.location); the location name is returned
// in DeptRow.Department. People without a location don't count.
func LocationLeaderboard(ctx context.Context, q Q, since time.Time) ([]DeptRow, error) {
	rows, _ := q.Query(ctx, `SELECT NULLIF(trim(u.location), '') AS department, sum(l.points)::bigint AS points,
		count(DISTINCT l.user_id)::int AS players, (sum(l.points)::float / count(DISTINCT l.user_id)) AS per_player
		FROM points_ledger l JOIN users u ON u.id=l.user_id `+ledgerModeJoin+`
		WHERE l.created_at >= $1 AND `+ledgerModeCond+` AND NULLIF(trim(u.location), '') IS NOT NULL
		AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL
		GROUP BY 1 ORDER BY points DESC LIMIT 20`, since)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[DeptRow])
}

func DepartmentLeaderboard(ctx context.Context, q Q, since time.Time) ([]DeptRow, error) {
	rows, _ := q.Query(ctx, `SELECT d.name AS department, sum(l.points)::bigint AS points,
		count(DISTINCT l.user_id)::int AS players, (sum(l.points)::float / count(DISTINCT l.user_id)) AS per_player
		FROM points_ledger l JOIN users u ON u.id=l.user_id JOIN departments d ON d.id=u.department_id `+ledgerModeJoin+`
		WHERE l.created_at >= $1 AND `+ledgerModeCond+` AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND u.deleted_at IS NULL GROUP BY d.name ORDER BY points DESC LIMIT 20`, since)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[DeptRow])
}

// RecordEggWin counts a solve of the hidden org chart bonus for the tenant-local day (easter_egg_wins) and adds
// points to the day's total only while the round is within rewarded. Returns the 1-based round of this solve
// (concurrent solves serialize on the row).
func RecordEggWin(ctx context.Context, q Q, tenantID, userID uuid.UUID, day string, people, points, rewarded int) (int, error) {
	var round int
	err := q.QueryRow(ctx, `INSERT INTO easter_egg_wins (tenant_id, user_id, day, people, points, wins) VALUES ($1,$2,$3::date,$4,$5,1)
		ON CONFLICT (tenant_id, user_id, day) DO UPDATE SET wins = easter_egg_wins.wins + 1, people = EXCLUDED.people,
			points = easter_egg_wins.points + CASE WHEN easter_egg_wins.wins < $6 THEN EXCLUDED.points ELSE 0 END
		RETURNING wins`, tenantID, userID, day, people, points, rewarded).Scan(&round)
	return round, err
}

// RecordEggBoardWin counts a solve of the hidden org chart "board meeting" bonus for the tenant-local day
// (easter_egg_wins.board_wins, own counter next to the team solves) and adds points to board_points for the first
// solve only. Returns the solve number of the day (1 = rewarded).
func RecordEggBoardWin(ctx context.Context, q Q, tenantID, userID uuid.UUID, day string, points int) (int, error) {
	var round int
	err := q.QueryRow(ctx, `INSERT INTO easter_egg_wins (tenant_id, user_id, day, people, points, wins, board_wins, board_points)
		VALUES ($1,$2,$3::date,0,0,0,1,$4)
		ON CONFLICT (tenant_id, user_id, day) DO UPDATE SET board_wins = easter_egg_wins.board_wins + 1,
			board_points = easter_egg_wins.board_points + CASE WHEN easter_egg_wins.board_wins = 0 THEN EXCLUDED.board_points ELSE 0 END
		RETURNING board_wins`, tenantID, userID, day, points).Scan(&round)
	return round, err
}
