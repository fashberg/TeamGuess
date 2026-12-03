-- +goose Up
-- Realtime admin to-do counters (tab badges "Moderation", "Anomalies", "Reports", "Suggestions"):
-- whenever a row enters or leaves one of the counted states, the trigger sends
-- pg_notify('admin_todo', <tenant_id>). Every API instance LISTENs on the channel and pushes an
-- "admin_todo" event to the locally connected staff of that tenant (and to super admins), who then
-- refetch /api/admin/overview. Covers every code path (handlers, jobs, AI moderation, retention).
-- Notifications are sent on commit only and identical payloads within a transaction are coalesced
-- by Postgres. Counted states mirror store.ListTenantCounts.

-- +goose StatementBegin
CREATE FUNCTION admin_todo_questions() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o text := '';
    n text := '';
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := coalesce(OLD.status = 'review' OR (OLD.status = 'pending' AND OLD.status_reason = 'ai_quota'), false)::text
            || coalesce(OLD.suggestion_status = 'pending', false)::text;
    ELSE
        o := 'falsefalse';
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := coalesce(NEW.status = 'review' OR (NEW.status = 'pending' AND NEW.status_reason = 'ai_quota'), false)::text
            || coalesce(NEW.suggestion_status = 'pending', false)::text;
    ELSE
        n := 'falsefalse';
    END IF;
    IF o <> n THEN
        PERFORM pg_notify('admin_todo', tid::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_todo_reports() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o boolean := false;
    n boolean := false;
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := OLD.status = 'open';
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := NEW.status = 'open';
    END IF;
    IF o IS DISTINCT FROM n THEN
        PERFORM pg_notify('admin_todo', tid::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_todo_flags() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o boolean := false;
    n boolean := false;
    tid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        tid := OLD.tenant_id;
        o := OLD.resolved_at IS NULL;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tid := NEW.tenant_id;
        n := NEW.resolved_at IS NULL;
    END IF;
    IF o IS DISTINCT FROM n THEN
        PERFORM pg_notify('admin_todo', tid::text);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF status, status_reason, suggestion_status ON questions
    FOR EACH ROW EXECUTE FUNCTION admin_todo_questions();
CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF status ON question_reports
    FOR EACH ROW EXECUTE FUNCTION admin_todo_reports();
CREATE TRIGGER admin_todo_notify AFTER INSERT OR DELETE OR UPDATE OF resolved_at ON player_flags
    FOR EACH ROW EXECUTE FUNCTION admin_todo_flags();

-- +goose Down
DROP TRIGGER IF EXISTS admin_todo_notify ON questions;
DROP TRIGGER IF EXISTS admin_todo_notify ON question_reports;
DROP TRIGGER IF EXISTS admin_todo_notify ON player_flags;
DROP FUNCTION IF EXISTS admin_todo_questions();
DROP FUNCTION IF EXISTS admin_todo_reports();
DROP FUNCTION IF EXISTS admin_todo_flags();
