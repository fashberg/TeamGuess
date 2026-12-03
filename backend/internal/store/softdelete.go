package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Soft delete of people (migration 00040) ----
//
// Deleting a person in the admin area is always a soft delete first:
//   - users: deleted_at/deleted_by are set and the account is disabled (account_enabled=false, the previous value
//     is kept in enabled_before_delete). Every existing visibility filter treats the account like a disabled one
//     (directory, questions, org chart, people lists/search, login, sessions); leaderboards and plan counting
//     filter deleted_at explicitly. Game data stays untouched until the final purge, so a restore is lossless.
//   - family_persons: deleted_at/deleted_by; the person and every relation touching it are invisible (tree,
//     questions, lists, to-dos, options) until restored.
//
// After DeletedRetention the daily privacy job purges for good (game.Engine.PurgeDeleted*): game data
// (PurgeGameData / PurgeFamilyPerson), photos, the rows themselves. A purged Entra account leaves a tombstone in
// directory_overrides so the Graph sync doesn't import it again.

// DeletedRetention: soft-deleted people are purged for good after 30 days (daily privacy job).
const DeletedRetention = 30 * 24 * time.Hour

// PurgeAt: when a person deleted at `at` will be purged automatically.
func PurgeAt(at time.Time) time.Time { return at.Add(DeletedRetention) }

// ErrNotDeleted: restore/purge of a person that isn't soft-deleted.
var ErrNotDeleted = errors.New("not_deleted")

// SoftDeleteUser marks an account as deleted and disables it (ErrNotFound if missing or already deleted).
func SoftDeleteUser(ctx context.Context, q Q, id uuid.UUID, by *uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE users SET deleted_at=now(), deleted_by=$2, enabled_before_delete=account_enabled,
		account_enabled=false, updated_at=now() WHERE id=$1 AND deleted_at IS NULL AND NOT guest`, id, by)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RestoreUser undoes a soft delete; the account gets the enabled state the directory sources last wanted
// (enabled_before_delete, default enabled). ErrNotDeleted if the account isn't deleted.
func RestoreUser(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE users SET deleted_at=NULL, deleted_by=NULL, account_enabled=coalesce(enabled_before_delete, true),
		enabled_before_delete=NULL, updated_at=now() WHERE id=$1 AND deleted_at IS NOT NULL`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotDeleted
	}
	return err
}

// DeletedUsersBefore: soft-deleted accounts whose deletion is older than cutoff (auto purge).
func DeletedUsersBefore(ctx context.Context, q Q, cutoff time.Time) ([]uuid.UUID, error) {
	return collectIDs(q.Query(ctx, `SELECT id FROM users WHERE deleted_at IS NOT NULL AND deleted_at < $1`, cutoff))
}

// UserPurge describes what PurgeDeletedUser removed; the caller deletes the files after the commit and cleans
// up leaderboards/caches.
type UserPurge struct {
	Photos   []string   // photo keys of the account and its linked (deleted) family person
	EntraOID *string    // tombstoned in directory_overrides (Entra accounts only)
	PersonID *uuid.UUID // linked family person that was purged with the account
}

