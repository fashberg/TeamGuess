-- +goose Up
-- Conversation on question reports: moderators/admins write to the reporter of a report, the reporter answers
-- (free text and/or the outcome "resolved" / "still broken"). One thread per question_reports row (one row per
-- reporter and question). author_role: staff | player; kind: message | resolved | still_broken (outcomes are
-- only written by players). read_at: NULL = unread by the recipient (staff message → the reporter, player message
-- → staff). Privacy: cascades with the report (store.PurgeGameData deletes the reporter's reports) and messages
-- authored by a purged person are deleted as well; resolved reports with recent messages are kept by the
-- retention job until the conversation has been quiet for the retention period.
CREATE TABLE report_messages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    report_id   uuid NOT NULL REFERENCES question_reports(id) ON DELETE CASCADE,
    author_id   uuid REFERENCES users(id) ON DELETE SET NULL,
    author_role text NOT NULL CHECK (author_role IN ('staff', 'player')),
    body        text NOT NULL DEFAULT '' CHECK (char_length(body) <= 2000),
    kind        text NOT NULL DEFAULT 'message' CHECK (kind IN ('message', 'resolved', 'still_broken')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    read_at     timestamptz
);
CREATE INDEX report_messages_report ON report_messages (report_id, created_at);
CREATE INDEX report_messages_author ON report_messages (author_id);
CREATE INDEX report_messages_tenant ON report_messages (tenant_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE report_messages ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON report_messages USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON report_messages TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS report_messages;
