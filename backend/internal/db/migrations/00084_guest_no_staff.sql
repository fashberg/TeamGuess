-- +goose Up
-- Demo guests (users.guest) can never hold a staff role: anonymous visitors of public demo tenants stay players.
-- Enforced in the database so no code path (role change, import, restore) can promote one.
UPDATE users SET role = 'player' WHERE guest AND role NOT IN ('employee', 'player');
ALTER TABLE users ADD CONSTRAINT users_guest_no_staff CHECK (NOT guest OR role IN ('employee', 'player'));

-- +goose Down
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_guest_no_staff;
