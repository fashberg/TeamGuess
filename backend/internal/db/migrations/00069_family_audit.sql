-- +goose Up
-- Per-person audit log of the family edition (store/family_audit.go): every change to a family person and its
-- relations with who/when/what/old/new, readable by tenant admins and super admins
-- (GET /api/admin/family/persons/{id}/audit).
--
-- actor_*: snapshot at the time of writing (actor_user_id has no FK: a visiting super admin's account lives in
-- another tenant; the name survives deleted accounts). source: app | admin | mcp | import | moderation | system.
-- field/old_value/new_value: one row per changed field (camelCase names of the admin person API, relation fields as
-- "relation.<name>"); dates YYYY-MM-DD, booleans 'true'/'false'. Relation entries are written on both persons
-- (other_person_* = the other side, name snapshot). relation_id has no FK (relations are hard-deleted with persons).
-- Privacy: rows of a person go with it (ON DELETE CASCADE, store.PurgeFamilyPerson); a merge moves them to the
-- surviving person first. New table only → backward compatible.
CREATE TABLE family_audit (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    person_id         uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    at                timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_user_id     uuid,
    actor_name        text NOT NULL DEFAULT '',
    actor_super_admin boolean NOT NULL DEFAULT false,
    source            text NOT NULL,
    action            text NOT NULL,
    field             text,
    old_value         text,
    new_value         text,
    relation_id       uuid,
    other_person_id   uuid,
    other_person_name text,
    note              text
);
CREATE INDEX family_audit_person ON family_audit (tenant_id, person_id, at DESC);
CREATE INDEX family_audit_other ON family_audit (other_person_id) WHERE other_person_id IS NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_audit ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_audit USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_audit TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_audit;