// PurgeDeletedUser deletes a soft-deleted account for good (in the caller's transaction): game data
// (PurgeGameData), a linked family person that is soft-deleted too (PurgeFamilyPerson), the users row (own
// questions, credentials, invitations, settings cascade). Entra accounts get a directory tombstone so the
// Graph sync doesn't recreate them. ErrNotDeleted unless the account is soft-deleted.
func PurgeDeletedUser(ctx context.Context, q Q, tenantID, id uuid.UUID) (UserPurge, error) {
	var out UserPurge
	var deleted *time.Time
	var keys []*string
	err := q.QueryRow(ctx, `SELECT deleted_at, entra_oid, ARRAY[photo_key, overrides->>'photoKey', imported->>'photoKey']
		FROM users WHERE id=$1`, id).Scan(&deleted, &out.EntraOID, &keys)
	if err != nil {
		return out, notFound(err)
	}
	if deleted == nil {
		return out, ErrNotDeleted
	}
	seen := map[string]bool{}
	add := func(k *string) {
		if k != nil && *k != "" && !seen[*k] {
			seen[*k] = true
			out.Photos = append(out.Photos, *k)
		}
	}
	for _, k := range keys {
		add(k)
	}
	if _, err := PurgeGameData(ctx, q, id); err != nil {
		return out, err
	}
	// linked family person: purged with the account when it is soft-deleted too; a live person stays (unlinked
	// by the FK) – it is other members' family data
	var pid uuid.UUID
	var pDeleted *time.Time
	err = q.QueryRow(ctx, `SELECT id, deleted_at FROM family_persons WHERE user_id=$1`, id).Scan(&pid, &pDeleted)
	switch {
	case err == nil && pDeleted != nil:
		photo, err := purgeFamilyPersonRow(ctx, q, pid)
		if err != nil {
			return out, err
		}
		add(photo)
		out.PersonID = &pid
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}
	if out.EntraOID != nil && *out.EntraOID != "" {
		if _, err := q.Exec(ctx, `INSERT INTO directory_overrides (tenant_id, entra_oid, deleted_at) VALUES ($1,$2,now())
			ON CONFLICT (tenant_id, entra_oid) DO UPDATE SET deleted_at=now()`, tenantID, *out.EntraOID); err != nil {
			return out, err
		}
	}
	if _, err := DeleteUsers(ctx, q, []uuid.UUID{id}); err != nil {
		return out, err
	}
	return out, nil
}

// DeletedDirectoryOIDs: tombstones of purged Entra accounts (sys pool or RLS transaction).
func DeletedDirectoryOIDs(ctx context.Context, q Q, tenantID uuid.UUID) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT entra_oid FROM directory_overrides WHERE tenant_id=$1 AND deleted_at IS NOT NULL`, tenantID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make(map[string]bool, len(list))
	for _, oid := range list {
		out[oid] = true
	}
	return out, err
}

// ReadmitDirectoryOID lifts the tombstone of a purged Entra account (next sync imports it again).
func ReadmitDirectoryOID(ctx context.Context, q Q, tenantID uuid.UUID, oid string) error {
	_, err := q.Exec(ctx, `UPDATE directory_overrides SET deleted_at=NULL WHERE tenant_id=$1 AND entra_oid=$2`, tenantID, oid)
	return err
}

// ---- family persons ----

// SoftDeleteFamilyPerson marks a person as deleted (relations become invisible with it). unlink: drop the login
// link (a player deleting their own person keeps their account; restore then brings back an unlinked person).
func SoftDeleteFamilyPerson(ctx context.Context, q Q, id uuid.UUID, by *uuid.UUID, unlink bool) error {
	var oldUser *uuid.UUID
	err := q.QueryRow(ctx, `WITH o AS (SELECT id, user_id FROM family_persons WHERE id=$1 AND deleted_at IS NULL FOR UPDATE)
		UPDATE family_persons p SET deleted_at=now(), deleted_by=$2, updated_at=now(),
		user_id = CASE WHEN $3 THEN NULL ELSE p.user_id END FROM o WHERE p.id=o.id RETURNING o.user_id`, id, by, unlink).Scan(&oldUser)
	if err != nil {
		return notFound(err)
	}
	note := ""
	if unlink && oldUser != nil {
		note = "login_unlinked"
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditPersonDeleted, Note: note})
}

// RestoreFamilyPerson undoes a soft delete. ErrDuplicatePerson if a live person with the same name and birth date
// was created meanwhile; ErrNotDeleted if the person isn't deleted.
func RestoreFamilyPerson(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE family_persons SET deleted_at=NULL, deleted_by=NULL, updated_at=now()
		WHERE id=$1 AND deleted_at IS NOT NULL`, id)
	if isUniqueViolation(err, "family_persons_dup") {
		return ErrDuplicatePerson
	}
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotDeleted
	}
	if err != nil {
		return err
	}
	return AuditFamily(ctx, q, FamilyAuditEntry{PersonID: id, Action: AuditPersonRestored})
}

