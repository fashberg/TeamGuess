-- +goose Up
-- Family to-dos: "Diese Beziehung nicht erfassen" – facts about a person that are deliberately not part of the
-- game (e.g. "father unknown", "no pets"). One row per person + aspect; the to-do generator skips them.
-- Aspects: mother | father | parents | partner | birthday | photo | owner | relations | invite | wedding | pets.
-- New table only (backward compatible: older API pods simply ignore it).
CREATE TABLE family_not_recorded (
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    person_id  uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    aspect     text NOT NULL CHECK (aspect IN ('mother', 'father', 'parents', 'partner', 'birthday', 'photo', 'owner',
                   'relations', 'invite', 'wedding', 'pets')),
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_id, aspect)
);
CREATE INDEX family_not_recorded_tenant ON family_not_recorded (tenant_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_not_recorded ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_not_recorded USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_not_recorded TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_not_recorded;
