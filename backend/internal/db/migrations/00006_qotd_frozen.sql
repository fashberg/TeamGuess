-- +goose Up
-- Question of the day: frozen at midnight – identical answers, order and resolution for everyone.
-- option_refs: people behind the answers (for repair after an import; never sent to the client).
ALTER TABLE question_of_day
    ADD COLUMN payload       jsonb,
    ADD COLUMN correct_index int,
    ADD COLUMN difficulty    int NOT NULL DEFAULT 3,
    ADD COLUMN option_refs   uuid[],
    ADD COLUMN repaired_at   timestamptz;

-- +goose Down
ALTER TABLE question_of_day DROP COLUMN payload, DROP COLUMN correct_index, DROP COLUMN difficulty,
    DROP COLUMN option_refs, DROP COLUMN repaired_at;
