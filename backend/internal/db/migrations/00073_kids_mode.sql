-- +goose Up
-- Kids mode (family edition, game/kids.go): a player under 14 may switch it on (user_settings.kids_mode). The
-- effective flag (setting on AND linked family person under 14 by the birth date) is computed on read, so it switches
-- off by itself on the 14th birthday.
--
-- question_instances.answer_ttl_ms: the answer time of the served question, fixed at issue time (NULL = the normal
-- 60 s; kids mode: 120 s) – expiry, reload, abandoned-question cleanup and scoring use it even if the setting changes
-- mid-question. duels.question_ms: the shared clock per question of a duel (NULL = the normal 30 s; 60 s when either
-- player is a kid), kids_a / kids_b: the players' kids flags at match creation (scoring per player).
--
-- Two scores (store/kids.go): player_stats.points is always the score of the player's current mode
-- (player_stats.kids_mode), parked_points the score of the other mode; points_ledger.kids marks the mode a booking was
-- made in (period/group boards count the rows of the current mode). On the 14th birthday the kids score is merged into
-- the normal score and the switch goes off (user_settings.kids_mode_ended_at: one-time hint in the UI).
--
-- Nullable columns / columns with constant defaults only → backward compatible (an old pod treats every instance as
-- 60 s and every duel as 30 s during the rollout).
ALTER TABLE user_settings
    ADD COLUMN IF NOT EXISTS kids_mode boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS kids_mode_ended_at timestamptz;
ALTER TABLE player_stats
    ADD COLUMN IF NOT EXISTS kids_mode boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS parked_points bigint NOT NULL DEFAULT 0;
ALTER TABLE points_ledger ADD COLUMN IF NOT EXISTS kids boolean NOT NULL DEFAULT false;
ALTER TABLE question_instances ADD COLUMN IF NOT EXISTS answer_ttl_ms int CHECK (answer_ttl_ms > 0);
ALTER TABLE duels
    ADD COLUMN IF NOT EXISTS question_ms int CHECK (question_ms > 0),
    ADD COLUMN IF NOT EXISTS kids_a boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS kids_b boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE duels DROP COLUMN IF EXISTS question_ms, DROP COLUMN IF EXISTS kids_a, DROP COLUMN IF EXISTS kids_b;
ALTER TABLE question_instances DROP COLUMN IF EXISTS answer_ttl_ms;
ALTER TABLE points_ledger DROP COLUMN IF EXISTS kids;
ALTER TABLE player_stats DROP COLUMN IF EXISTS kids_mode, DROP COLUMN IF EXISTS parked_points;
ALTER TABLE user_settings DROP COLUMN IF EXISTS kids_mode, DROP COLUMN IF EXISTS kids_mode_ended_at;
