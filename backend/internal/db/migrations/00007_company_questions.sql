-- +goose Up
-- Company questions (category 'company'): created by admins, freely chosen answers (free text/person/random person).
-- They have no creator from the directory (creator_id NULL); created_by records the admin
-- (for super admins possibly an account from another tenant). Player questions still require creator_id.
ALTER TABLE questions
    ALTER COLUMN creator_id DROP NOT NULL,
    ADD COLUMN created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD CONSTRAINT questions_creator_required CHECK (category = 'company' OR creator_id IS NOT NULL);

-- +goose Down
DELETE FROM questions WHERE creator_id IS NULL;
ALTER TABLE questions DROP CONSTRAINT questions_creator_required, DROP COLUMN created_by;
ALTER TABLE questions ALTER COLUMN creator_id SET NOT NULL;
