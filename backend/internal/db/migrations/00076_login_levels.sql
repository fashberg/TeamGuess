-- +goose Up
-- Easier login with the same security (api/login_levels.go): the strength class of a local password, computed from
-- the plaintext when it is set (zxcvbn, auth.PasswordStrength) – only the class is stored next to the bcrypt hash.
-- NULL = set before this migration (classified on the next successful password login; until then it counts as
-- medium, i.e. no behaviour change). A weak password requires an additional email code at every password login.
-- New nullable column only → backward compatible (older pods ignore it).
ALTER TABLE local_credentials ADD COLUMN password_strength text
    CHECK (password_strength IN ('weak', 'medium', 'strong'));

-- +goose Down
ALTER TABLE local_credentials DROP COLUMN IF EXISTS password_strength;
