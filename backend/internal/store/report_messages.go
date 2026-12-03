package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Conversation on question reports (migration 00060) ----
//
// One thread per question_reports row (= one reporter). Staff (moderators/admins) start it, the reporter answers
// with text and/or an outcome. read_at marks the message as read by its recipient (staff message → reporter,
// player message → staff).

const (
	ReportMsgStaff  = "staff"
	ReportMsgPlayer = "player"

	ReportMsgMessage     = "message"
	ReportMsgResolved    = "resolved"
	ReportMsgStillBroken = "still_broken"
	// ReportMsgReward: system message (no author, role staff) about the points credited for a justified report;
	// it does not change the thread state.
	ReportMsgReward = "reward"

	// ReportMessageMax: maximum length of a message body (runes; DB check counts characters).
	ReportMessageMax = 2000
)

// Thread states (derived from the latest message).
const (
	ThreadNone          = "none"           // no messages yet
	ThreadWaitingPlayer = "waiting_player" // latest message is from staff
	ThreadWaitingStaff  = "waiting_staff"  // latest message is a plain player reply
	ThreadStillBroken   = "still_broken"   // the reporter says the problem persists
	ThreadResolved      = "resolved"       // the reporter confirmed the fix (thread closed until staff writes again)
)

// ThreadMessage: one message of a report thread (report_messages) or question thread (question_messages).
type ThreadMessage struct {
	ID         uuid.UUID  `db:"id" json:"id"`
	ThreadID   uuid.UUID  `db:"thread_id" json:"-"` // report_id / question_id`
	AuthorID   *uuid.UUID `db:"author_id" json:"-"`
	AuthorName *string    `db:"author_name" json:"authorName,omitempty"` // staff views only
	AuthorRole string     `db:"author_role" json:"authorRole"`
	Body       string     `db:"body" json:"body"`
	Kind       string     `db:"kind" json:"kind"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	ReadAt     *time.Time `db:"read_at" json:"readAt"`
}

// ReportMessage: message of a report thread.
type ReportMessage = ThreadMessage

// threadTable: storage of one kind of thread (table + the column that identifies the thread).
type threadTable struct{ table, key string }

var (
	reportThreads   = threadTable{"report_messages", "report_id"}
	questionThreads = threadTable{"question_messages", "question_id"}
)

func (tt threadTable) cols() string {
	return `m.id, m.` + tt.key + ` AS thread_id, m.author_id, u.display_name AS author_name, m.author_role, m.body, m.kind,
		m.created_at, m.read_at`
}

func (tt threadTable) insert(ctx context.Context, q Q, tenantID, threadID, authorID uuid.UUID, role, body, kind string) (ThreadMessage, error) {
	var author any = authorID
	if authorID == uuid.Nil { // system message (automatic moderation): no author
		author = nil
	}
	rows, _ := q.Query(ctx, `INSERT INTO `+tt.table+` (tenant_id, `+tt.key+`, author_id, author_role, body, kind)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id, `+tt.key+` AS thread_id, author_id, NULL::text AS author_name, author_role,
		body, kind, created_at, read_at`, tenantID, threadID, author, role, body, kind)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[ThreadMessage])
}

func (tt threadTable) list(ctx context.Context, q Q, threadID uuid.UUID) ([]ThreadMessage, error) {
	rows, _ := q.Query(ctx, `SELECT `+tt.cols()+` FROM `+tt.table+` m LEFT JOIN users u ON u.id = m.author_id
		WHERE m.`+tt.key+`=$1 ORDER BY m.created_at, m.id`, threadID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[ThreadMessage])
}

func (tt threadTable) markRead(ctx context.Context, q Q, threadID uuid.UUID, fromRole string) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE `+tt.table+` SET read_at=now() WHERE `+tt.key+`=$1 AND author_role=$2 AND read_at IS NULL`,
		threadID, fromRole)
	return tag.RowsAffected(), err
}

func (tt threadTable) summaries(ctx context.Context, q Q, ids []uuid.UUID, state func([]ThreadMessage) string) (map[uuid.UUID]*ThreadSummary, error) {
	out := map[uuid.UUID]*ThreadSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, _ := q.Query(ctx, `SELECT `+tt.cols()+` FROM `+tt.table+` m LEFT JOIN users u ON u.id = m.author_id
		WHERE m.`+tt.key+` = ANY($1) ORDER BY m.`+tt.key+`, m.created_at, m.id`, ids)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByName[ThreadMessage])
	if err != nil {
		return nil, err
	}
	byThread := map[uuid.UUID][]ThreadMessage{}
	for _, m := range list {
		byThread[m.ThreadID] = append(byThread[m.ThreadID], m)
	}
	for id, msgs := range byThread {
		s := &ThreadSummary{Messages: len(msgs), State: state(msgs)}
		for _, m := range msgs {
			if m.AuthorRole == ReportMsgPlayer && m.ReadAt == nil {
				s.UnreadFromPlayer++
			}
		}
		last := msgs[len(msgs)-1]
		s.Last = &last
		out[id] = s
	}
	return out, nil
}

