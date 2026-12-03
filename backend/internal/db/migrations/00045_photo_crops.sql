-- +goose Up
-- photo_crops: crop state per photo version (photo keys are versioned: every new crop/upload gets a new key).
--   state: NULL = not processed yet (imported photo) | 'auto' = cropped around the detected face | 'noface' = no face
--   found, centred square kept | 'manual' = crop chosen/confirmed by a person (upload dialog, re-crop) – never
--   touched by the job again.
--   source_hash: sha256 of the imported source image (Graph sync): an unchanged source photo is not stored again,
--   so a later auto/manual crop survives the next sync. Copied to the new key on every re-crop.
-- Imported photos without a row (or with state NULL) are auto-cropped by the photo traits job (150 per run).
-- Rows of photos nobody references any more are removed by the job. Contains no personal data besides the key.
-- Backward compatible: a new table; the previous API version ignores it.

CREATE TABLE IF NOT EXISTS photo_crops (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    photo_key   text NOT NULL,
    state       text,
    source_hash text,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, photo_key)
);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE photo_crops ENABLE ROW LEVEL SECURITY;
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'photo_crops' AND policyname = 'tenant_isolation') THEN
        CREATE POLICY tenant_isolation ON photo_crops USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON photo_crops TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS photo_crops;
