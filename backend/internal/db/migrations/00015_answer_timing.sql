-- +goose Up
-- Fair timing: the clock starts when shown (client reports "rendered", images loaded).
-- Contract with the nightly bot detection – do not change names or meaning:
--   shown_at          server time at which the client confirmed display (at most issued_at + 5 s)
--   client_elapsed_ms ms reported by the client from display to click
--   score_ms          time in ms actually used for scoring
--   ack_missing       answer arrived without display confirmation (time from issued_at)
ALTER TABLE question_instances
    ADD COLUMN shown_at timestamptz,
    ADD COLUMN client_elapsed_ms int,
    ADD COLUMN score_ms int,
    ADD COLUMN ack_missing boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE question_instances
    DROP COLUMN IF EXISTS shown_at,
    DROP COLUMN IF EXISTS client_elapsed_ms,
    DROP COLUMN IF EXISTS score_ms,
    DROP COLUMN IF EXISTS ack_missing;
