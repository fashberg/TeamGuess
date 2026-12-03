package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Moderation messages to the creator of a player question (migration 00061) ----
//
// One thread per question. Staff write (optionally together with approve/reject), the creator answers, edits or
// deactivates the question. Same message shape and read semantics as report threads (report_messages.go).

const (
	QuestionMsgApproved    = "approved"    // staff approved the question (with an optional note)
	QuestionMsgRejected    = "rejected"    // staff rejected the question (with an optional note)
	QuestionMsgEdited      = "edited"      // the creator edited the question (stored automatically)
	QuestionMsgDeactivated = "deactivated" // the creator deactivated the question
	// QuestionMsgSubjectRejected: system message – the subject of a family "about someone else" question rejected it
	QuestionMsgSubjectRejected = "subject_rejected"

	// thread state after the creator deactivated the question (until staff writes again)
	ThreadDeactivated = "deactivated"
	// thread state after the creator edited the question (waiting for staff / re-moderation)
	ThreadEdited = "edited"
)

// QuestionThreadState derives the state of a question thread from its messages (chronological order):
// none | waiting_player | waiting_staff | edited | deactivated.
func QuestionThreadState(msgs []ThreadMessage) string {
	if len(msgs) == 0 {
		return ThreadNone
	}
	last := msgs[len(msgs)-1]
	switch {
	case last.AuthorRole == ReportMsgStaff:
		return ThreadWaitingPlayer
	case last.Kind == QuestionMsgDeactivated:
		return ThreadDeactivated
	case last.Kind == QuestionMsgEdited:
		return ThreadEdited
	}
	return ThreadWaitingStaff
}

// QuestionRecipient: who the moderation thread of a question talks to – the creator of an own question or the
// suggester of a company/family question suggestion (uuid.Nil: admin-authored company question, nobody).
func QuestionRecipient(q Question) uuid.UUID {
	if q.CreatorID != uuid.Nil {
		return q.CreatorID
	}
	if q.SuggestedByID != nil {
		return *q.SuggestedByID
	}
	return uuid.Nil
}

// InsertQuestionMessage stores a message of a question thread.
func InsertQuestionMessage(ctx context.Context, q Q, tenantID, questionID, authorID uuid.UUID, role, body, kind string) (ThreadMessage, error) {
	return questionThreads.insert(ctx, q, tenantID, questionID, authorID, role, body, kind)
}

// ListQuestionMessages: the thread of a question in chronological order (with author names for staff views).
func ListQuestionMessages(ctx context.Context, q Q, questionID uuid.UUID) ([]ThreadMessage, error) {
	return questionThreads.list(ctx, q, questionID)
}

// MarkQuestionMessagesRead marks the unread messages written by fromRole as read; returns the count.
func MarkQuestionMessagesRead(ctx context.Context, q Q, questionID uuid.UUID, fromRole string) (int64, error) {
	return questionThreads.markRead(ctx, q, questionID, fromRole)
}

// QuestionThreadSummaries: summaries for the given questions (questions without messages are missing).
func QuestionThreadSummaries(ctx context.Context, q Q, questionIDs []uuid.UUID) (map[uuid.UUID]*ThreadSummary, error) {
	return questionThreads.summaries(ctx, q, questionIDs, QuestionThreadState)
}

// CreatorThread: an own question (or a suggestion of the person) with unread staff messages (incl. the whole thread).
type CreatorThread struct {
	Question Question
	Messages []ThreadMessage
}

// CreatorUnreadThreads: the creator's questions with unread staff messages, oldest message first.
func CreatorUnreadThreads(ctx context.Context, q Q, userID uuid.UUID) ([]CreatorThread, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE coalesce(q.creator_id, q.suggested_by)=$1 AND q.status <> 'deleted' AND EXISTS (SELECT 1 FROM question_messages m
		WHERE m.question_id = q.id AND m.author_role='staff' AND m.read_at IS NULL) ORDER BY q.created_at, q.id`, userID)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
	if err != nil {
		return nil, err
	}
	out := make([]CreatorThread, 0, len(list))
	for _, x := range list {
		msgs, err := ListQuestionMessages(ctx, q, x.ID)
		if err != nil {
			return nil, err
		}
		for i := range msgs {
			msgs[i].AuthorName = nil // creators don't see who of the staff wrote
		}
		out = append(out, CreatorThread{Question: x, Messages: msgs})
	}
	return out, nil
}

// CountCreatorUnreadThreads: number of the creator's questions with unread staff messages (/api/me).
func CountCreatorUnreadThreads(ctx context.Context, q Q, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(DISTINCT m.question_id) FROM question_messages m
		JOIN questions x ON x.id = m.question_id
		WHERE coalesce(x.creator_id, x.suggested_by)=$1 AND x.status <> 'deleted' AND m.author_role='staff' AND m.read_at IS NULL`, userID).Scan(&n)
	return n, err
}

// DeactivateOwnQuestion: the creator takes their question out of play (status deactivated, reason "creator";
// only from pending/review/active). Returns whether something changed.
func DeactivateOwnQuestion(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE questions SET status='deactivated', status_reason='creator', deactivated_at=now()
		WHERE id=$1 AND status IN ('pending','review','active')`, id)
	return tag.RowsAffected() > 0, err
}
