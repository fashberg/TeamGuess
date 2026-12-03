-- +goose Up
-- Learning trainer + privacy deletion.
-- Learning trainer: per player, person (subject) and property (facet), how well they know the person.
-- facet: face | department | title | manager | tenure | code | spelling (mapping of question types: game/knowledge.go).
-- streak = consecutive correct answers; "mastered" from streak >= 2 (mastered_at = time since mastered;
-- a wrong answer or skip resets streak and mastered_at). last_seen_at drives the refresh after 14 days.
CREATE TABLE player_knowledge (
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    facet        text NOT NULL,
    correct      int  NOT NULL DEFAULT 0,
    wrong        int  NOT NULL DEFAULT 0,
    streak       int  NOT NULL DEFAULT 0,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    mastered_at  timestamptz,
    PRIMARY KEY (user_id, subject_id, facet)
);
CREATE INDEX player_knowledge_subject ON player_knowledge (subject_id);
CREATE INDEX player_knowledge_tenant ON player_knowledge (tenant_id);

-- Privacy: delete a person's game data (opt-out, cleanup job for deactivated accounts) without a seq scan
CREATE INDEX IF NOT EXISTS qi_user ON question_instances (user_id);
CREATE INDEX IF NOT EXISTS points_ledger_user ON points_ledger (user_id);

-- Players can turn off the learning trainer (default: on; the tenant can disable it entirely)
ALTER TABLE user_settings ADD COLUMN learn_trainer boolean NOT NULL DEFAULT true;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE player_knowledge ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON player_knowledge USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON player_knowledge TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS qi_user;
DROP INDEX IF EXISTS points_ledger_user;
DROP TABLE IF EXISTS player_knowledge;
ALTER TABLE user_settings DROP COLUMN learn_trainer;
