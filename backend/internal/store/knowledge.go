package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Learning trainer: knowledge per player, person and property ----

type KnowledgeRow struct {
	SubjectID  uuid.UUID  `db:"subject_id"`
	Facet      string     `db:"facet"`
	Correct    int        `db:"correct"`
	Wrong      int        `db:"wrong"`
	Streak     int        `db:"streak"`
	LastSeenAt time.Time  `db:"last_seen_at"`
	MasteredAt *time.Time `db:"mastered_at"`
}

const knowledgeCols = `subject_id, facet, correct, wrong, streak, last_seen_at, mastered_at`

// LoadKnowledge: all entries of a player (one query per cache fill).
func LoadKnowledge(ctx context.Context, q Q, userID uuid.UUID) ([]KnowledgeRow, error) {
	rows, _ := q.Query(ctx, `SELECT `+knowledgeCols+` FROM player_knowledge WHERE user_id=$1`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[KnowledgeRow])
}

// LearnTrainerSetting: the player's switch (without a settings row: on).
func LearnTrainerSetting(ctx context.Context, q Q, userID uuid.UUID) (bool, error) {
	var on bool
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT learn_trainer FROM user_settings WHERE user_id=$1), true)`, userID).Scan(&on)
	return on, err
}

// RecordKnowledge accounts for an answer (result: correct | wrong | skipped). Rules (identical to
// game.KnowItem.Apply): correct → correct+1, streak+1, mastered from streak >= mastery (mastered_at stays
// at first reaching it); wrong → wrong+1, streak 0, no longer mastered; skip ("don't know") → streak 0,
// no longer mastered, but doesn't count as wrong.
func RecordKnowledge(ctx context.Context, q Q, tenantID, userID, subjectID uuid.UUID, facet, result string, mastery int) (KnowledgeRow, error) {
	rows, _ := q.Query(ctx, `INSERT INTO player_knowledge AS k (tenant_id, user_id, subject_id, facet, correct, wrong, streak, last_seen_at, mastered_at)
		VALUES ($1,$2,$3,$4, ($5 = 'correct')::int, ($5 = 'wrong')::int, ($5 = 'correct')::int, now(),
			CASE WHEN $5 = 'correct' AND 1 >= $6 THEN now() END)
		ON CONFLICT (user_id, subject_id, facet) DO UPDATE SET
			correct = k.correct + ($5 = 'correct')::int,
			wrong = k.wrong + ($5 = 'wrong')::int,
			streak = CASE WHEN $5 = 'correct' THEN k.streak + 1 ELSE 0 END,
			last_seen_at = now(),
			mastered_at = CASE WHEN $5 = 'correct' AND k.streak + 1 >= $6 THEN coalesce(k.mastered_at, now()) END
		RETURNING `+knowledgeCols, tenantID, userID, subjectID, facet, result, mastery)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[KnowledgeRow])
}
