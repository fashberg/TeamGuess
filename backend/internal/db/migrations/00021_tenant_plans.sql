-- +goose Up
-- Tenant plans (free / basic / pro / unlimited, definitions in internal/plans): limit players, moderators,
-- admins, people records ("objects") and tenant-wide AI requests per month. Existing tenants get "unlimited"
-- via the column default (production stays unaffected); tenants created via the admin API default to "free".
-- ai_monthly_override: super admin override of the plan's monthly AI requests (NULL = plan default).
-- Backward compatible: new columns with defaults only (old pods keep inserting tenants → "unlimited").
ALTER TABLE tenants ADD COLUMN plan text NOT NULL DEFAULT 'unlimited'
    CHECK (plan IN ('free', 'basic', 'pro', 'unlimited'));
ALTER TABLE tenants ADD COLUMN ai_monthly_override integer CHECK (ai_monthly_override >= 0);

-- +goose Down
ALTER TABLE tenants DROP COLUMN ai_monthly_override;
ALTER TABLE tenants DROP COLUMN plan;
