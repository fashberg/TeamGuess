-- +goose Up
-- Live 1:1 duel (game/duel.go, store/duel.go, api/duel.go).
--
-- duel_queue: the waiting list per tenant – one row per player; entries whose last_seen is older than 45 s are
-- ignored and cleaned up (the client re-posts every 20 s while on the duel page).
-- duels: one match between player_a (the challenger) and player_b. status pending → running → finished, or
-- cancelled (ready timeout / cancelled before the start). questions holds the generated questions incl. the correct
-- indices (server-side only). idx = current question; starts_at/deadline = the current question's clock;
-- reveal_until set while the closed question idx is revealed (the next one starts then).
-- duel_answers: one row per player and question (choice NULL = timeout).
-- Privacy: store.PurgeGameData deletes a player's duels (incl. answers) and queue row. New tables only →
-- backward compatible.
CREATE TABLE duel_queue (
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id   uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    joined_at timestamptz NOT NULL DEFAULT now(),
    last_seen timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX duel_queue_tenant ON duel_queue (tenant_id, last_seen);

CREATE TABLE duels (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    player_a       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    player_b       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status         text NOT NULL DEFAULT 'pending',
    ready_a        boolean NOT NULL DEFAULT false,
    ready_b        boolean NOT NULL DEFAULT false,
    ready_deadline timestamptz NOT NULL,
    questions      jsonb NOT NULL,
    idx            int NOT NULL DEFAULT 0,
    starts_at      timestamptz,
    deadline       timestamptz,
    reveal_until   timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    started_at     timestamptz,
    finished_at    timestamptz,
    winner         uuid,
    forfeit_by     uuid,
    cancelled_by   uuid,
    bonus          int NOT NULL DEFAULT 0
);
CREATE INDEX duels_player_a ON duels (player_a, created_at DESC);
CREATE INDEX duels_player_b ON duels (player_b, created_at DESC);
CREATE INDEX duels_active ON duels (tenant_id) WHERE status IN ('pending', 'running');

CREATE TABLE duel_answers (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    duel_id     uuid NOT NULL REFERENCES duels(id) ON DELETE CASCADE,
    idx         int NOT NULL,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    choice      int,
    correct     boolean NOT NULL DEFAULT false,
    points      int NOT NULL DEFAULT 0,
    elapsed_ms  int,
    answered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (duel_id, idx, user_id)
);
CREATE INDEX duel_answers_user ON duel_answers (user_id);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['duel_queue', 'duels', 'duel_answers'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
            EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO teamguess_app', t);
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS duel_answers;
DROP TABLE IF EXISTS duels;
DROP TABLE IF EXISTS duel_queue;