// DeletedFamilyPerson: a row of the admin "deleted" list.
type DeletedFamilyPerson struct {
	FamilyPerson
	DeletedAt time.Time  `db:"deleted_at"`
	DeletedBy *uuid.UUID `db:"deleted_by"`
	ByName    *string    `db:"deleted_by_name"`
}

// ListDeletedFamilyPersons: soft-deleted persons of the tenant, most recently deleted first.
func ListDeletedFamilyPersons(ctx context.Context, q Q) ([]DeletedFamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+prefixed("p.", familyPersonCols)+`, p.deleted_at, p.deleted_by, b.display_name AS deleted_by_name
		FROM family_persons p LEFT JOIN users b ON b.id = p.deleted_by
		WHERE p.deleted_at IS NOT NULL ORDER BY p.deleted_at DESC, p.id`)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[DeletedFamilyPerson])
	for i := range list {
		list[i].fillDates()
	}
	return list, err
}

// GetDeletedFamilyPerson loads a soft-deleted person (ErrNotFound if missing, ErrNotDeleted if live).
func GetDeletedFamilyPerson(ctx context.Context, q Q, id uuid.UUID) (FamilyPerson, error) {
	rows, _ := q.Query(ctx, `SELECT `+familyPersonCols+`, deleted_at FROM family_persons WHERE id=$1`, id)
	type row struct {
		FamilyPerson
		DeletedAt *time.Time `db:"deleted_at"`
	}
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[row])
	if err != nil {
		return FamilyPerson{}, notFound(err)
	}
	r.fillDates()
	if r.DeletedAt == nil {
		return r.FamilyPerson, ErrNotDeleted
	}
	return r.FamilyPerson, nil
}

// DeletedFamilyPersonsBefore: soft-deleted persons whose deletion is older than cutoff (auto purge).
func DeletedFamilyPersonsBefore(ctx context.Context, q Q, cutoff time.Time) ([]uuid.UUID, error) {
	return collectIDs(q.Query(ctx, `SELECT id FROM family_persons WHERE deleted_at IS NOT NULL AND deleted_at < $1`, cutoff))
}

// PurgeDeletedFamilyPerson deletes a soft-deleted person for good (subject data, contribution refs, the row;
// relations cascade). Returns the photo key for the caller to delete. A linked login is not touched here (the
// caller purges a deleted account via PurgeDeletedUser, which takes the person along).
func PurgeDeletedFamilyPerson(ctx context.Context, q Q, id uuid.UUID) (*string, error) {
	if _, err := GetDeletedFamilyPerson(ctx, q, id); err != nil {
		return nil, err
	}
	return purgeFamilyPersonRow(ctx, q, id)
}

// purgeFamilyPersonRow: PurgeFamilyPerson + clear contribution refs (fingerprints stay) + delete the row.
func purgeFamilyPersonRow(ctx context.Context, q Q, id uuid.UUID) (*string, error) {
	if _, err := q.Exec(ctx, `UPDATE family_contributions SET ref_id=NULL WHERE ref_id=$1
		OR ref_id IN (SELECT r.id FROM family_relations r WHERE r.a_id=$1 OR r.b_id=$1)`, id); err != nil {
		return nil, err
	}
	return DeleteFamilyPerson(ctx, q, id)
}

// prefixed qualifies a comma-separated column list with a table alias.
func prefixed(alias, cols string) string {
	out := []byte{}
	start := true
	for i := 0; i < len(cols); i++ {
		c := cols[i]
		if start && c != ' ' && c != '\n' && c != '\t' {
			out = append(out, alias...)
			start = false
		}
		out = append(out, c)
		if c == ',' {
			start = true
		}
	}
	return string(out)
}
