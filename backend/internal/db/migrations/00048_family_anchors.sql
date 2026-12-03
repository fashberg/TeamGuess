-- +goose Up
-- Visibility anchors for the family edition (multifamily.md, visibility filter – not active yet).
-- An anchor ties a login (user_id: the creator/inviter) to a person: "created by" (the user entered the person) or
-- "invited by" (the person's login signed up via the user's invite link). Anchors are no kinship edges: they never
-- appear in the tree, labels or questions; they only keep the two sides visible to each other, even without any
-- relation path (fresh invite, accidentally deleted relation). Only admins can remove one (removed_at, kept so that
-- the automatic recording never revives it).
CREATE TABLE family_anchors (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    person_id  uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('created', 'invited')),
    created_at timestamptz NOT NULL DEFAULT now(),
    removed_at timestamptz,
    removed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    UNIQUE (tenant_id, user_id, person_id, kind)
);
CREATE INDEX family_anchors_person ON family_anchors (person_id);
CREATE INDEX family_anchors_user ON family_anchors (user_id);

-- Backfill from the existing data: persons entered by players (not imports/admin panel, not the own person) and
-- persons whose login was invited via a personal invite link.
INSERT INTO family_anchors (tenant_id, user_id, person_id, kind, created_at)
SELECT p.tenant_id, p.created_by, p.id, 'created', p.created_at FROM family_persons p
WHERE p.created_by IS NOT NULL AND p.source = 'manual' AND p.user_id IS DISTINCT FROM p.created_by
ON CONFLICT DO NOTHING;
INSERT INTO family_anchors (tenant_id, user_id, person_id, kind, created_at)
SELECT p.tenant_id, r.inviter_id, p.id, 'invited', r.created_at FROM family_persons p
JOIN referrals r ON r.invitee_id = p.user_id AND r.tenant_id = p.tenant_id
WHERE r.inviter_id <> p.user_id
ON CONFLICT DO NOTHING;

-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE family_anchors ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant_isolation ON family_anchors USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON family_anchors TO teamguess_app;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_anchors;
