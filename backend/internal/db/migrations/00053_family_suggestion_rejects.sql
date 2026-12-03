-- +goose Up
-- "Stimmt nicht" on a relation suggestion (GET /api/family/persons/{id}/suggestions): the guess "person is <kind> of
-- other" is not offered again in the tenant. Removed when a relation between the two persons is added explicitly.
CREATE TABLE family_suggestion_rejects (
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    person_id  uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    other_id   uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    kind       text NOT NULL,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, person_id, other_id, kind)
);
CREATE INDEX family_suggestion_rejects_other ON family_suggestion_rejects (other_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_suggestion_rejects ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_suggestion_rejects USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_suggestion_rejects TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_suggestion_rejects;
