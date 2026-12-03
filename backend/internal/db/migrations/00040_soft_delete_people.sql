-- +goose Up
-- Soft delete of people (admin "delete person"):
-- 1. users.deleted_at/deleted_by: a deleted account is also disabled (account_enabled=false), so every existing
--    visibility filter (directory, questions, org chart, people search, login, sessions) hides it. Directory
--    sources (Graph sync, XLSX import, profile saves) never re-enable a deleted account; what they would have set
--    goes to enabled_before_delete, which a restore applies. Final purge after the retention period (30 days).
-- 2. family_persons.deleted_at/deleted_by: the person and its relations disappear from tree, questions, lists and
--    to-dos; restore brings both back. The duplicate guard only covers live persons.
-- 3. directory_overrides.deleted_at: tombstone of a finally purged Entra account – the Graph sync doesn't import
--    that OID again until an admin readmits it (import preview).
-- deleted_by is informational (no FK: may be a platform admin of another tenant; keeps backups portable).
-- Backward compatible: new nullable columns only; older API pods ignore them (a deleted account is disabled).
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_by uuid;
ALTER TABLE users ADD COLUMN IF NOT EXISTS enabled_before_delete boolean;
CREATE INDEX IF NOT EXISTS users_deleted ON users (tenant_id, deleted_at) WHERE deleted_at IS NOT NULL;

ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS deleted_by uuid;
CREATE INDEX IF NOT EXISTS family_persons_deleted ON family_persons (tenant_id, deleted_at) WHERE deleted_at IS NOT NULL;
DROP INDEX IF EXISTS family_persons_dup;
CREATE UNIQUE INDEX family_persons_dup ON family_persons (tenant_id, lower(given_name), lower(surname), birth_date)
    WHERE kind = 'person' AND birth_date IS NOT NULL AND deleted_at IS NULL;

ALTER TABLE directory_overrides ADD COLUMN IF NOT EXISTS deleted_at timestamptz;

-- +goose Down
ALTER TABLE directory_overrides DROP COLUMN IF EXISTS deleted_at;
DROP INDEX IF EXISTS family_persons_dup;
DELETE FROM family_persons WHERE deleted_at IS NOT NULL;
CREATE UNIQUE INDEX family_persons_dup ON family_persons (tenant_id, lower(given_name), lower(surname), birth_date)
    WHERE kind = 'person' AND birth_date IS NOT NULL;
DROP INDEX IF EXISTS family_persons_deleted;
ALTER TABLE family_persons DROP COLUMN IF EXISTS deleted_by;
ALTER TABLE family_persons DROP COLUMN IF EXISTS deleted_at;
DROP INDEX IF EXISTS users_deleted;
ALTER TABLE users DROP COLUMN IF EXISTS enabled_before_delete;
ALTER TABLE users DROP COLUMN IF EXISTS deleted_by;
ALTER TABLE users DROP COLUMN IF EXISTS deleted_at;
