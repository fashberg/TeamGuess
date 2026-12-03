-- +goose Up
-- Privacy: individual answers (question_instances) are deleted after 30 days (daily job).
-- So that own/company questions are never asked twice to anyone, only the "already seen" marker is kept.
CREATE TABLE question_seen (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES questions(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, question_id)
);
CREATE INDEX question_seen_question ON question_seen (question_id);
CREATE INDEX question_seen_tenant ON question_seen (tenant_id);

INSERT INTO question_seen (tenant_id, user_id, question_id)
SELECT DISTINCT tenant_id, user_id, question_id FROM question_instances WHERE question_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- Cleanup job: find old instances by issue time
CREATE INDEX IF NOT EXISTS qi_tenant_issued ON question_instances (tenant_id, issued_at);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE question_seen ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON question_seen USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON question_seen TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS qi_tenant_issued;
DROP TABLE IF EXISTS question_seen;
