-- +goose Up
-- Company questions: answer type per question (applies to all 4 answers). Own column instead of in the options JSON so
-- list/serving know the type without guessing from the options; target stays coarse (person | department | freetext | mixed).
-- Values: person_name | person_photo | person_title | person_code | department | location | image | text,
-- "mixed" only for legacy data (free text and people mixed – keeps playing as before, the editor converts on save).
ALTER TABLE questions ADD COLUMN answer_type text;
UPDATE questions SET answer_type = CASE target WHEN 'freetext' THEN 'text' WHEN 'person' THEN 'person_name' ELSE 'mixed' END
WHERE category = 'company';

-- +goose Down
ALTER TABLE questions DROP COLUMN answer_type;
