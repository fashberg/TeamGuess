-- +goose Up
-- Company skin ("brand package", internal/brand): one validated package per tenant, uploaded by a super admin.
-- package = the normalized ZIP (skin.json + referenced logos/favicon/icon/font, ≤ a few MB), manifest = its
-- skin.json, version = content hash (cache-busting asset URLs). Stored in the database so tenant backup/restore
-- and the demo reset carry it along without extra media handling.
CREATE TABLE tenant_brands (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    version    text NOT NULL,
    manifest   jsonb NOT NULL,
    package    bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid
);

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE tenant_brands ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON tenant_brands USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON tenant_brands TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- Skin ids that are no longer in the registry (api/skins.go, web/src/theme.ts) were hard-coded company skins:
-- they become the generic "company" skin, which renders the tenant's brand package (and falls back to the
-- tenant default while there is none). Older pods treat "company" as unknown → default skin, so this is safe
-- during a rolling update.
UPDATE tenants SET settings = jsonb_set(settings, '{skin}', '"company"')
WHERE coalesce(settings->>'skin', '') <> ''
  AND settings->>'skin' NOT IN ('default', 'company', 'arcade', 'notebook', 'glass', 'rocket', 'slate');

UPDATE tenants SET settings = jsonb_set(settings, '{allowedSkins}', (
    SELECT coalesce(jsonb_agg(DISTINCT CASE WHEN v IN ('default', 'company', 'arcade', 'notebook', 'glass', 'rocket', 'slate') THEN v ELSE 'company' END), '[]'::jsonb)
    FROM jsonb_array_elements_text(settings->'allowedSkins') v))
WHERE jsonb_typeof(settings->'allowedSkins') = 'array'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(settings->'allowedSkins') v
              WHERE v NOT IN ('default', 'company', 'arcade', 'notebook', 'glass', 'rocket', 'slate'));

UPDATE user_settings SET skin = 'company'
WHERE skin <> '' AND skin NOT IN ('default', 'company', 'arcade', 'notebook', 'glass', 'rocket', 'slate');

-- the platform default skin applies to pages without tenant context: never a company skin
UPDATE platform_settings SET value = jsonb_set(value, '{defaultSkin}', '"default"')
WHERE key = 'appearance' AND coalesce(value->>'defaultSkin', '') NOT IN ('default', 'arcade', 'notebook', 'glass', 'rocket', 'slate');

-- +goose Down
DROP TABLE IF EXISTS tenant_brands;
