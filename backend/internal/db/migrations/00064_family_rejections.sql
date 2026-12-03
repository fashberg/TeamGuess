-- +goose Up
-- Family moderation: rejections need a reason and can be undone (Admin → Moderation → Rejected). One row per
-- rejected queue entry; text/text_en snapshot the queue sentence (the entry itself is soft-deleted), refs are the
-- contribution refs whose points were reverted (given back on restore), person_ids the persons the row is about
-- (privacy purge of a person).
CREATE TABLE family_mod_rejections (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    type        text NOT NULL,          -- person | relation | claim
    target_id   uuid NOT NULL,
    person_ids  uuid[] NOT NULL DEFAULT '{}',
    refs        uuid[] NOT NULL DEFAULT '{}',
    claim_user  uuid,                   -- claim: the unlinked login
    text        text NOT NULL,
    text_en     text NOT NULL,
    reason      text NOT NULL,
    rejected_by uuid REFERENCES users(id) ON DELETE SET NULL,
    rejected_at timestamptz NOT NULL DEFAULT now(),
    restored_at timestamptz,
    restored_by uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX family_mod_rejections_tenant ON family_mod_rejections (tenant_id, rejected_at DESC);
CREATE INDEX family_mod_rejections_persons ON family_mod_rejections USING gin (person_ids);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_mod_rejections ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_mod_rejections USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_mod_rejections TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_mod_rejections;
