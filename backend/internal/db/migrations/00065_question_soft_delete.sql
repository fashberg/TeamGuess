-- +goose Up
-- Company/family questions are soft-deleted (status 'deleted' + deleted_at): restorable in the admin list, purged for
-- good after 30 days by the daily privacy job. Additive only (old pods keep hard-deleting).
ALTER TABLE questions ADD COLUMN deleted_at timestamptz;
CREATE INDEX questions_deleted ON questions (deleted_at) WHERE deleted_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS questions_deleted;
ALTER TABLE questions DROP COLUMN IF EXISTS deleted_at;
