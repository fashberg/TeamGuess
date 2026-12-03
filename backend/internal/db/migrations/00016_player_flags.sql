-- +goose Up
-- Bot detection: nightly job (jobs.KindBotDetect) evaluates the answers of the last 7 days and records
-- anomalies (rule: too_fast_accurate | robotic_cadence | no_render_ack | perfect_streak, details = metrics).
-- At most one open anomaly per person and rule (resolved_at IS NULL). Never a ban, only hidden from leaderboards.
CREATE TABLE player_flags (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    rule        text NOT NULL,
    details     jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    resolved_by uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX player_flags_open ON player_flags (user_id, rule) WHERE resolved_at IS NULL;
CREATE INDEX player_flags_tenant ON player_flags (tenant_id, created_at DESC);

-- Hidden from all leaderboards (automatically from 2 open rules or manually by admins); playing remains possible.
ALTER TABLE users ADD COLUMN leaderboard_hidden boolean NOT NULL DEFAULT false;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE player_flags ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON player_flags USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON player_flags TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS player_flags;
ALTER TABLE users DROP COLUMN leaderboard_hidden;
