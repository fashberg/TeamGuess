-- +goose Up
-- Question reports ("report question" on the result card): players report a served question as factually
-- wrong / offensive / other. question_key identifies the question across instances:
--   q:<question_id>               personalized and company questions
--   a:<template>|<subject_id>     auto-generated directory questions and special questions (template "special:<id>")
-- One report per person and question (UNIQUE). text_de/text_en: snapshot of the served question text for the
-- admin list (auto-generated questions are not stored elsewhere). instance_id is cleared when the instance is
-- deleted by the answer retention. took_offline: this report caused the question to go offline (reactivation
-- only reverts what reports did). Privacy: deleted with the reporter's game data (store.PurgeGameData);
-- resolved reports are deleted 30 days after resolution (nightly retention job).
CREATE TABLE question_reports (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id          uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    reporter_id        uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    instance_id        uuid REFERENCES question_instances(id) ON DELETE SET NULL,
    kind               text NOT NULL CHECK (kind IN ('personalized', 'company', 'auto', 'special')),
    question_id        uuid REFERENCES questions(id) ON DELETE CASCADE,
    template           text,
    subject_id         uuid,
    question_key       text NOT NULL,
    text_de            text NOT NULL DEFAULT '',
    text_en            text NOT NULL DEFAULT '',
    reason             text NOT NULL CHECK (reason IN ('wrong', 'offensive', 'other')),
    comment            text NOT NULL DEFAULT '',
    reporter_in_answer boolean NOT NULL DEFAULT false,
    took_offline       boolean NOT NULL DEFAULT false,
    status             text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'dismissed', 'confirmed')),
    resolved_by        uuid REFERENCES users(id) ON DELETE SET NULL,
    resolved_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (reporter_id, question_key)
);
CREATE INDEX question_reports_tenant ON question_reports (tenant_id, status, created_at DESC);
CREATE INDEX question_reports_key ON question_reports (tenant_id, question_key, created_at DESC);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE question_reports ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON question_reports USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON question_reports TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS question_reports;
