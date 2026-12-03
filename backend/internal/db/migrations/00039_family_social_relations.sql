-- +goose Up
-- Family edition: social relation kinds (no kinship, never inferred): friend, colleague, neighbor (unordered,
-- a < b) and boss (a = boss, b = employee). Only the CHECK constraint on family_relations.kind is widened –
-- backward compatible (older API pods ignore unknown kinds when building the graph).
ALTER TABLE family_relations DROP CONSTRAINT IF EXISTS family_relations_kind_check;
ALTER TABLE family_relations ADD CONSTRAINT family_relations_kind_check
    CHECK (kind IN ('parent', 'partner', 'godparent', 'owner', 'sibling', 'friend', 'colleague', 'neighbor', 'boss'));

-- +goose Down
DELETE FROM family_relations WHERE kind IN ('friend', 'colleague', 'neighbor', 'boss');
ALTER TABLE family_relations DROP CONSTRAINT IF EXISTS family_relations_kind_check;
ALTER TABLE family_relations ADD CONSTRAINT family_relations_kind_check
    CHECK (kind IN ('parent', 'partner', 'godparent', 'owner', 'sibling'));
