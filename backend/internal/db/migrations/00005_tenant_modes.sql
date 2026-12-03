-- +goose Up

-- Tenant status: active (active – everyone) | invite (active – invitation only) | inactive
ALTER TABLE tenants ADD CONSTRAINT tenants_status_check CHECK (status IN ('active', 'invite', 'inactive'));

-- Roles: employee (employee, default from the directory) | player (player) | tenant_admin | super_admin.
-- Anyone who has never logged in is now an employee and only becomes a player on login (or via invitation).
ALTER TABLE users ALTER COLUMN role SET DEFAULT 'employee';
UPDATE users SET role = 'employee' WHERE role = 'player' AND first_login_at IS NULL;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('employee', 'player', 'tenant_admin', 'super_admin'));

-- +goose Down
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
UPDATE users SET role = 'player' WHERE role = 'employee';
ALTER TABLE users ALTER COLUMN role SET DEFAULT 'player';
UPDATE tenants SET status = 'active' WHERE status = 'invite';
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_status_check;
