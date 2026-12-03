package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PlanUsage: what a tenant currently uses of its plan limits (see internal/plans). Demo guests and super
// admins never count.
//   - Players: may play (player/moderator/tenant_admin), account enabled, not opted out
//   - Moderators / Admins: role moderator / tenant_admin, account enabled
//   - Objects: all people records – users incl. disabled ones (soft-deleted ones don't count) plus family persons without login (family
//     edition: children, deceased people, pets, not-yet-invited relatives; a linked person counts via its user)
type PlanUsage struct {
	TenantID   uuid.UUID `db:"tenant_id" json:"-"`
	Players    int       `db:"players" json:"players"`
	Moderators int       `db:"moderators" json:"moderators"`
	Admins     int       `db:"admins" json:"admins"`
	Objects    int       `db:"objects" json:"objects"`
}

// planUsageQuery: %[1]s is an additional filter on tenant_id ("" for all tenants).
func planUsageQuery(filter string) string {
	return `WITH u AS (SELECT tenant_id,
		count(*) FILTER (WHERE role IN ('player','moderator','tenant_admin') AND account_enabled
			AND NOT user_opt_out AND NOT admin_opt_out) AS players,
		count(*) FILTER (WHERE role = 'moderator' AND account_enabled) AS moderators,
		count(*) FILTER (WHERE role = 'tenant_admin' AND account_enabled) AS admins,
		count(*) FILTER (WHERE deleted_at IS NULL) AS objects
		FROM users WHERE NOT guest AND role <> 'super_admin'` + filter + ` GROUP BY tenant_id),
	p AS (SELECT tenant_id, count(*) AS n FROM family_persons WHERE user_id IS NULL AND deleted_at IS NULL` + filter + ` GROUP BY tenant_id)
	SELECT coalesce(u.tenant_id, p.tenant_id) AS tenant_id, coalesce(u.players, 0) AS players,
		coalesce(u.moderators, 0) AS moderators, coalesce(u.admins, 0) AS admins,
		coalesce(u.objects, 0) + coalesce(p.n, 0) AS objects
	FROM u FULL JOIN p ON p.tenant_id = u.tenant_id`
}

// CountPlanUsage counts one tenant's usage (works in RLS transactions and in the sys pool).
func CountPlanUsage(ctx context.Context, q Q, tenantID uuid.UUID) (PlanUsage, error) {
	rows, _ := q.Query(ctx, planUsageQuery(` AND tenant_id = $1`), tenantID)
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[PlanUsage])
	if err == pgx.ErrNoRows {
		return PlanUsage{TenantID: tenantID}, nil
	}
	return u, err
}

// ListPlanUsage counts all tenants (sys pool; tenants without people are missing).
func ListPlanUsage(ctx context.Context, q Q) (map[uuid.UUID]PlanUsage, error) {
	rows, _ := q.Query(ctx, planUsageQuery(""))
	list, err := pgx.CollectRows(rows, pgx.RowToStructByName[PlanUsage])
	out := make(map[uuid.UUID]PlanUsage, len(list))
	for _, u := range list {
		out[u.TenantID] = u
	}
	return out, err
}

// DirectoryUserExists: would UpsertDirectoryUser update an existing record (same Entra OID, or a local
// account without OID matching email/UPN) instead of creating a new one?
func DirectoryUserExists(ctx context.Context, q Q, tenantID uuid.UUID, oid, email, upn string) (bool, error) {
	if upn == "" {
		upn = email
	}
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE tenant_id=$1 AND (entra_oid=$2 OR (entra_oid IS NULL
		AND (lower(email) IN (lower($3), lower($4)) OR lower(coalesce(upn,'')) IN (lower($3), lower($4))))))`,
		tenantID, oid, email, upn).Scan(&ok)
	return ok, err
}
