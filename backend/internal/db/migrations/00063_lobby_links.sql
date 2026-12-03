-- +goose Up
-- Lobby screen link (dashboard on a kiosk display): one per tenant. The link's authcode is only stored as a SHA-256
-- hash; it grants nothing but the read-only lobby data (GET /api/lobby/{slug}). Rotating replaces the hash (the old
-- link stops working), deleting revokes it. New table only (backward compatible: older API pods ignore it).
CREATE TABLE lobby_links (
    tenant_id    uuid PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    code_hash    text NOT NULL,
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE lobby_links ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON lobby_links USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON lobby_links TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS lobby_links;
