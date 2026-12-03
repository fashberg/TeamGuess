-- +goose Up
-- Family visibility filter (multifamily.md): with tenants.settings.familyVisibility enabled the question of the day
-- becomes personal – frozen per player and day on their first call (candidates restricted to the player's view).
-- Same columns as question_of_day; the tenant-wide table stays untouched (old pods keep working during a rollout).
CREATE TABLE IF NOT EXISTS question_of_day_personal (
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day           date NOT NULL,
    question_id   uuid REFERENCES questions(id) ON DELETE SET NULL,
    template      text,
    subject_id    uuid,
    payload       jsonb,
    correct_index int,
    difficulty    int NOT NULL DEFAULT 3,
    option_refs   uuid[],
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, day)
);
CREATE INDEX IF NOT EXISTS question_of_day_personal_tenant ON question_of_day_personal (tenant_id, day);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE question_of_day_personal ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON question_of_day_personal USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON question_of_day_personal TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS question_of_day_personal;
