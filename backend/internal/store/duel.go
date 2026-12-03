package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Live 1:1 duel (game/duel.go) ----

// Duel statuses.
const (
	DuelPending   = "pending"
	DuelRunning   = "running"
	DuelFinished  = "finished"
	DuelCancelled = "cancelled"
)

// DuelOption: one answer option of a duel question (stored server-side incl. the person behind it).
type DuelOption struct {
	De     string     `json:"de"`
	En     string     `json:"en"`
	Image  string     `json:"image,omitempty"` // media key
	Ref    *uuid.UUID `json:"ref,omitempty"`
	Person bool       `json:"person,omitempty"`
}

// DuelQuestion: one generated duel question with the correct index and the reveal (never sent as is).
type DuelQuestion struct {
	Template     string       `json:"template,omitempty"`
	Category     string       `json:"category,omitempty"`
	TextDe       string       `json:"textDe"`
	TextEn       string       `json:"textEn"`
	Image        string       `json:"image,omitempty"` // media key
	Options      []DuelOption `json:"options"`
	Correct      int          `json:"correct"`
	Difficulty   int          `json:"difficulty"`
	PhotoOnly    bool         `json:"photoOnly,omitempty"`
	PointsFactor float64      `json:"pointsFactor,omitempty"`
	Subject      *uuid.UUID   `json:"subject,omitempty"`
	Reveal       *Reveal      `json:"reveal,omitempty"`
	Mature       bool         `json:"mature,omitempty"` // only for players aged 14+ ("E" badge)
}

// Duel: one match (table duels).
type Duel struct {
	ID            uuid.UUID
	TenantID      uuid.UUID
	PlayerA       uuid.UUID
	PlayerB       uuid.UUID
	Status        string
	ReadyA        bool
	ReadyB        bool
	ReadyDeadline time.Time
	Questions     []DuelQuestion
	Idx           int
	StartsAt      *time.Time
	Deadline      *time.Time
	RevealUntil   *time.Time
	CreatedAt     time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	Winner        *uuid.UUID
	ForfeitBy     *uuid.UUID
	CancelledBy   *uuid.UUID
	Bonus         int
	QuestionMs    *int // shared clock per question (nil = the normal 30 s; 60 s with a kid, game/kids.go)
	KidsA         bool // player A was in kids mode when the match was created
	KidsB         bool
	LeftA         *time.Time // player A left the duel page (running duel or result screen; not a forfeit)
	LeftB         *time.Time
}

// Left: when userID left the duel page (nil = still there).
func (d Duel) Left(userID uuid.UUID) *time.Time {
	if userID == d.PlayerA {
		return d.LeftA
	}
	if userID == d.PlayerB {
		return d.LeftB
	}
	return nil
}

// Kids: the player's kids flag fixed at match creation.
func (d Duel) Kids(userID uuid.UUID) bool {
	if userID == d.PlayerA {
		return d.KidsA
	}
	return userID == d.PlayerB && d.KidsB
}

// Active: pending or running.
func (d Duel) Active() bool { return d.Status == DuelPending || d.Status == DuelRunning }

// Other: the opponent of userID.
func (d Duel) Other(userID uuid.UUID) uuid.UUID {
	if userID == d.PlayerA {
		return d.PlayerB
	}
	return d.PlayerA
}

// DuelAnswer: one player's answer to one duel question (Choice nil = timeout).
type DuelAnswer struct {
	Idx        int
	UserID     uuid.UUID
	Choice     *int
	Correct    bool
	Points     int
	ElapsedMs  *int
	AnsweredAt time.Time
}

const duelCols = `id, tenant_id, player_a, player_b, status, ready_a, ready_b, ready_deadline, questions, idx, starts_at,
	deadline, reveal_until, created_at, started_at, finished_at, winner, forfeit_by, cancelled_by, bonus,
	question_ms, kids_a, kids_b, left_a, left_b`

