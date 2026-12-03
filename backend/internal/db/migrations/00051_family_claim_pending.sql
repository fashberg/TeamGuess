-- +goose Up
-- Optional claim confirmation (tenants.settings.familyVisibility.confirmClaims): a player who claims an existing
-- person ("Bist du …?") is linked at once, but with claim_pending = true the visibility filter treats them like a
-- player without person until a moderator/admin (moderation queue) or the person's creator confirms the claim.
-- Pending claims count towards the moderation badge like mod_pending (admin_todo trigger of 00042 extended).
-- Backward compatible: the column defaults to false; a previous API version simply ignores it.

ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS claim_pending boolean NOT NULL DEFAULT false;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION admin_todo_family_persons() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o boolean := false;
    n boolean := false;
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := OLD.deleted_at IS NULL AND (OLD.mod_pending OR OLD.claim_pending);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := NEW.deleted_at IS NULL AND (NEW.mod_pending OR NEW.claim_pending);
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

DROP TRIGGER IF EXISTS admin_todo_notify ON family_persons;
CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF mod_pending, claim_pending, deleted_at ON family_persons
    FOR EACH ROW EXECUTE FUNCTION admin_todo_family_persons();

-- +goose Down
DROP TRIGGER IF EXISTS admin_todo_notify ON family_persons;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION admin_todo_family_persons() RETURNS trigger LANGUAGE plpgsql AS $$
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
CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF mod_pending, deleted_at ON family_persons
    FOR EACH ROW EXECUTE FUNCTION admin_todo_family_persons();
ALTER TABLE family_persons DROP COLUMN IF EXISTS claim_pending;
