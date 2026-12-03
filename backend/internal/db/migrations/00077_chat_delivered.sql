-- +goose Up
-- Chat delivery receipts (WhatsApp-style ticks, api/chat.go): last_delivered_at = until when the member's app has
-- received the conversation's messages (chat list/conversation loaded, or a realtime message acknowledged); only
-- moves forward. Read (last_read_at) implies delivered. New nullable column → backward compatible.
ALTER TABLE chat_members ADD COLUMN IF NOT EXISTS last_delivered_at timestamptz;

-- +goose Down
ALTER TABLE chat_members DROP COLUMN IF EXISTS last_delivered_at;
