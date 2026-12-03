-- +goose Up
-- directory_overrides gets row-level security + the app grant like every other tenant table: the final purge of a
-- soft-deleted Entra account writes its tombstone (00040) inside the tenant transaction (app role). The sys pool
-- (Graph sync, import preview, overrides) bypasses RLS as before. Backward compatible (older pods use the sys pool).
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE directory_overrides ENABLE ROW LEVEL SECURITY;
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'directory_overrides' AND policyname = 'tenant_isolation') THEN
        CREATE POLICY tenant_isolation ON directory_overrides USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON directory_overrides TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd


-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    DROP POLICY IF EXISTS tenant_isolation ON directory_overrides;
    ALTER TABLE directory_overrides DISABLE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        REVOKE SELECT, INSERT, UPDATE, DELETE ON directory_overrides FROM teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd
