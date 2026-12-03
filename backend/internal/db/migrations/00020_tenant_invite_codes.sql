-- +goose Up
-- Tenant-wide invite link of the admins (company-wide mail/Teams post): unlocks like a personal invitation
-- (tenant status "invite": employee → player; manual tenants with allowNewUsers: may register) but never
-- credits referral points – it has no inviter. One code per tenant; regenerating replaces (revokes) it.
-- Codes are 11 characters ("t" + 10), personal referral codes 8 – they can't collide.
CREATE TABLE tenant_invite_codes (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    code       text NOT NULL UNIQUE,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE tenant_invite_codes ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON tenant_invite_codes USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON tenant_invite_codes TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS tenant_invite_codes;
