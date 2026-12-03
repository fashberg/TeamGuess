-- +goose Up
-- Manual admin overrides of directory data (e.g. wrong hire dates from Entra).
-- overrides: field → value that wins over every import (Graph/Entra, XLSX, self-edit in manual tenants);
--            keys: displayName, givenName, surname, departmentIds (primary first), jobTitle, managerId,
--            location, hireDate (YYYY-MM-DD), shortCode, photoKey. A present key with null = "overridden to empty".
-- imported:  snapshot of the last values delivered by the source (same keys + source = entra | seed | xlsx | manual),
--            so removing an override restores the imported value immediately.
-- The effective columns (display_name, hire_date, …) keep holding the value in use, so all readers stay unchanged.
-- Backward compatible: new columns with defaults only (an old pod simply ignores them).
ALTER TABLE users
    ADD COLUMN overrides jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN imported  jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE users DROP COLUMN overrides, DROP COLUMN imported;
