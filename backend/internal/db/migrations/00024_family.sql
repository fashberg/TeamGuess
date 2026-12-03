-- +goose Up
-- Family edition data model (only used by tenants with edition = 'family').
--
-- family_persons: the single source of personal data in family tenants. A person may be linked to a login
-- account (user_id); children, deceased people, pets and not-yet-invited relatives have no login.
-- Name/photo are mirrored person → users on save so leaderboards and /me keep working.
CREATE TABLE family_persons (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id         uuid UNIQUE REFERENCES users(id) ON DELETE SET NULL,
    kind            text NOT NULL DEFAULT 'person' CHECK (kind IN ('person', 'pet')),
    given_name      text NOT NULL,
    middle_name     text NOT NULL DEFAULT '',
    surname         text NOT NULL DEFAULT '',
    maiden_name     text NOT NULL DEFAULT '',
    gender          text NOT NULL DEFAULT 'x' CHECK (gender IN ('m', 'f', 'x')),
    residence       text NOT NULL DEFAULT '',
    birth_date      date,
    death_date      date CHECK (death_date IS NULL OR birth_date IS NULL OR death_date >= birth_date),
    profession      text NOT NULL DEFAULT '',
    species         text NOT NULL DEFAULT '',
    photo_key       text,
    private_fields  text[] NOT NULL DEFAULT '{}',  -- subset of birth_date|residence|profession|photo
    excluded        boolean NOT NULL DEFAULT false, -- opt-out: never used in questions
    source          text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'xlsx', 'demo', 'admin')),
    created_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    confirmed_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX family_persons_tenant ON family_persons (tenant_id);
-- hard duplicate guard (same name + birth date)
CREATE UNIQUE INDEX family_persons_dup ON family_persons (tenant_id, lower(given_name), lower(surname), birth_date)
    WHERE kind = 'person' AND birth_date IS NOT NULL;

-- family_relations: canonical edges. parent: a=parent b=child; partner/sibling: unordered (a < b);
-- godparent: a=godparent b=godchild; owner: a=owner b=pet. Everything else is derived (internal/family).
CREATE TABLE family_relations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('parent', 'partner', 'godparent', 'owner', 'sibling')),
    a_id         uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    b_id         uuid NOT NULL REFERENCES family_persons(id) ON DELETE CASCADE,
    status       text NOT NULL DEFAULT 'current' CHECK (status IN ('current', 'former')),
    married      boolean NOT NULL DEFAULT false,
    civil_date   date,
    church_date  date,
    half         boolean NOT NULL DEFAULT false,
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    confirmed_at timestamptz,
    disputed_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    disputed_at  timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (a_id <> b_id),
    UNIQUE (tenant_id, kind, a_id, b_id)
);
CREATE INDEX family_relations_a ON family_relations (a_id);
CREATE INDEX family_relations_b ON family_relations (b_id);

-- family_contributions: points ledger for family contributions with fingerprints – the same fact
-- (person p|given|surname|birth, relation r|kind|fp a|fp b) is rewarded at most once per tenant, ever
-- (deleting and re-adding never pays twice). Kept on a game-data purge (anti-abuse).
CREATE TABLE family_contributions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('person', 'relation')),
    ref_id      uuid,
    fingerprint text NOT NULL,
    points      int NOT NULL,
    reverted    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX family_contributions_user ON family_contributions (user_id, created_at);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['family_persons', 'family_relations', 'family_contributions'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'teamguess_app') THEN
            EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO teamguess_app', t);
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS family_contributions;
DROP TABLE IF EXISTS family_relations;
DROP TABLE IF EXISTS family_persons;
