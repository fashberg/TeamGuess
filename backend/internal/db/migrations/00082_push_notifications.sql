-- +goose Up
-- Chat notifications: Web Push subscriptions per device and the daily email about unread chat messages
-- (api/push.go, api/chat_mail.go, store/push.go).
--
-- push_subscriptions: one row per browser/app installation and account (endpoint = the push service URL; a browser
-- shared by several accounts of the same origin, e.g. account switching in single-tenant mode, has one row per
-- account). p256dh/auth are the subscription's public encryption keys (RFC 8291; they only let us encrypt for that
-- device).
-- label = short user-agent label ("Chrome on Android") shown in the settings. session_ref = auth.Ref of the session
-- that subscribed: logging out of that session deletes the subscription. Rows are removed when the push service
-- answers 404/410, when the account is deleted (FK cascade) or its game data is purged (store.PurgeGameData).
-- chat_mail_digests: per user when the last daily chat email went out and up to which message time it covered
-- (messages up to covered_until are never mailed about twice).
-- user_settings.chat_push / chat_mail: per-user switches (both default on; push additionally needs a subscribed device).
-- The VAPID key pair is a platform setting (platform_settings "webpush", private key encrypted with secret.Box),
-- generated on first use. New tables/columns with defaults only → backward compatible.
CREATE TABLE push_subscriptions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint     text NOT NULL,
    p256dh       text NOT NULL,
    auth         text NOT NULL,
    label        text NOT NULL DEFAULT '',
    session_ref  text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    UNIQUE (user_id, endpoint)
);
CREATE INDEX push_subscriptions_tenant ON push_subscriptions (tenant_id);
CREATE INDEX push_subscriptions_session ON push_subscriptions (session_ref) WHERE session_ref IS NOT NULL;

CREATE TABLE chat_mail_digests (
    user_id       uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    sent_at       timestamptz NOT NULL,
    covered_until timestamptz NOT NULL
);
CREATE INDEX chat_mail_digests_tenant ON chat_mail_digests (tenant_id);

ALTER TABLE user_settings ADD COLUMN IF NOT EXISTS chat_push boolean NOT NULL DEFAULT true;
ALTER TABLE user_settings ADD COLUMN IF NOT EXISTS chat_mail boolean NOT NULL DEFAULT true;

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['push_subscriptions', 'chat_mail_digests'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
            EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO teamguess_app', t);
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS chat_mail_digests;
DROP TABLE IF EXISTS push_subscriptions;
ALTER TABLE user_settings DROP COLUMN IF EXISTS chat_mail;
ALTER TABLE user_settings DROP COLUMN IF EXISTS chat_push;
