-- +goose Up
-- Family moderation queue (Admin → Moderation in family tenants): persons and relations entered by players
-- (not by moderators/admins, not by imports/demo data) carry mod_pending = true until a moderator approves or
-- rejects them. Disputed relations ("Stimmt nicht") are part of the queue as well (disputed_by set). The queue
-- counts towards the "Moderation" tab badge (store.ListTenantCounts.family_pending), so the admin_todo
-- triggers of 00038 are extended to these tables.
-- Backward compatible: the columns default to false, so a previous API version keeps working (its new rows
-- simply don't show up in the queue).

ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS mod_pending boolean NOT NULL DEFAULT false;
ALTER TABLE family_relations ADD COLUMN IF NOT EXISTS mod_pending boolean NOT NULL DEFAULT false;

-- existing relations entered by players that still wait for the concerned person's confirmation
UPDATE family_relations r SET mod_pending = true
WHERE r.confirmed_at IS NULL AND r.deleted_at IS NULL AND r.created_by IS NOT NULL
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = r.created_by AND u.role IN ('employee', 'player'));

CREATE INDEX IF NOT EXISTS family_persons_mod_pending ON family_persons (tenant_id)
    WHERE mod_pending AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS family_relations_mod_pending ON family_relations (tenant_id)
    WHERE deleted_at IS NULL AND (mod_pending OR disputed_by IS NOT NULL);

-- +goose StatementBegin
CREATE FUNCTION admin_todo_family_relations() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o boolean := false;
    n boolean := false;
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := OLD.deleted_at IS NULL AND (OLD.mod_pending OR OLD.disputed_by IS NOT NULL);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := NEW.deleted_at IS NULL AND (NEW.mod_pending OR NEW.disputed_by IS NOT NULL);
    END IF;
    IF o IS DISTINCT FROM n THEN
        PERFORM pg_notify('admin_todo', tid::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- persons: the person's own queue state, plus queued relations that (dis)appear with a soft delete/restore
-- of one of their persons (relations of deleted persons are not counted)
CREATE FUNCTION admin_todo_family_persons() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o boolean := false;
    n boolean := false;
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := OLD.deleted_at IS NULL AND OLD.mod_pending;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := NEW.deleted_at IS NULL AND NEW.mod_pending;
    END IF;
    IF o IS DISTINCT FROM n THEN
        PERFORM pg_notify('admin_todo', tid::text);
    ELSIF TG_OP = 'UPDATE' AND (OLD.deleted_at IS NULL) <> (NEW.deleted_at IS NULL) AND EXISTS (
            SELECT 1 FROM family_relations r WHERE (r.a_id = NEW.id OR r.b_id = NEW.id)
              AND r.deleted_at IS NULL AND (r.mod_pending OR r.disputed_by IS NOT NULL)) THEN
        PERFORM pg_notify('admin_todo', tid::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF mod_pending, disputed_by, deleted_at ON family_relations
    FOR EACH ROW EXECUTE FUNCTION admin_todo_family_relations();
CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF mod_pending, deleted_at ON family_persons
    FOR EACH ROW EXECUTE FUNCTION admin_todo_family_persons();

-- +goose Down
DROP TRIGGER IF EXISTS admin_todo_notify ON family_relations;
DROP TRIGGER IF EXISTS admin_todo_notify ON family_persons;
DROP FUNCTION IF EXISTS admin_todo_family_relations();
DROP FUNCTION IF EXISTS admin_todo_family_persons();
DROP INDEX IF EXISTS family_relations_mod_pending;
DROP INDEX IF EXISTS family_persons_mod_pending;
ALTER TABLE family_relations DROP COLUMN IF EXISTS mod_pending;
ALTER TABLE family_persons DROP COLUMN IF EXISTS mod_pending;
