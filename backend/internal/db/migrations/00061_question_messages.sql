-- +goose Up
-- Moderation messages to the creator of a player question: staff (moderators/admins) attach a message when
-- approving or rejecting a question, or just comment on it; the creator answers, edits the question (an "edited"
-- message is stored automatically) or deactivates it. Sibling of report_messages (00060), one thread per question.
-- author_role: staff | player (the creator); kind: message | approved | rejected (staff) | edited | deactivated
-- (creator). read_at: NULL = unread by the recipient (staff message → creator, creator message → staff).
-- Privacy: cascades with the question; store.PurgeGameData deletes the threads of the person's questions and
-- messages authored by the person.
CREATE TABLE question_messages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES questions(id) ON DELETE CASCADE,
    author_id   uuid REFERENCES users(id) ON DELETE SET NULL,
    author_role text NOT NULL CHECK (author_role IN ('staff', 'player')),
    body        text NOT NULL DEFAULT '' CHECK (char_length(body) <= 2000),
    kind        text NOT NULL DEFAULT 'message' CHECK (kind IN ('message', 'approved', 'rejected', 'edited', 'deactivated')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    read_at     timestamptz
);
CREATE INDEX question_messages_question ON question_messages (question_id, created_at);
CREATE INDEX question_messages_author ON question_messages (author_id);
CREATE INDEX question_messages_tenant ON question_messages (tenant_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE question_messages ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON question_messages USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON question_messages TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS question_messages;
