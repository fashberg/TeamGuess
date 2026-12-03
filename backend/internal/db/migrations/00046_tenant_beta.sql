-- +goose Up
-- Tenant status "beta" (closed beta): like "invite", but only admins can invite (admin invitations and the tenant
-- invite link); players' personal invite links don't unlock anyone. Backward compatible: only widens the check
-- (the previous API version treats a "beta" tenant as locked during the short rollout overlap).
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_status_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_status_check CHECK (status IN ('active', 'invite', 'beta', 'inactive'));

-- +goose Down
UPDATE tenants SET status = 'invite' WHERE status = 'beta';
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_status_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_status_check CHECK (status IN ('active', 'invite', 'inactive'));
