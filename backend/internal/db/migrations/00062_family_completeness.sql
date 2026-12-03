-- +goose Up
-- Family completeness marks ("Das sind alle Kinder von Martina"): someone confirmed that all children of a person
-- are recorded. child_ids is the snapshot of the children shown at confirmation time (empty = "has no children");
-- the mark is stale as soon as a current child is missing from the snapshot (superset check in Go). Count
-- questions (children, siblings, grandchildren, cousins) are only asked once the sets are known to be complete.
-- One row per person + aspect (only 'children' for now, extensible). New table only (backward compatible: older
-- API pods simply ignore it).
CREATE TABLE family_completeness (
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    person_id  uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    aspect     text NOT NULL CHECK (aspect IN ('children')),
    child_ids  uuid[] NOT NULL DEFAULT '{}',
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, person_id, aspect)
);
CREATE INDEX family_completeness_person ON family_completeness (person_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_completeness ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_completeness USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_completeness TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_completeness;
