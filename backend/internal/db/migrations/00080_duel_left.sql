-- +goose Up
-- Live duel: when a player leaves the duel page (running duel or result screen), the opponent sees
-- "<name> has left the duel" instead of a rematch offer (POST /api/duel/{id}/leave, game/duel.go). Not a forfeit.
-- Only new nullable columns → backward compatible (old pods ignore them; SaveDuel doesn't touch them).
ALTER TABLE duels ADD COLUMN IF NOT EXISTS left_a timestamptz;
ALTER TABLE duels ADD COLUMN IF NOT EXISTS left_b timestamptz;

-- +goose Down
ALTER TABLE duels DROP COLUMN IF EXISTS left_b;
ALTER TABLE duels DROP COLUMN IF EXISTS left_a;
