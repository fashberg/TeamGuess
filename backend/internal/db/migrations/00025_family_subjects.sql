-- +goose Up
-- Family edition: question subjects are family person ids (family_persons.id) instead of user ids.
-- player_knowledge.subject_id therefore no longer references users. question_instances, autogen_stats and
-- question_reports never had an FK on subject_id. In company tenants subject_id is still a user id; the
-- former ON DELETE CASCADE is replaced by a trigger on users (and family persons are purged explicitly via
-- store.PurgeFamilyPerson).
ALTER TABLE player_knowledge DROP CONSTRAINT IF EXISTS player_knowledge_subject_id_fkey;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION purge_subject_knowledge() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM player_knowledge WHERE subject_id = OLD.id;
    RETURN OLD;
END $$;
-- +goose StatementEnd

CREATE TRIGGER users_purge_subject_knowledge AFTER DELETE ON users
    FOR EACH ROW EXECUTE FUNCTION purge_subject_knowledge();
CREATE TRIGGER family_persons_purge_subject_knowledge AFTER DELETE ON family_persons
    FOR EACH ROW EXECUTE FUNCTION purge_subject_knowledge();

-- +goose Down
DROP TRIGGER IF EXISTS family_persons_purge_subject_knowledge ON family_persons;
DROP TRIGGER IF EXISTS users_purge_subject_knowledge ON users;
DROP FUNCTION IF EXISTS purge_subject_knowledge();
