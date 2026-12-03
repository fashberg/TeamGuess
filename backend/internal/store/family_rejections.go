package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// FamilyRejection: a rejected family moderation entry (migration 00064) – reason, snapshot of the queue sentence and
// what a restore needs.
type FamilyRejection struct {
	ID         uuid.UUID   `db:"id" json:"id"`
	Type       string      `db:"type" json:"type"`
	TargetID   uuid.UUID   `db:"target_id" json:"targetId"`
	PersonIDs  []uuid.UUID `db:"person_ids" json:"-"`
	Refs       []uuid.UUID `db:"refs" json:"-"`
	ClaimUser  *uuid.UUID  `db:"claim_user" json:"-"`
	Text       string      `db:"text" json:"text"`
	TextEn     string      `db:"text_en" json:"textEn"`
	Reason     string      `db:"reason" json:"reason"`
	RejectedBy *uuid.UUID  `db:"rejected_by" json:"-"`
	ByName     *string     `db:"rejected_by_name" json:"rejectedBy"`
	RejectedAt time.Time   `db:"rejected_at" json:"rejectedAt"`
	// Restorable: the entry is still rejected (soft-deleted person/relation, unlinked claim) and can be undone.
	Restorable bool `db:"restorable" json:"restorable"`
}

// InsertFamilyRejection records a rejection (inside the moderation transaction).
func InsertFamilyRejection(ctx context.Context, q Q, tenantID uuid.UUID, r FamilyRejection) error {
	if r.Refs == nil {
		r.Refs = []uuid.UUID{} // NOT NULL column
	}
	if r.PersonIDs == nil {
		r.PersonIDs = []uuid.UUID{}
	}
	_, err := q.Exec(ctx, `INSERT INTO family_mod_rejections (tenant_id, type, target_id, person_ids, refs, claim_user, text, text_en,
		reason, rejected_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, tenantID, r.Type, r.TargetID, r.PersonIDs, r.Refs, r.ClaimUser,
		r.Text, r.TextEn, r.Reason, r.RejectedBy)
	return err
}

const familyRejectionSelect = `SELECT r.id, r.type, r.target_id, r.person_ids, r.refs, r.claim_user, r.text, r.text_en, r.reason,
	r.rejected_by, u.display_name AS rejected_by_name, r.rejected_at,
	CASE r.type
		WHEN 'person' THEN EXISTS (SELECT 1 FROM family_persons p WHERE p.id = r.target_id AND p.deleted_at IS NOT NULL)
		WHEN 'relation' THEN EXISTS (SELECT 1 FROM family_relations x WHERE x.id = r.target_id AND x.deleted_at IS NOT NULL)
		WHEN 'claim' THEN EXISTS (SELECT 1 FROM family_persons p WHERE p.id = r.target_id AND p.deleted_at IS NULL AND p.user_id IS NULL)
		ELSE false END AS restorable
	FROM family_mod_rejections r LEFT JOIN users u ON u.id = r.rejected_by`

// ListFamilyRejections: rejections not restored yet within DeletedRetention, newest first; by != nil limits the list
// to that moderator's own rejections.
func ListFamilyRejections(ctx context.Context, q Q, by *uuid.UUID, limit int) ([]FamilyRejection, error) {
	rows, _ := q.Query(ctx, familyRejectionSelect+` WHERE r.restored_at IS NULL AND r.rejected_at > now() - make_interval(secs => $1)
		AND ($2::uuid IS NULL OR r.rejected_by = $2) ORDER BY r.rejected_at DESC, r.id LIMIT $3`, DeletedRetention.Seconds(), by, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[FamilyRejection])
}

// GetFamilyRejection loads one rejection that isn't restored yet.
func GetFamilyRejection(ctx context.Context, q Q, id uuid.UUID) (FamilyRejection, error) {
	rows, _ := q.Query(ctx, familyRejectionSelect+` WHERE r.id = $1 AND r.restored_at IS NULL`, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRejection])
	return r, notFound(err)
}

// MarkFamilyRejectionRestored closes a rejection.
func MarkFamilyRejectionRestored(ctx context.Context, q Q, id uuid.UUID, by *uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE family_mod_rejections SET restored_at=now(), restored_by=$2 WHERE id=$1`, id, by)
	return err
}

// RestoreFamilyRelation undoes a soft delete of an edge (ErrRelationExists if the same edge was entered again
// meanwhile, ErrNotDeleted if it is live).
func RestoreFamilyRelation(ctx context.Context, q Q, id uuid.UUID) error {
	rows, _ := q.Query(ctx, `UPDATE family_relations SET deleted_at=NULL, deleted_by=NULL WHERE id=$1 AND deleted_at IS NOT NULL
		RETURNING `+familyRelationCols, id)
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyRelation])
	if isUniqueViolation(err, "") {
		return ErrRelationExists
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotDeleted
	}
	if err != nil {
		return err
	}
	return AuditFamily(ctx, q, auditRelationAdded(r, "restored")...)
}

// UnrevertFamilyContributions undoes RevertFamilyContributions for refs and returns user → points to book again.
func UnrevertFamilyContributions(ctx context.Context, q Q, refs []uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := q.Query(ctx, `UPDATE family_contributions SET reverted=false WHERE ref_id = ANY($1) AND reverted AND points > 0
		RETURNING user_id, points`, refs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var u uuid.UUID
		var p int
		if err := rows.Scan(&u, &p); err != nil {
			return nil, err
		}
		out[u] += p
	}
	return out, rows.Err()
}
