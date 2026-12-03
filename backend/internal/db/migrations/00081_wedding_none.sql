-- +goose Up
-- Marriages: "no civil / no church wedding (or unknown)" per marriage – the wedding to-dos ask "Did A and B marry in
-- church?" (yes → date, no → flag) and stop asking once a date or the flag is recorded. Setting a date clears the flag.
-- Only new columns with defaults → backward compatible (old pods don't select them).
ALTER TABLE family_relations ADD COLUMN IF NOT EXISTS no_civil boolean NOT NULL DEFAULT false;
ALTER TABLE family_relations ADD COLUMN IF NOT EXISTS no_church boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE family_relations DROP COLUMN IF EXISTS no_church;
ALTER TABLE family_relations DROP COLUMN IF EXISTS no_civil;
