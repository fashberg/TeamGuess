-- +goose Up
-- Wedding witnesses (Trauzeug:innen) of a marriage: up to 4 persons per married partner relation (limit enforced by
-- the API). Rows cascade with the relation (hard delete, merges) and with the person (purge).
CREATE TABLE family_wedding_witnesses (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    relation_id uuid NOT NULL REFERENCES family_relations(id) ON DELETE CASCADE,
    person_id   uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    created_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (relation_id, person_id)
);
CREATE INDEX family_wedding_witnesses_person ON family_wedding_witnesses (person_id);
CREATE INDEX family_wedding_witnesses_tenant ON family_wedding_witnesses (tenant_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_wedding_witnesses ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_wedding_witnesses USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_wedding_witnesses TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_wedding_witnesses;