// HasStaffMessage: does the thread contain a staff message (players/creators can only answer, never start)?
func HasStaffMessage(msgs []ThreadMessage) bool {
	for _, m := range msgs {
		if m.AuthorRole == ReportMsgStaff {
			return true
		}
	}
	return false
}

// ThreadState derives the thread state from the messages (chronological order); reward notices are ignored.
func ThreadState(msgs []ReportMessage) string {
	i := len(msgs) - 1
	for i >= 0 && msgs[i].Kind == ReportMsgReward {
		i--
	}
	if i < 0 {
		return ThreadNone
	}
	last := msgs[i]
	switch {
	case last.AuthorRole == ReportMsgStaff:
		return ThreadWaitingPlayer
	case last.Kind == ReportMsgResolved:
		return ThreadResolved
	case last.Kind == ReportMsgStillBroken:
		return ThreadStillBroken
	}
	return ThreadWaitingStaff
}

// ReportBrief: the report fields a thread needs.
type ReportBrief struct {
	ID         uuid.UUID `db:"id"`
	ReporterID uuid.UUID `db:"reporter_id"`
	Key        string    `db:"question_key"`
	Kind       string    `db:"kind"`
	Template   *string   `db:"template"`
	TextDe     string    `db:"text_de"`
	TextEn     string    `db:"text_en"`
	Reason     string    `db:"reason"`
	Comment    string    `db:"comment"`
	Status     string    `db:"status"`
	CreatedAt  time.Time `db:"created_at"`
	// justified report: total credited and its refund part (nil = not rewarded)
	RewardPoints *int `db:"reward_points"`
	RewardRefund *int `db:"reward_refund"`
}

const reportBriefCols = `id, reporter_id, question_key, kind, template, text_de, text_en, reason, comment, status, created_at,
	reward_points, reward_refund`

// GetReportBrief loads a report (ErrNotFound if missing).
func GetReportBrief(ctx context.Context, q Q, id uuid.UUID) (ReportBrief, error) {
	rows, _ := q.Query(ctx, `SELECT `+reportBriefCols+` FROM question_reports WHERE id=$1`, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[ReportBrief])
	return r, notFound(err)
}

// InsertReportMessage stores a message of a report thread.
func InsertReportMessage(ctx context.Context, q Q, tenantID, reportID, authorID uuid.UUID, role, body, kind string) (ReportMessage, error) {
	return reportThreads.insert(ctx, q, tenantID, reportID, authorID, role, body, kind)
}

// ListReportMessages: the thread of a report in chronological order (with author names for staff views).
func ListReportMessages(ctx context.Context, q Q, reportID uuid.UUID) ([]ReportMessage, error) {
	return reportThreads.list(ctx, q, reportID)
}

// MarkReportMessagesRead marks the unread messages written by fromRole in the thread as read; returns the count.
func MarkReportMessagesRead(ctx context.Context, q Q, reportID uuid.UUID, fromRole string) (int64, error) {
	return reportThreads.markRead(ctx, q, reportID, fromRole)
}

// ThreadSummary: compact thread info for the admin lists.
type ThreadSummary struct {
	Messages         int            `json:"messages"`
	UnreadFromPlayer int            `json:"unreadFromPlayer"`
	State            string         `json:"state"`
	Last             *ThreadMessage `json:"last"`
}

// ReportThreadSummaries: summaries for the given reports (reports without messages are missing from the map).
func ReportThreadSummaries(ctx context.Context, q Q, reportIDs []uuid.UUID) (map[uuid.UUID]*ThreadSummary, error) {
	return reportThreads.summaries(ctx, q, reportIDs, ThreadState)
}

// PlayerThread: a report of the player with unread staff messages (incl. the whole thread).
type PlayerThread struct {
	Report   ReportBrief
	Messages []ReportMessage
}

// PlayerUnreadThreads: the player's reports with unread staff messages, oldest report first.
func PlayerUnreadThreads(ctx context.Context, q Q, userID uuid.UUID) ([]PlayerThread, error) {
	rows, _ := q.Query(ctx, `SELECT `+reportBriefCols+` FROM question_reports r WHERE reporter_id=$1
		AND EXISTS (SELECT 1 FROM report_messages m WHERE m.report_id = r.id AND m.author_role='staff' AND m.read_at IS NULL)
		ORDER BY created_at, id`, userID)
	reports, err := pgx.CollectRows(rows, pgx.RowToStructByName[ReportBrief])
	if err != nil {
		return nil, err
	}
	out := make([]PlayerThread, 0, len(reports))
	for _, r := range reports {
		msgs, err := ListReportMessages(ctx, q, r.ID)
		if err != nil {
			return nil, err
		}
		for i := range msgs {
			msgs[i].AuthorName = nil // players don't see who of the staff wrote
		}
		out = append(out, PlayerThread{Report: r, Messages: msgs})
	}
	return out, nil
}

// CountPlayerUnreadThreads: number of the player's reports with unread staff messages (/api/me).
func CountPlayerUnreadThreads(ctx context.Context, q Q, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(DISTINCT m.report_id) FROM report_messages m
		JOIN question_reports r ON r.id = m.report_id
		WHERE r.reporter_id=$1 AND m.author_role='staff' AND m.read_at IS NULL`, userID).Scan(&n)
	return n, err
}
