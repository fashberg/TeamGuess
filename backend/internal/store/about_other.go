package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Family questions "about someone else" (category other, migration 00078) ----

// SubjectLogin: the login linked to a family person (nil without login) and whether that login is opted out
// (by the user or an admin). ErrNotFound for unknown persons.
func SubjectLogin(ctx context.Context, q Q, personID uuid.UUID) (*uuid.UUID, bool, error) {
	var uid *uuid.UUID
	var optedOut bool
	err := q.QueryRow(ctx, `SELECT p.user_id, coalesce(u.user_opt_out OR u.admin_opt_out, false)
		FROM family_persons p LEFT JOIN users u ON u.id = p.user_id WHERE p.id=$1 AND p.deleted_at IS NULL`, personID).
		Scan(&uid, &optedOut)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	return uid, optedOut, err
}

// OptedOutUserIDs: logins of the tenant that are opted out (by the user or an admin).
func OptedOutUserIDs(ctx context.Context, q Q) (map[uuid.UUID]bool, error) {
	rows, _ := q.Query(ctx, `SELECT id FROM users WHERE user_opt_out OR admin_opt_out`)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// aboutUserWhere: "about someone else" questions about userID's person that went live at some point (or were
// rejected by the subject) and aren't deleted.
const aboutUserWhere = ` JOIN family_persons sp ON sp.id = q.subject_person_id
	WHERE sp.user_id=$1 AND q.category='other' AND q.subject_status IS NOT NULL AND q.status <> 'deleted'
	AND (q.activated_at IS NOT NULL OR q.subject_status = 'rejected')`

// CountOpenQuestionsAboutUser: live questions about the user still waiting for their decision (home page card).
func CountOpenQuestionsAboutUser(ctx context.Context, q Q, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM questions q`+aboutUserWhere+` AND q.subject_status='open' AND q.status='active'`,
		userID).Scan(&n)
	return n, err
}

// ListQuestionsAboutUser: the questions others asked about the user (open first, then newest).
func ListQuestionsAboutUser(ctx context.Context, q Q, userID uuid.UUID) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+aboutUserWhere+
		` ORDER BY (q.subject_status='open' AND q.status='active') DESC, q.created_at DESC`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}

// SetSubjectDecision stores the subject's decision (accepted | rejected, optional reason).
func SetSubjectDecision(ctx context.Context, q Q, id uuid.UUID, status string, reason *string) error {
	_, err := q.Exec(ctx, `UPDATE questions SET subject_status=$2, subject_reason=$3, subject_decided_at=now() WHERE id=$1`,
		id, status, reason)
	return err
}

// SubjectReason: the subject's own rejection reason (shown only to the subject).
func SubjectReason(ctx context.Context, q Q, id uuid.UUID) (*string, error) {
	var r *string
	err := q.QueryRow(ctx, `SELECT subject_reason FROM questions WHERE id=$1`, id).Scan(&r)
	return r, notFound(err)
}

// ListSuggestionsBy: the family question suggestions of a person (not deleted, newest first).
func ListSuggestionsBy(ctx context.Context, q Q, userID uuid.UUID) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.suggested_by=$1 AND q.category='company' AND q.status <> 'deleted'
		ORDER BY q.created_at DESC`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}
