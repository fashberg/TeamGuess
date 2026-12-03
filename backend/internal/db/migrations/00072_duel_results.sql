-- +goose Up
-- Results of finished 1:1 duels for the "1:1" leaderboard (duels played / won per player and period).
-- One row per finished duel, written by store.SaveDuel when a duel finishes. Unlike `duels` (incl. the questions and
-- the individual answers, deleted after the answer retention) these summary rows are kept like the points ledger;
-- store.PurgeGameData deletes a player's rows. Backfilled from the duels still present. New table → backward
-- compatible.
CREATE TABLE duel_results (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    duel_id     uuid PRIMARY KEY,
    player_a    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    player_b    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    winner      uuid,
    finished_at timestamptz NOT NULL
);
CREATE INDEX duel_results_tenant ON duel_results (tenant_id, finished_at);

INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at)
SELECT tenant_id, id, player_a, player_b, winner, finished_at FROM duels WHERE status = 'finished' AND finished_at IS NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE duel_results ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON duel_results USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
        WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON duel_results TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS duel_results;
