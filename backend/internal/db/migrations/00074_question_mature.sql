-- +goose Up
-- Mature questions (family edition): the AI moderation (or staff) marks a question whose text or answers may only be
-- shown from age 14 (explicit but allowed content: innuendo, crude humour, alcohol stories, swearing …). Such
-- questions get an "E" badge and are never served to players under 14 (game/mature.go).
-- Constant default → backward compatible (an old pod ignores the column during the rollout).
ALTER TABLE questions ADD COLUMN IF NOT EXISTS mature boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE questions DROP COLUMN IF EXISTS mature;
