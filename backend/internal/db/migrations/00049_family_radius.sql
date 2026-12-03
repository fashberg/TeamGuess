-- +goose Up
-- Family visibility filter (multifamily.md): the player's own radius ("how far do I want to see my family?").
-- NULL = the tenant default (tenants.settings.familyVisibility); capped by the tenant maximum when used.
ALTER TABLE user_settings ADD COLUMN IF NOT EXISTS family_radius int CHECK (family_radius BETWEEN 1 AND 10);

-- +goose Down
ALTER TABLE user_settings DROP COLUMN IF EXISTS family_radius;
