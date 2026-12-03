-- +goose Up
-- 1. Gender inferred from the given name (company edition, directory.InferGender): m | f | x (unknown/ambiguous),
--    NULL = not computed yet. gender_key is the normalized name input it was computed from, so the refresh
--    (store.RefreshInferredGenders) only recomputes people whose name changed. Admins/moderators override it via
--    users.overrides->'gender' (effective = override, else inferred). Used only to pick distractors of the same
--    gender; never shown to players.
-- 2. photo_traits: coarse traits (age bracket, apparent gender) of a person's displayed (square-cropped) photo for
--    "Gesichts-Match" – computed locally on the server by an age/gender model (platform setting "game".faceMatch + tenant setting
--    faceMatch: off | local, default local).
--    subject_id is a users.id (company) or family_persons.id (family) – no FK because of the two targets; purged
--    with the person (store.PurgeGameData / PurgeFamilyPerson), removed for persons without an eligible photo by
--    the job, and all rows of a tenant are deleted when the setting is switched off.
--    Cache: photo_key (unchanged → skip without downloading), photo_hash = sha256 of the cropped photo bytes and
--    model_id (model + version) – same bytes + same model are never analyzed twice.
-- 3. family_persons.gender_source = 'photo': the person's gender (unset/x) was prefilled from the photo estimate and
--    not confirmed yet; an explicit change or confirmation clears it (NULL = explicit). Never overwrites an
--    explicitly entered gender.
-- Backward compatible: new nullable columns and a new table; the previous API version ignores them.

ALTER TABLE users ADD COLUMN IF NOT EXISTS gender_inferred text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS gender_key text;
ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS gender_source text;

CREATE TABLE IF NOT EXISTS photo_traits (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    subject_id  uuid NOT NULL,
    photo_key   text NOT NULL,
    photo_hash  text NOT NULL,
    model_id    text NOT NULL,
    traits      jsonb NOT NULL DEFAULT '{}'::jsonb,
    analyzed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, subject_id)
);
CREATE INDEX IF NOT EXISTS photo_traits_hash ON photo_traits (tenant_id, photo_hash, model_id);
CREATE INDEX IF NOT EXISTS photo_traits_subject ON photo_traits (subject_id);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE photo_traits ENABLE ROW LEVEL SECURITY;
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'photo_traits' AND policyname = 'tenant_isolation') THEN
        CREATE POLICY tenant_isolation ON photo_traits USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON photo_traits TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS photo_traits;
ALTER TABLE family_persons DROP COLUMN IF EXISTS gender_source;
ALTER TABLE users DROP COLUMN IF EXISTS gender_key;
ALTER TABLE users DROP COLUMN IF EXISTS gender_inferred;
