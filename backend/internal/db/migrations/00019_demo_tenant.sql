-- +goose Up
-- Demo tenants (tenants.settings.demo): visitors sign in as anonymous guests ("Guest 4821") without email/SSO.
-- Guests play normally and appear on leaderboards, but are never used in questions (subject, answer or
-- distractor) and are deleted including all game data after 7 days without activity (jobs.KindPrivacyCleanup).
-- Backward compatible: new columns with defaults only.
ALTER TABLE users ADD COLUMN guest boolean NOT NULL DEFAULT false;
CREATE INDEX users_guest_activity ON users (tenant_id, last_active_at) WHERE guest;

-- Shared AI pool of a demo tenant: all guests together get game.DemoAIPool AI requests in total (not per
-- day/person); super admins can reset it. Unused for normal tenants.
ALTER TABLE tenants ADD COLUMN demo_ai_used integer NOT NULL DEFAULT 0;

-- +goose Down
DROP INDEX IF EXISTS users_guest_activity;
ALTER TABLE users DROP COLUMN guest;
ALTER TABLE tenants DROP COLUMN demo_ai_used;
