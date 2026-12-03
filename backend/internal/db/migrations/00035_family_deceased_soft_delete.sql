-- +goose Up
-- Family edition:
-- 1. family_persons.deceased: "deceased" without a known date of death (set by moderators/admins). The effective
--    state is deceased OR death_date IS NOT NULL.
-- 2. Soft delete of relations: deleting a relation sets deleted_at/deleted_by instead of removing the row; the
--    API ignores soft-deleted rows everywhere and restores the row when the same relation is added again.
--    Rows are removed for good when one of the persons is deleted (ON DELETE CASCADE as before).
-- Backward compatible: new nullable/defaulted columns only (older API pods ignore them).
ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS deceased boolean NOT NULL DEFAULT false;
ALTER TABLE family_relations ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
ALTER TABLE family_relations ADD COLUMN IF NOT EXISTS deleted_by uuid REFERENCES users(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE family_relations DROP COLUMN IF EXISTS deleted_by;
ALTER TABLE family_relations DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE family_persons DROP COLUMN IF EXISTS deceased;
