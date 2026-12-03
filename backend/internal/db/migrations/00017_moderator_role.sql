-- +goose Up
-- Role "moderator" between player and tenant_admin: plays like a player and may moderate questions and
-- company questions in the admin area. Backward compatible: only widens the check constraint.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('employee', 'player', 'moderator', 'tenant_admin', 'super_admin'));

-- +goose Down
UPDATE users SET role = 'player' WHERE role = 'moderator';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('employee', 'player', 'tenant_admin', 'super_admin'));
