-- +goose Up
-- Family: players invite relatives within 2 kinship steps by email (api/family_invite.go). A player invitation is an
-- ordinary personal invitation (invitations, accepted via /api/auth/invite/{token}) that remembers the family person
-- it was sent for; accepting it credits the inviter like a referral and runs the family join effects (kids mode).
-- Only a new nullable column → backward compatible (old pods ignore it).
ALTER TABLE invitations ADD COLUMN IF NOT EXISTS family_person_id uuid REFERENCES family_persons(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS invitations_family_person_idx ON invitations (family_person_id) WHERE family_person_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS invitations_family_person_idx;
ALTER TABLE invitations DROP COLUMN IF EXISTS family_person_id;