func scanDuel(row pgx.Row) (Duel, error) {
	var d Duel
	var qs []byte
	err := row.Scan(&d.ID, &d.TenantID, &d.PlayerA, &d.PlayerB, &d.Status, &d.ReadyA, &d.ReadyB, &d.ReadyDeadline, &qs, &d.Idx,
		&d.StartsAt, &d.Deadline, &d.RevealUntil, &d.CreatedAt, &d.StartedAt, &d.FinishedAt, &d.Winner, &d.ForfeitBy,
		&d.CancelledBy, &d.Bonus, &d.QuestionMs, &d.KidsA, &d.KidsB, &d.LeftA, &d.LeftB)
	if err != nil {
		return d, notFound(err)
	}
	if err := json.Unmarshal(qs, &d.Questions); err != nil {
		return d, err
	}
	return d, nil
}

// DuelClock: kids settings of a new duel (question time, nil = default; the players' kids flags).
type DuelClock struct {
	QuestionMs   *int
	KidsA, KidsB bool
}

// InsertDuel creates a pending duel; returns it with id and timestamps.
func InsertDuel(ctx context.Context, q Q, tenantID, a, b uuid.UUID, readyDeadline time.Time, qs []DuelQuestion, c DuelClock) (Duel, error) {
	raw, err := json.Marshal(qs)
	if err != nil {
		return Duel{}, err
	}
	return scanDuel(q.QueryRow(ctx, `INSERT INTO duels (tenant_id, player_a, player_b, ready_deadline, questions, question_ms, kids_a, kids_b)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+duelCols, tenantID, a, b, readyDeadline, raw, c.QuestionMs, c.KidsA, c.KidsB))
}

// GetDuel loads a duel (forUpdate: row lock until the end of the transaction).
func GetDuel(ctx context.Context, q Q, id uuid.UUID, forUpdate bool) (Duel, error) {
	sql := `SELECT ` + duelCols + ` FROM duels WHERE id=$1`
	if forUpdate {
		sql += ` FOR UPDATE`
	}
	return scanDuel(q.QueryRow(ctx, sql, id))
}

// ActiveDuelID: the user's pending/running duel (ErrNotFound if none).
func ActiveDuelID(ctx context.Context, q Q, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM duels WHERE (player_a=$1 OR player_b=$1) AND status IN ('pending','running')
		ORDER BY created_at DESC LIMIT 1`, userID).Scan(&id)
	return id, notFound(err)
}

// LatestDuelID: the user's most recent duel (any status; ErrNotFound if none).
func LatestDuelID(ctx context.Context, q Q, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM duels WHERE player_a=$1 OR player_b=$1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&id)
	return id, notFound(err)
}

// SaveDuel writes the mutable state of a duel.
func SaveDuel(ctx context.Context, q Q, d Duel) error {
	_, err := q.Exec(ctx, `UPDATE duels SET status=$2, ready_a=$3, ready_b=$4, idx=$5, starts_at=$6, deadline=$7, reveal_until=$8,
		started_at=$9, finished_at=$10, winner=$11, forfeit_by=$12, cancelled_by=$13, bonus=$14 WHERE id=$1`,
		d.ID, d.Status, d.ReadyA, d.ReadyB, d.Idx, d.StartsAt, d.Deadline, d.RevealUntil, d.StartedAt, d.FinishedAt,
		d.Winner, d.ForfeitBy, d.CancelledBy, d.Bonus)
	if err != nil || d.Status != DuelFinished || d.FinishedAt == nil {
		return err
	}
	// summary for the 1:1 leaderboard (kept after the duel itself is deleted, see migration 00072)
	_, err = q.Exec(ctx, `INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at)
		SELECT tenant_id, id, player_a, player_b, winner, finished_at FROM duels WHERE id=$1 ON CONFLICT (duel_id) DO NOTHING`, d.ID)
	return err
}

// SetDuelLeft records (at) or clears (nil) that player A (isA) or B left the duel page.
func SetDuelLeft(ctx context.Context, q Q, id uuid.UUID, isA bool, at *time.Time) error {
	col := "left_b"
	if isA {
		col = "left_a"
	}
	_, err := q.Exec(ctx, `UPDATE duels SET `+col+`=$2 WHERE id=$1`, id, at)
	return err
}

