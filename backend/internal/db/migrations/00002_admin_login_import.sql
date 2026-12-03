-- +goose Up

-- Directory attributes for import rules and business card; two separate opt-outs.
ALTER TABLE users RENAME COLUMN exclude_from_autogen TO user_opt_out;
ALTER TABLE users
    ADD COLUMN upn           text,
    ADD COLUMN location      text,
    ADD COLUMN groups        text[] NOT NULL DEFAULT '{}',
    ADD COLUMN hire_date     date,
    ADD COLUMN admin_opt_out boolean NOT NULL DEFAULT false;
CREATE INDEX users_upn ON users (lower(upn));

-- Local login (password + TOTP) for super admins and org admins. Sys pool only, no RLS access.
CREATE TABLE local_credentials (
    user_id         uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    password_hash   text NOT NULL,
    totp_secret_enc text,
    totp_enabled    boolean NOT NULL DEFAULT false,
    failed_attempts int NOT NULL DEFAULT 0,
    locked_until    timestamptz,
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE invitations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role        text NOT NULL,
    token_hash  text NOT NULL UNIQUE,
    expires_at  timestamptz NOT NULL,
    accepted_at timestamptz,
    created_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Admin opt-out from the import preview (also applies to people not yet imported).
CREATE TABLE directory_overrides (
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    entra_oid     text NOT NULL,
    admin_opt_out boolean NOT NULL DEFAULT false,
    PRIMARY KEY (tenant_id, entra_oid)
);

-- +goose Down
DROP TABLE IF EXISTS directory_overrides, invitations, local_credentials;
ALTER TABLE users DROP COLUMN admin_opt_out, DROP COLUMN hire_date, DROP COLUMN groups, DROP COLUMN location, DROP COLUMN upn;
ALTER TABLE users RENAME COLUMN user_opt_out TO exclude_from_autogen;
