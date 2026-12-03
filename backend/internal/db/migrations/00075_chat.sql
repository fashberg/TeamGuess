-- +goose Up
-- Chat (step 1: 1:1 conversations; the schema already supports group chats – store/chat.go, api/chat.go).
--
-- chat_conversations: kind 'direct' (exactly two members) or 'group' (title, later). A direct conversation names its
-- pair in direct_a < direct_b (sorted user ids): the unique index makes sure a pair never gets a second conversation,
-- and the FKs delete the whole 1:1 conversation (incl. both sides' messages) when either account is deleted – a 1:1
-- chat without its partner is meaningless. last_message_at drives the chat list order.
-- chat_members: membership + read marker (last_read_at; NULL = nothing read yet) per conversation and user.
-- chat_messages: body_enc = the message text encrypted at rest (enc_version 1 = AES-GCM with the installation key,
-- secret.Box, the conversation id as additional data; NULL for photo-only messages); enc_version leaves room for
-- end-to-end encryption later. image_key = storage key under <tenant>/chat/<sender>/ (served member-only via
-- /api/chat/media/{messageId}; orphaned files are removed by the daily uploads cleanup).
-- Privacy: deleting an account cascades to its memberships, its messages and its 1:1 conversations. Not part of
-- tenant archives (tenantio.SkippedTables). New tables only → backward compatible.
CREATE TABLE chat_conversations (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind            text NOT NULL CHECK (kind IN ('direct', 'group')),
    title           text,
    direct_a        uuid REFERENCES users(id) ON DELETE CASCADE,
    direct_b        uuid REFERENCES users(id) ON DELETE CASCADE,
    created_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_message_at timestamptz,
    CHECK ((kind = 'direct') = (direct_a IS NOT NULL AND direct_b IS NOT NULL)),
    CHECK (direct_a IS NULL OR direct_a < direct_b)
);
CREATE UNIQUE INDEX chat_conversations_direct ON chat_conversations (tenant_id, direct_a, direct_b) WHERE kind = 'direct';
CREATE INDEX chat_conversations_direct_b ON chat_conversations (direct_b) WHERE kind = 'direct';
CREATE INDEX chat_conversations_tenant ON chat_conversations (tenant_id);

CREATE TABLE chat_members (
    conversation_id uuid NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    joined_at       timestamptz NOT NULL DEFAULT now(),
    last_read_at    timestamptz,
    muted           boolean NOT NULL DEFAULT false,
    PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX chat_members_user ON chat_members (user_id);
CREATE INDEX chat_members_tenant ON chat_members (tenant_id);

CREATE TABLE chat_messages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    sender_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body_enc        bytea,
    enc_version     smallint NOT NULL DEFAULT 1,
    image_key       text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz
);
CREATE INDEX chat_messages_page ON chat_messages (conversation_id, created_at DESC, id DESC);
CREATE INDEX chat_messages_sender ON chat_messages (sender_id);
CREATE INDEX chat_messages_tenant ON chat_messages (tenant_id);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['chat_conversations', 'chat_members', 'chat_messages'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
            EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO teamguess_app', t);
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS chat_messages;
DROP TABLE IF EXISTS chat_members;
DROP TABLE IF EXISTS chat_conversations;
