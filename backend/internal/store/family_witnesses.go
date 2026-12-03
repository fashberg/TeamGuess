package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// Wedding witnesses (migration 00054): persons who witnessed a marriage (married partner relation), ≤ 4 per relation.

// FamilyWitnesses loads all wedding witnesses of the tenant: relation id → person ids (oldest first). Soft-deleted
// persons are left out.
func FamilyWitnesses(ctx context.Context, q Q) (map[uuid.UUID][]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT w.relation_id, w.person_id FROM family_wedding_witnesses w
		JOIN family_persons p ON p.id = w.person_id WHERE p.deleted_at IS NULL ORDER BY w.created_at, w.person_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]uuid.UUID{}
	for rows.Next() {
		var rel, p uuid.UUID
		if err := rows.Scan(&rel, &p); err != nil {
			return nil, err
		}
		out[rel] = append(out[rel], p)
	}
	return out, rows.Err()
}

// AddFamilyWitness adds a wedding witness to a relation (no-op if already stored).
func AddFamilyWitness(ctx context.Context, q Q, tenantID, relationID, personID uuid.UUID, by *uuid.UUID) error {
	tag, err := q.Exec(ctx, `INSERT INTO family_wedding_witnesses (tenant_id, relation_id, person_id, created_by)
		VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenantID, relationID, personID, by)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return auditWitness(ctx, q, relationID, personID, true)
}

// auditWitness records an added/removed wedding witness on both spouses (relation.witnesses, value = witness name).
func auditWitness(ctx context.Context, q Q, relationID, personID uuid.UUID, added bool) error {
	r, err := getFamilyRelationAny(ctx, q, relationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	names, err := familyPersonNames(ctx, q, []uuid.UUID{personID})
	if err != nil {
		return err
	}
	return AuditFamily(ctx, q, auditRelationBoth(r, AuditRelationChanged, "relation.witnesses", "", func(bool) (string, string) {
		if added {
			return "", names[personID]
		}
		return names[personID], ""
	})...)
}

// RemoveFamilyWitness removes a wedding witness from a relation.
func RemoveFamilyWitness(ctx context.Context, q Q, relationID, personID uuid.UUID) error {
	tag, err := q.Exec(ctx, `DELETE FROM family_wedding_witnesses WHERE relation_id=$1 AND person_id=$2`, relationID, personID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return auditWitness(ctx, q, relationID, personID, false)
}

// carryFamilyWitnesses (merge): copies the witnesses of relation `old` to the re-created relation (tenant, kind, a, b)
// – RepointFamilyRelations deletes and re-inserts the relations of the duplicate; witnesses who became one of the
// spouses are dropped. Must run before `old` is deleted (the rows cascade with it).
func carryFamilyWitnesses(ctx context.Context, q Q, old uuid.UUID, tenantID uuid.UUID, kind string, a, b uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO family_wedding_witnesses (tenant_id, relation_id, person_id, created_by, created_at)
		SELECT w.tenant_id, r.id, w.person_id, w.created_by, w.created_at FROM family_wedding_witnesses w
		JOIN family_relations r ON r.tenant_id=$2 AND r.kind=$3 AND r.a_id=$4 AND r.b_id=$5
		WHERE w.relation_id=$1 AND r.id<>$1 AND w.person_id NOT IN ($4, $5) ON CONFLICT DO NOTHING`, old, tenantID, kind, a, b)
	return err
}

// repointFamilyWitnesses (merge): the duplicate's witness entries move to the surviving person; entries where the
// survivor is one of the spouses are dropped.
func repointFamilyWitnesses(ctx context.Context, q Q, from, into uuid.UUID) error {
	if _, err := q.Exec(ctx, `INSERT INTO family_wedding_witnesses (tenant_id, relation_id, person_id, created_by, created_at)
		SELECT w.tenant_id, w.relation_id, $2::uuid, w.created_by, w.created_at FROM family_wedding_witnesses w
		JOIN family_relations r ON r.id = w.relation_id
		WHERE w.person_id=$1 AND $2::uuid NOT IN (r.a_id, r.b_id) ON CONFLICT DO NOTHING`, from, into); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `DELETE FROM family_wedding_witnesses WHERE person_id=$1`, from)
	return err
}
