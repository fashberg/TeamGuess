-- +goose Up
-- Opt-out deactivates own questions; on opt-in the previous status (active/pending/review) is restored.
ALTER TABLE questions ADD COLUMN opt_out_prev_status text;

-- +goose Down
ALTER TABLE questions DROP COLUMN IF EXISTS opt_out_prev_status;
