-- +goose Up
-- Rewards for justified question reports: when staff decide a report was right (confirm, or dismiss with
-- justified = true because a bug has been fixed), the reporter gets back the points they lost on the question
-- plus a finder's fee (game.ReportFinderFee).
--
-- question_instances.missed_points: wrong answer → the points a correct answer would have earned at that moment
--   (base + speed, × family points factor, + question of the day bonus; no daily bonus); 0 otherwise.
-- question_instances.penalty: the wrong-answer penalty actually deducted for this answer.
-- question_reports.lost_points: missed_points + penalty of the reported instance, copied when the report is created
--   (instances are purged by the answer retention); NULL = report from before this migration (fallback estimate).
-- question_reports.reward_points: total credited (refund + finder's fee), NULL = not rewarded; reward_refund: the
--   refund part of it; rewarded_at: when. Never rewarded twice (guard reward_points IS NULL).
-- report_messages.kind 'reward': system message to the reporter about the credit.
-- All additive (defaults / NULL) → the previous release keeps working against this schema. Privacy: game data,
-- deleted with the instance / report (store.PurgeGameData, answer and report retention).
ALTER TABLE question_instances
    ADD COLUMN IF NOT EXISTS missed_points int NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS penalty int NOT NULL DEFAULT 0;

ALTER TABLE question_reports
    ADD COLUMN IF NOT EXISTS lost_points int,
    ADD COLUMN IF NOT EXISTS reward_points int,
    ADD COLUMN IF NOT EXISTS reward_refund int,
    ADD COLUMN IF NOT EXISTS rewarded_at timestamptz;

ALTER TABLE report_messages DROP CONSTRAINT IF EXISTS report_messages_kind_check;
ALTER TABLE report_messages ADD CONSTRAINT report_messages_kind_check
    CHECK (kind IN ('message', 'resolved', 'still_broken', 'reward'));

-- +goose Down
ALTER TABLE report_messages DROP CONSTRAINT IF EXISTS report_messages_kind_check;
DELETE FROM report_messages WHERE kind = 'reward';
ALTER TABLE report_messages ADD CONSTRAINT report_messages_kind_check
    CHECK (kind IN ('message', 'resolved', 'still_broken'));
ALTER TABLE question_reports DROP COLUMN IF EXISTS lost_points, DROP COLUMN IF EXISTS reward_points,
    DROP COLUMN IF EXISTS reward_refund, DROP COLUMN IF EXISTS rewarded_at;
ALTER TABLE question_instances DROP COLUMN IF EXISTS missed_points, DROP COLUMN IF EXISTS penalty;
