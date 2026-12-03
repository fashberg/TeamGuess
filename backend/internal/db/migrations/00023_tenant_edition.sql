-- +goose Up
-- Family edition: every tenant has an immutable edition (company = default for all existing tenants,
-- family = get-to-know-your-family, see internal/family). Default only → backward compatible.
ALTER TABLE tenants ADD COLUMN edition text NOT NULL DEFAULT 'company'
    CHECK (edition IN ('company', 'family'));

-- +goose Down
ALTER TABLE tenants DROP COLUMN edition;
