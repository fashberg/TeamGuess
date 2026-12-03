package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Family visibility anchors (migration 00048): "created by" / "invited by" links between a login and a person.
// Not kinship: they only keep both sides visible to each other (visibility filter, docs/multifamily.md).
const (
	AnchorCreated = "created"
	AnchorInvited = "invited"
)

type FamilyAnchor struct {
	ID        uuid.UUID  `db:"id" json:"id"`
	UserID    uuid.UUID  `db:"user_id" json:"userId"`     // creator / inviter
	PersonID  uuid.UUID  `db:"person_id" json:"personId"` // created / invited person
	Kind      string     `db:"kind" json:"kind"`
	CreatedAt time.Time  `db:"created_at" json:"createdAt"`
	RemovedAt *time.Time `db:"removed_at" json:"removedAt"`
	RemovedBy *uuid.UUID `db:"removed_by" json:"removedBy"`
}

// ListFamilyAnchors: all anchors of the tenant incl. removed ones.
func ListFamilyAnchors(ctx context.Context, q Q) ([]FamilyAnchor, error) {
	rows, _ := q.Query(ctx, `SELECT id, user_id, person_id, kind, created_at, removed_at, removed_by FROM family_anchors
		ORDER BY created_at, id`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[FamilyAnchor])
}

// EnsureFamilyAnchors records the anchors of a person (idempotent; an anchor removed by an admin stays removed):
// "created" for a person entered by a player (not the own person, not imports/admin panel) and "invited" when the
// person's login signed up via someone's invite link.
func EnsureFamilyAnchors(ctx context.Context, q Q, personID uuid.UUID) error {
	if _, err := q.Exec(ctx, `INSERT INTO family_anchors (tenant_id, user_id, person_id, kind)
		SELECT p.tenant_id, p.created_by, p.id, 'created' FROM family_persons p
		WHERE p.id=$1 AND p.created_by IS NOT NULL AND p.source='manual' AND p.user_id IS DISTINCT FROM p.created_by
		ON CONFLICT DO NOTHING`, personID); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO family_anchors (tenant_id, user_id, person_id, kind)
		SELECT p.tenant_id, r.inviter_id, p.id, 'invited' FROM family_persons p JOIN referrals r ON r.invitee_id = p.user_id
		WHERE p.id=$1 AND r.inviter_id <> p.user_id
		ON CONFLICT DO NOTHING`, personID)
	return err
}

// RepointFamilyAnchors moves the anchors of a merged duplicate to the surviving person.
func RepointFamilyAnchors(ctx context.Context, q Q, from, into uuid.UUID) error {
	if _, err := q.Exec(ctx, `INSERT INTO family_anchors (tenant_id, user_id, person_id, kind, created_at, removed_at, removed_by)
		SELECT tenant_id, user_id, $2, kind, created_at, removed_at, removed_by FROM family_anchors WHERE person_id=$1
		ON CONFLICT DO NOTHING`, from, into); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `DELETE FROM family_anchors WHERE person_id=$1`, from)
	return err
}

// SetFamilyAnchorRemoved removes (by = admin) or restores (by = nil) an anchor.
func SetFamilyAnchorRemoved(ctx context.Context, q Q, id uuid.UUID, by *uuid.UUID) (FamilyAnchor, error) {
	rows, _ := q.Query(ctx, `UPDATE family_anchors SET removed_at = CASE WHEN $2::uuid IS NULL THEN NULL ELSE now() END,
		removed_by=$2 WHERE id=$1 RETURNING id, user_id, person_id, kind, created_at, removed_at, removed_by`, id, by)
	a, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[FamilyAnchor])
	return a, notFound(err)
}

// ---- relation suggestions rejected with "Stimmt nicht" (migration 00053) ----

// RejectFamilySuggestion stores "person is not <kind> of other" (idempotent).
func RejectFamilySuggestion(ctx context.Context, q Q, tenantID, person, other uuid.UUID, kind string, by uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO family_suggestion_rejects (tenant_id, person_id, other_id, kind, created_by) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT DO NOTHING`, tenantID, person, other, kind, by)
	return err
}

// FamilySuggestionRejects: the rejected suggestions as "person|other|kind" keys.
func FamilySuggestionRejects(ctx context.Context, q Q) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT person_id, other_id, kind FROM family_suggestion_rejects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p, o uuid.UUID
		var k string
		if err := rows.Scan(&p, &o, &k); err != nil {
			return nil, err
		}
		out[p.String()+"|"+o.String()+"|"+k] = true
	}
	return out, rows.Err()
}

// ClearFamilySuggestionRejects drops the rejections between two persons (a relation between them was added).
func ClearFamilySuggestionRejects(ctx context.Context, q Q, a, b uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM family_suggestion_rejects WHERE (person_id=$1 AND other_id=$2) OR (person_id=$2 AND other_id=$1)`, a, b)
	return err
}
