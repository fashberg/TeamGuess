-- +goose Up
-- Group chats (step 2 of the chat, family edition only – api/chat_groups.go, store/chat_groups.go).
--
-- chat_conversations.photo_key: the group picture (square JPEG under <tenant>/chat/groups/<conversation>/, served
-- member-only via /api/chat/{id}/group/photo; deleted with the group, orphans removed by the daily uploads cleanup).
-- The group title (existing column) and the picture are metadata, stored unencrypted.
-- chat_members.role: 'moderator' (1–4 per group; the creator is the first) or 'member' (direct chats: always member).
-- chat_members.visible_from: the member sees the group's messages from this time on (NULL = the whole history) –
-- chosen by the moderator when adding someone to a group with messages (all / last N days / only new messages) and
-- enforced in every read path (list preview, message pages, unread counts, media).
-- chat_messages.kind/system: 'system' rows are group timeline events (created/added/removed/left/renamed/photo/
-- moderator changes) – system holds the event as JSON with user ids only (names are resolved when rendering); they
-- carry no user-written content and are therefore not encrypted (body_enc stays NULL).
-- New nullable/defaulted columns only → backward compatible (older pods ignore them; they never create groups).
ALTER TABLE chat_conversations ADD COLUMN IF NOT EXISTS photo_key text;
ALTER TABLE chat_members ADD COLUMN IF NOT EXISTS role text NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'moderator'));
ALTER TABLE chat_members ADD COLUMN IF NOT EXISTS visible_from timestamptz;
ALTER TABLE chat_messages ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'text' CHECK (kind IN ('text', 'system'));
ALTER TABLE chat_messages ADD COLUMN IF NOT EXISTS system jsonb;

-- +goose Down
ALTER TABLE chat_messages DROP COLUMN IF EXISTS system;
ALTER TABLE chat_messages DROP COLUMN IF EXISTS kind;
ALTER TABLE chat_members DROP COLUMN IF EXISTS visible_from;
ALTER TABLE chat_members DROP COLUMN IF EXISTS role;
ALTER TABLE chat_conversations DROP COLUMN IF EXISTS photo_key;
