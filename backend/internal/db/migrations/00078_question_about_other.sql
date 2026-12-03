-- +goose Up
-- Family own questions "about someone else" (category 'other', game/creator.go): the creator picks a family person
-- who is the correct answer (also stored as options[0] = {kind: person, ref}). subject_status tracks the subject's
-- decision when the subject is a player (open → accepted | rejected; NULL for persons without login).
-- Only new nullable columns → backward compatible (old pods ignore them; category is free text).
ALTER TABLE questions ADD COLUMN IF NOT EXISTS subject_person_id uuid REFERENCES family_persons(id) ON DELETE SET NULL;
ALTER TABLE questions ADD COLUMN IF NOT EXISTS subject_status text
    CHECK (subject_status IS NULL OR subject_status IN ('open', 'accepted', 'rejected'));
ALTER TABLE questions ADD COLUMN IF NOT EXISTS subject_decided_at timestamptz;
ALTER TABLE questions ADD COLUMN IF NOT EXISTS subject_reason text;
-- last content edit by the creator/suggester (own questions, family question suggestions); NULL = never edited
ALTER TABLE questions ADD COLUMN IF NOT EXISTS updated_at timestamptz;
-- family question converted into an own player question by staff: status 'converted' (never served, never
-- reactivated or edited) and the link to the new question
ALTER TABLE questions ADD COLUMN IF NOT EXISTS converted_to uuid REFERENCES questions(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS questions_subject_person_idx ON questions (subject_person_id) WHERE subject_person_id IS NOT NULL;
-- moderation thread message kind "subject_rejected": the subject rejected a question about them (system message to
-- the creator); widening the CHECK is backward compatible
ALTER TABLE question_messages DROP CONSTRAINT IF EXISTS question_messages_kind_check;
ALTER TABLE question_messages ADD CONSTRAINT question_messages_kind_check
    CHECK (kind IN ('message', 'approved', 'rejected', 'edited', 'deactivated', 'subject_rejected'));

-- +goose Down
UPDATE question_messages SET kind='rejected' WHERE kind='subject_rejected';
ALTER TABLE question_messages DROP CONSTRAINT IF EXISTS question_messages_kind_check;
ALTER TABLE question_messages ADD CONSTRAINT question_messages_kind_check
    CHECK (kind IN ('message', 'approved', 'rejected', 'edited', 'deactivated'));
DROP INDEX IF EXISTS questions_subject_person_idx;
ALTER TABLE questions DROP COLUMN IF EXISTS converted_to;
ALTER TABLE questions DROP COLUMN IF EXISTS updated_at;
ALTER TABLE questions DROP COLUMN IF EXISTS subject_reason;
ALTER TABLE questions DROP COLUMN IF EXISTS subject_decided_at;
ALTER TABLE questions DROP COLUMN IF EXISTS subject_status;
ALTER TABLE questions DROP COLUMN IF EXISTS subject_person_id;
