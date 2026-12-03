-- +goose Up
-- Company questions suggested by players: AI pre-check, then always manual review by admins.
-- The question belongs to the company (creator_id NULL); suggested_by is only for attribution (summary/points).
-- If the account is deleted, the question is kept (ON DELETE SET NULL).
-- suggestion_status: NULL = no suggestion, otherwise pending | accepted | rejected.
-- suggestion_points: credited points (once, on first acceptance).
ALTER TABLE questions
    ADD COLUMN suggested_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN suggestion_status text CHECK (suggestion_status IN ('pending','accepted','rejected')),
    ADD COLUMN suggestion_points int NOT NULL DEFAULT 0,
    ADD COLUMN reviewed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN reviewed_at timestamptz,
    ADD CONSTRAINT questions_suggestion_company CHECK (suggestion_status IS NULL OR category = 'company');
CREATE INDEX questions_suggested_by ON questions (tenant_id, suggested_by) WHERE suggested_by IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS questions_suggested_by;
ALTER TABLE questions DROP CONSTRAINT questions_suggestion_company,
    DROP COLUMN reviewed_at, DROP COLUMN reviewed_by, DROP COLUMN suggestion_points,
    DROP COLUMN suggestion_status, DROP COLUMN suggested_by;
