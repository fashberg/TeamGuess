-- +goose Up
-- Multiple departments per person: department_id stays the primary (first) department, further ones are
-- stored in order in extra_department_ids (split per tenant setting settings.departmentSeparator).
-- Deliberately an array instead of a join table: RLS applies via users, order is preserved.
ALTER TABLE users ADD COLUMN extra_department_ids uuid[] NOT NULL DEFAULT '{}';
CREATE INDEX users_extra_departments_idx ON users USING gin (extra_department_ids);

-- +goose Down
DROP INDEX IF EXISTS users_extra_departments_idx;
ALTER TABLE users DROP COLUMN extra_department_ids;
