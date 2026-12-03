-- +goose Up
-- MCP server (family edition, POST /api/mcp) with OAuth 2.1 (internal/api/oauth.go, mcp.go): AI assistants such as
-- Claude act on behalf of a TeamGuess user. All secrets (authorization codes, access and refresh tokens) are stored
-- as sha256 hashes only.

-- Dynamically registered clients (RFC 7591, public clients without secret). Platform-wide: registration happens
-- before the user signs in, so the tenant is not known yet. Stale clients without grants are pruned.
CREATE TABLE oauth_clients (
    id            text PRIMARY KEY,
    name          text NOT NULL,
    redirect_uris text[] NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- Authorization codes (10 minutes, single use; used_at + grant_id detect a replayed code → the grant is revoked).
CREATE TABLE oauth_codes (
    code_hash      text PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id      text NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
    redirect_uri   text NOT NULL,
    code_challenge text NOT NULL,
    resource       text NOT NULL,
    scope          text NOT NULL DEFAULT '',
    expires_at     timestamptz NOT NULL,
    used_at        timestamptz,
    grant_id       uuid,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oauth_codes_expires ON oauth_codes (expires_at);
CREATE INDEX oauth_codes_tenant ON oauth_codes (tenant_id);

-- A connection of one AI assistant (client) to one user ("Verbundene KI-Assistenten" in the settings).
-- Revoking deletes the grant and with it all of its tokens.
CREATE TABLE oauth_grants (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    text NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
    resource     text NOT NULL,
    scope        text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX oauth_grants_user ON oauth_grants (user_id);
CREATE INDEX oauth_grants_client ON oauth_grants (client_id);
CREATE INDEX oauth_grants_tenant ON oauth_grants (tenant_id);

-- Access tokens (1 h) and rotating refresh tokens (60 days). A rotated refresh token is kept until it expires:
-- presenting it again means it leaked → the whole grant is revoked.
CREATE TABLE oauth_tokens (
    token_hash text PRIMARY KEY,
    grant_id   uuid NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('access', 'refresh')),
    expires_at timestamptz NOT NULL,
    rotated_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);
CREATE INDEX oauth_tokens_expires ON oauth_tokens (expires_at);
CREATE INDEX oauth_tokens_tenant ON oauth_tokens (tenant_id);

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['oauth_codes', 'oauth_grants', 'oauth_tokens'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
            EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO teamguess_app', t);
        END IF;
    END LOOP;
    -- client names for the settings list (joined inside tenant transactions); written via the system pool only
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT ON oauth_clients TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS oauth_tokens;
DROP TABLE IF EXISTS oauth_grants;
DROP TABLE IF EXISTS oauth_codes;
DROP TABLE IF EXISTS oauth_clients;
