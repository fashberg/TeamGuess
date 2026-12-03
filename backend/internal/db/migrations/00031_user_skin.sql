-- +goose Up
-- Per-user skin choice ("" = the tenant's default skin). Additive with a default, so pods still running the
-- previous version (explicit column lists) keep working during a rolling update.
ALTER TABLE user_settings ADD COLUMN skin text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE user_settings DROP COLUMN skin;