// DuelBoardRow: one player on the 1:1 leaderboard (finished duels since the period start).
type DuelBoardRow struct {
	UserID   uuid.UUID `json:"userId"`
	Name     string    `json:"name"`
	PhotoKey *string   `json:"-"`
	Photo    string    `json:"photo,omitempty"`
	Played   int       `json:"played"`
	Wins     int       `json:"wins"`
	Rank     int       `json:"rank"`
	Kids     bool      `json:"kids,omitempty"` // kids mode on (teddy next to the name)
}

// DuelLeaderboard: players by duels won (then played, fewer = better ratio) in finished duels since since. Players
// hidden from the leaderboards (bot detection) are left out.
func DuelLeaderboard(ctx context.Context, q Q, since time.Time) ([]DuelBoardRow, error) {
	rows, err := q.Query(ctx, `WITH p AS (
			SELECT player_a AS uid, winner FROM duel_results WHERE finished_at >= $1
			UNION ALL SELECT player_b, winner FROM duel_results WHERE finished_at >= $1)
		SELECT u.id, u.display_name, coalesce(u.overrides->>'photoKey', u.photo_key, (SELECT fp.photo_key FROM family_persons fp
			WHERE fp.user_id = u.id AND fp.photo_key IS NOT NULL AND fp.deleted_at IS NULL LIMIT 1)),
			count(*), count(*) FILTER (WHERE p.winner = p.uid)
		FROM p JOIN users u ON u.id = p.uid
		WHERE NOT coalesce(u.leaderboard_hidden, false)
		GROUP BY u.id, u.display_name, u.overrides, u.photo_key
		ORDER BY count(*) FILTER (WHERE p.winner = p.uid) DESC, count(*) ASC, u.display_name`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuelBoardRow
	for rows.Next() {
		var r DuelBoardRow
		if err := rows.Scan(&r.UserID, &r.Name, &r.PhotoKey, &r.Played, &r.Wins); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DuelAnswers: all answers of a duel (ordered by question, then answer time).
func DuelAnswers(ctx context.Context, q Q, duelID uuid.UUID) ([]DuelAnswer, error) {
	rows, err := q.Query(ctx, `SELECT idx, user_id, choice, correct, points, elapsed_ms, answered_at FROM duel_answers
		WHERE duel_id=$1 ORDER BY idx, answered_at`, duelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuelAnswer
	for rows.Next() {
		var a DuelAnswer
		if err := rows.Scan(&a.Idx, &a.UserID, &a.Choice, &a.Correct, &a.Points, &a.ElapsedMs, &a.AnsweredAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// InsertDuelAnswer stores an answer; false if the player already answered that question.
func InsertDuelAnswer(ctx context.Context, q Q, tenantID, duelID uuid.UUID, a DuelAnswer) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO duel_answers (tenant_id, duel_id, idx, user_id, choice, correct, points, elapsed_ms, answered_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`,
		tenantID, duelID, a.Idx, a.UserID, a.Choice, a.Correct, a.Points, a.ElapsedMs, a.AnsweredAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ---- Waiting list ----

// DuelQueueEntry: a waiting player with what the list shows.
type DuelQueueEntry struct {
	UserID   uuid.UUID
	Name     string
	PhotoKey *string
	Level    int
	JoinedAt time.Time
}

// JoinDuelQueue: join or heartbeat (joined_at stays on a heartbeat unless the entry had expired).
func JoinDuelQueue(ctx context.Context, q Q, tenantID, userID uuid.UUID, now, staleBefore time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO duel_queue (tenant_id, user_id, joined_at, last_seen) VALUES ($1,$2,$3,$3)
		ON CONFLICT (user_id) DO UPDATE SET last_seen=$3,
			joined_at = CASE WHEN duel_queue.last_seen < $4 THEN $3 ELSE duel_queue.joined_at END`, tenantID, userID, now, staleBefore)
	return err
}

// LeaveDuelQueue removes the user from the waiting list (true if there was a fresh entry).
func LeaveDuelQueue(ctx context.Context, q Q, userID uuid.UUID, staleBefore time.Time) (bool, error) {
	var fresh bool
	err := q.QueryRow(ctx, `DELETE FROM duel_queue WHERE user_id=$1 RETURNING last_seen >= $2`, userID, staleBefore).Scan(&fresh)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return fresh, err
}

// DuelQueueJoinedAt: the user's fresh queue entry (nil = not waiting).
func DuelQueueJoinedAt(ctx context.Context, q Q, userID uuid.UUID, staleBefore time.Time) (*time.Time, error) {
	var at time.Time
	err := q.QueryRow(ctx, `SELECT joined_at FROM duel_queue WHERE user_id=$1 AND last_seen >= $2`, userID, staleBefore).Scan(&at)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &at, err
}

// LockDuelQueue locks the fresh queue rows of the given users (sorted → no deadlocks) and returns who is waiting.
func LockDuelQueue(ctx context.Context, q Q, users []uuid.UUID, staleBefore time.Time) (map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `SELECT user_id FROM duel_queue WHERE user_id = ANY($1) AND last_seen >= $2
		ORDER BY user_id FOR UPDATE`, users, staleBefore)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// ExpireDuelQueue deletes stale waiting list entries; returns how many.
func ExpireDuelQueue(ctx context.Context, q Q, staleBefore time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM duel_queue WHERE last_seen < $1`, staleBefore)
	return tag.RowsAffected(), err
}

// DuelQueue: the fresh entries of the tenant's waiting list (oldest first).
func DuelQueue(ctx context.Context, q Q, staleBefore time.Time) ([]DuelQueueEntry, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.display_name, coalesce(u.overrides->>'photoKey', u.photo_key, (SELECT fp.photo_key FROM family_persons fp
			WHERE fp.user_id = u.id AND fp.photo_key IS NOT NULL AND fp.deleted_at IS NULL LIMIT 1)), coalesce(s.level, 1), w.joined_at
		FROM duel_queue w JOIN users u ON u.id = w.user_id LEFT JOIN player_stats s ON s.user_id = u.id
		WHERE w.last_seen >= $1 AND u.account_enabled AND NOT u.user_opt_out AND NOT u.admin_opt_out AND u.deleted_at IS NULL
		ORDER BY w.joined_at, u.id`, staleBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuelQueueEntry
	for rows.Next() {
		var e DuelQueueEntry
		if err := rows.Scan(&e.UserID, &e.Name, &e.PhotoKey, &e.Level, &e.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DuelPlayer: name, photo and level of a duelist. Name and photo as everywhere else in the app (leaderboard,
// people pages): users.display_name and the current photo (admin override, own photo, else the linked family
// person's photo – the same keys store.CurrentPhotoKeys resolves), served via /api/media/<key>.
type DuelPlayer struct {
	ID       uuid.UUID
	Name     string
	PhotoKey *string
	Level    int
}

// DuelPlayers loads the duelists' display data.
func DuelPlayers(ctx context.Context, q Q, ids ...uuid.UUID) (map[uuid.UUID]DuelPlayer, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.display_name, coalesce(u.overrides->>'photoKey', u.photo_key, (SELECT fp.photo_key FROM family_persons fp
			WHERE fp.user_id = u.id AND fp.photo_key IS NOT NULL AND fp.deleted_at IS NULL LIMIT 1)), coalesce(s.level, 1)
		FROM users u LEFT JOIN player_stats s ON s.user_id = u.id WHERE u.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]DuelPlayer{}
	for rows.Next() {
		var p DuelPlayer
		if err := rows.Scan(&p.ID, &p.Name, &p.PhotoKey, &p.Level); err != nil {
			return nil, err
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}

// DuelHistoryRow: one finished duel from the perspective of a player.
type DuelHistoryRow struct {
	ID              uuid.UUID
	OpponentID      uuid.UUID
	OpponentName    string
	OpponentPhoto   *string
	FinishedAt      time.Time
	MyCorrect       int
	OpponentCorrect int
	MyPoints        int
	OpponentPoints  int
	Winner          *uuid.UUID
	ForfeitBy       *uuid.UUID
	Bonus           int
}

// DuelHistory: the user's last finished duels (newest first).
func DuelHistory(ctx context.Context, q Q, userID uuid.UUID, limit int) ([]DuelHistoryRow, error) {
	rows, err := q.Query(ctx, `SELECT d.id, o.id, o.display_name, coalesce(o.overrides->>'photoKey', o.photo_key, (SELECT fp.photo_key FROM family_persons fp
			WHERE fp.user_id = o.id AND fp.photo_key IS NOT NULL AND fp.deleted_at IS NULL LIMIT 1)), d.finished_at, d.winner, d.forfeit_by, d.bonus,
			coalesce((SELECT count(*) FILTER (WHERE a.correct) FROM duel_answers a WHERE a.duel_id=d.id AND a.user_id=$1), 0),
			coalesce((SELECT count(*) FILTER (WHERE a.correct) FROM duel_answers a WHERE a.duel_id=d.id AND a.user_id=o.id), 0),
			coalesce((SELECT sum(a.points) FROM duel_answers a WHERE a.duel_id=d.id AND a.user_id=$1), 0),
			coalesce((SELECT sum(a.points) FROM duel_answers a WHERE a.duel_id=d.id AND a.user_id=o.id), 0)
		FROM duels d JOIN users o ON o.id = CASE WHEN d.player_a=$1 THEN d.player_b ELSE d.player_a END
		WHERE (d.player_a=$1 OR d.player_b=$1) AND d.status='finished'
		ORDER BY d.finished_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuelHistoryRow
	for rows.Next() {
		var h DuelHistoryRow
		if err := rows.Scan(&h.ID, &h.OpponentID, &h.OpponentName, &h.OpponentPhoto, &h.FinishedAt, &h.Winner, &h.ForfeitBy, &h.Bonus,
			&h.MyCorrect, &h.OpponentCorrect, &h.MyPoints, &h.OpponentPoints); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DeleteOldDuels deletes duels (incl. their answers) created before before – privacy: individual answers are kept
// only AnswerRetention (game/privacy.go). Active duels are never that old.
func DeleteOldDuels(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM duels WHERE created_at < $1`, before)
	return tag.RowsAffected(), err
}

// DuelSeenQuestion: a question one of the players already had (normal game instance or an earlier duel) – text,
// image key and the correct answer identify it (the same automatic question renders identically).
type DuelSeenQuestion struct {
	TextDe, Image, CorrectDe string
	Duel                     bool // from an earlier duel (otherwise the normal game)
}

// DuelSeenQuestions: the questions still stored in the players' histories – their question instances and the
// questions of their earlier duels (both are kept AnswerRetention).
func DuelSeenQuestions(ctx context.Context, q Q, users []uuid.UUID) ([]DuelSeenQuestion, error) {
	rows, err := q.Query(ctx, `SELECT coalesce(payload->>'textDe', ''), coalesce(payload->>'image', ''),
			coalesce(payload->'options'->correct_index->>'de', ''), false
		FROM question_instances WHERE user_id = ANY($1)
		UNION
		SELECT coalesce(x->>'textDe', ''), coalesce(x->>'image', ''), coalesce(x->'options'->((x->>'correct')::int)->>'de', ''), true
		FROM duels d, jsonb_array_elements(d.questions) x
		WHERE (d.player_a = ANY($1) OR d.player_b = ANY($1)) AND d.status IN ('running', 'finished')`, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuelSeenQuestion
	for rows.Next() {
		var s DuelSeenQuestion
		if err := rows.Scan(&s.TextDe, &s.Image, &s.CorrectDe, &s.Duel); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
