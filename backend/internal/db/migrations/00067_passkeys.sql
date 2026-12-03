-- +goose Up
-- Passkeys (WebAuthn, api/passkeys.go): discoverable credentials with user verification as a login method.
-- user handle = the user id bytes; credential ids are globally unique (login looks them up across tenants via the
-- system connection). Only public keys are stored – never biometrics or private keys.
CREATE TABLE user_passkeys (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id   bytea NOT NULL UNIQUE,
    public_key      bytea NOT NULL,
    sign_count      bigint NOT NULL DEFAULT 0,
    aaguid          bytea,
    transports      text[] NOT NULL DEFAULT '{}',
    backup_eligible boolean NOT NULL DEFAULT false,
    backup_state    boolean NOT NULL DEFAULT false,
    name            text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_used_at    timestamptz
);
CREATE INDEX user_passkeys_user ON user_passkeys (user_id);
CREATE INDEX user_passkeys_tenant ON user_passkeys (tenant_id);

-- Super admin elevation (api/elevation.go): the address (lower case) whose mailbox/identity a login proved
-- (email code, mailed invitation, Entra with a verified login). Elevation by SUPER_ADMIN_EMAILS only applies while
-- it equals the account's current email – an address typed in by an admin never counts.
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified text;
-- the address an invitation went to (accepting it proves that address only)
ALTER TABLE invitations ADD COLUMN IF NOT EXISTS sent_to text;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE user_passkeys ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON user_passkeys USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON user_passkeys TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS user_passkeys;
ALTER TABLE users DROP COLUMN IF EXISTS email_verified;
ALTER TABLE invitations DROP COLUMN IF EXISTS sent_to;
