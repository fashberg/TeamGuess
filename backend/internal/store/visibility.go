package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UserRole: role of a login (ErrNotFound if unknown).
func UserRole(ctx context.Context, q Q, userID uuid.UUID) (string, error) {
	var role string
	err := q.QueryRow(ctx, `SELECT role FROM users WHERE id=$1`, userID).Scan(&role)
	return role, notFound(err)
}

// ---- Personal question of the day (family visibility filter / replacement for excluded players) ----

// GetPersonalQotD: the player's frozen question of the day (ErrNotFound if none yet).
func GetPersonalQotD(ctx context.Context, q Q, userID uuid.UUID, day time.Time) (QotD, error) {
	rows, _ := q.Query(ctx, `SELECT `+qotdCols+` FROM question_of_day_personal WHERE user_id=$1 AND day=$2`, userID, day)
	x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[QotD])
	return x, notFound(err)
}

// SetPersonalQotD creates (replace: or replaces) the player's question of the day.
func SetPersonalQotD(ctx context.Context, q Q, userID uuid.UUID, x QotD, replace bool) error {
	conflict := `DO NOTHING`
	if replace {
		conflict = `DO UPDATE SET question_id=EXCLUDED.question_id, template=EXCLUDED.template, subject_id=EXCLUDED.subject_id,
			payload=EXCLUDED.payload, correct_index=EXCLUDED.correct_index, difficulty=EXCLUDED.difficulty,
			option_refs=EXCLUDED.option_refs, created_at=now()`
	}
	_, err := q.Exec(ctx, `INSERT INTO question_of_day_personal (tenant_id, user_id, day, question_id, template, subject_id,
		payload, correct_index, difficulty, option_refs) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (user_id, day) `+conflict,
		x.TenantID, userID, x.Day, x.QuestionID, x.Template, x.SubjectID, x.Payload, x.CorrectIndex, x.Difficulty, x.OptionRefs)
	return err
}

// DeleteOldPersonalQotD removes personal questions of the day before before (only today's are ever used).
func DeleteOldPersonalQotD(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM question_of_day_personal WHERE day < $1`, before)
	return tag.RowsAffected(), err
}

// ReportedInstance: subject and payload of a reported served question (family visibility filter for moderators).
type ReportedInstance struct {
	SubjectID *uuid.UUID `db:"subject_id"`
	Payload   []byte     `db:"payload"`
}

// ReportedInstances: the served instances behind the reports of one question key (at most 20; instances deleted
// after the answer retention are missing).
func ReportedInstances(ctx context.Context, q Q, key string) ([]ReportedInstance, error) {
	rows, _ := q.Query(ctx, `SELECT i.subject_id, i.payload FROM question_reports r JOIN question_instances i ON i.id = r.instance_id
		WHERE r.question_key=$1 ORDER BY r.created_at DESC LIMIT 20`, key)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[ReportedInstance])
}

// ReportGroupByKey: kind, question and subject of the reports of one question key (ErrNotFound if none).
func ReportGroupByKey(ctx context.Context, q Q, key string) (ReportGroup, error) {
	g := ReportGroup{Key: key}
	err := q.QueryRow(ctx, `SELECT kind, question_id, subject_id FROM question_reports WHERE question_key=$1
		ORDER BY created_at DESC LIMIT 1`, key).Scan(&g.Kind, &g.QuestionID, &g.SubjectID)
	return g, notFound(err)
}
