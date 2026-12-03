-- +goose Up
-- Partial birth and death dates of family persons (family/partialdate.go): besides a full date a date may be known
-- only by day and month ("--03-14") or only by its year ("1952").
--
-- Storage: birth_date / death_date keep holding FULL dates only; partial dates go into the new columns
-- birth_year (year only) or birth_month + birth_day (day/month only), death_* alike. Every existing reader of
-- birth_date/death_date (an old pod during the rolling deploy, SQL such as the minor check, the duplicate index
-- family_persons_dup and the CHECK death_date >= birth_date) therefore sees a partial date as unknown and can never
-- misread a year-only date as a January 1 birthday or derive an age from a day/month date. A full date wins over
-- stale partial columns (an old pod may set birth_date without clearing them); the new code always writes one form.
-- Nullable columns without defaults only → backward compatible.
ALTER TABLE family_persons
    ADD COLUMN birth_year  smallint CHECK (birth_year BETWEEN 1 AND 9999),
    ADD COLUMN birth_month smallint CHECK (birth_month BETWEEN 1 AND 12),
    ADD COLUMN birth_day   smallint CHECK (birth_day BETWEEN 1 AND 31),
    ADD COLUMN death_year  smallint CHECK (death_year BETWEEN 1 AND 9999),
    ADD COLUMN death_month smallint CHECK (death_month BETWEEN 1 AND 12),
    ADD COLUMN death_day   smallint CHECK (death_day BETWEEN 1 AND 31),
    -- a partial date is either year-only or day/month-only
    ADD CONSTRAINT family_persons_birth_parts CHECK ((birth_month IS NULL) = (birth_day IS NULL)
        AND (birth_year IS NULL OR birth_month IS NULL)),
    ADD CONSTRAINT family_persons_death_parts CHECK ((death_month IS NULL) = (death_day IS NULL)
        AND (death_year IS NULL OR death_month IS NULL));

-- +goose Down
ALTER TABLE family_persons DROP CONSTRAINT family_persons_birth_parts, DROP CONSTRAINT family_persons_death_parts,
    DROP COLUMN birth_year, DROP COLUMN birth_month, DROP COLUMN birth_day,
    DROP COLUMN death_year, DROP COLUMN death_month, DROP COLUMN death_day;
