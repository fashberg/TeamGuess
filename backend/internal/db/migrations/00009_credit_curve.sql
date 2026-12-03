-- +goose Up
-- Rising credit curve: next own question after 10, 15, 20 … (max. 50) correct answers.
-- credits_earned counts all credits ever earned (refunds for rejected questions don't count).
ALTER TABLE player_stats ADD COLUMN credits_earned int NOT NULL DEFAULT 0;
UPDATE player_stats s SET credits_earned = s.credits + coalesce((
    SELECT count(*) FROM questions q WHERE q.creator_id = s.user_id AND q.category IN ('personal','general')), 0);

-- +goose Down
ALTER TABLE player_stats DROP COLUMN credits_earned;
