-- +goose Up
-- Family edition: family_persons.show_middle_name – whether the middle name is part of the displayed name.
-- Default off: the middle name is not shown in lists/tree/questions, but it can still be asked for
-- (template fam_middle_name). Backward compatible: new defaulted column only (older API pods ignore it).
ALTER TABLE family_persons ADD COLUMN IF NOT EXISTS show_middle_name boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE family_persons DROP COLUMN IF EXISTS show_middle_name;
