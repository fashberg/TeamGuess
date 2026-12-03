-- +goose Up
-- Persisted server logs (super admin log viewer, package internal/logs). Records >= info are written asynchronously
-- in batches next to the stdout output.
--
-- Platform table: written and read only via the owner pool (DB.Sys, the role that runs the migrations and owns the
-- table). Therefore no RLS policy and no grant to teamguess_app – tenant admins and the RLS app pool never see logs.
-- tenant_id has no foreign key on purpose: log/audit rows must survive the deletion of their tenant.
-- Backward compatible: a new table only (the previous API version simply doesn't write to it).
CREATE TABLE system_logs (
    id          bigserial PRIMARY KEY,
    ts          timestamptz NOT NULL DEFAULT now(),
    level       text NOT NULL CHECK (level IN ('debug', 'info', 'warn', 'error')),
    category    text NOT NULL CHECK (category IN ('system', 'request', 'auth', 'audit')),
    critical    boolean NOT NULL DEFAULT false,
    action      text NOT NULL,
    tenant_id   uuid,
    tenant_slug text,
    user_id     uuid,
    remote_ip   text,
    method      text,
    path        text,
    request_id  text,
    attrs       jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX system_logs_ts_idx ON system_logs (ts DESC);
CREATE INDEX system_logs_tenant_ts_idx ON system_logs (tenant_id, ts DESC);
CREATE INDEX system_logs_action_idx ON system_logs (action);
CREATE INDEX system_logs_level_ts_idx ON system_logs (level, ts DESC);
CREATE INDEX system_logs_critical_ts_idx ON system_logs (critical, ts);
CREATE INDEX system_logs_user_idx ON system_logs (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX system_logs_ip_idx ON system_logs (remote_ip text_pattern_ops) WHERE remote_ip IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS system_logs;
