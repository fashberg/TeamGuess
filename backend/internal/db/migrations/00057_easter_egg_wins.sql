-- +goose Up
-- Hidden org chart bonus (company edition): at most one rewarded win per player and tenant-local day.
-- people = number of selected people, points = points credited (also booked in points_ledger, reason 'easter_egg').
CREATE TABLE easter_egg_wins (
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day        date NOT NULL,
    people     int  NOT NULL,
    points     int  NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id, day)
);
CREATE INDEX easter_egg_wins_user ON easter_egg_wins (user_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE easter_egg_wins ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON easter_egg_wins USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON easter_egg_wins TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS easter_egg_wins;
