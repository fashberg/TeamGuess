-- +goose Up
-- photo_colors: 4×4 CIELAB colour grid of a person's displayed (square) photo (internal/photocolor) – the colour
-- part (33 %) of the look-alike score for distractors (same background, similar hair). No face model involved, so
-- it is computed by the photo traits job regardless of the Gesichts-Match setting. subject_id = users.id (company)
-- or family_persons.id (family), no FK (two targets); purged with the person (store.PurgeGameData /
-- PurgeFamilyPerson) and removed by the job when the photo is no longer eligible. photo_key: unchanged → skip.
-- Backward compatible: a new table; the previous API version ignores it.

CREATE TABLE IF NOT EXISTS photo_colors (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    subject_id  uuid NOT NULL,
    photo_key   text NOT NULL,
    colors      bytea NOT NULL,
    computed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, subject_id)
);
CREATE INDEX IF NOT EXISTS photo_colors_subject ON photo_colors (subject_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE photo_colors ENABLE ROW LEVEL SECURITY;
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'photo_colors' AND policyname = 'tenant_isolation') THEN
        CREATE POLICY tenant_isolation ON photo_colors USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON photo_colors TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS photo_colors;
