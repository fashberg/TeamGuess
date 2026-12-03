package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// These functions run exclusively in the sys pool (tables without RLS grant for the app role).

type LocalCredential struct {
	UserID         uuid.UUID  `db:"user_id"`
	PasswordHash   string     `db:"password_hash"`
	TOTPSecretEnc  *string    `db:"totp_secret_enc"`
	TOTPEnabled    bool       `db:"totp_enabled"`
	FailedAttempts int        `db:"failed_attempts"`
	LockedUntil    *time.Time `db:"locked_until"`
	UpdatedAt      time.Time  `db:"updated_at"`
	// PasswordStrength: weak | medium | strong; nil = legacy (set before the classes existed → counts as medium)
	PasswordStrength *string `db:"password_strength"`
}

func GetCredential(ctx context.Context, q Q, userID uuid.UUID) (LocalCredential, error) {
	rows, _ := q.Query(ctx, `SELECT user_id, password_hash, totp_secret_enc, totp_enabled, failed_attempts, locked_until, updated_at,
		password_strength FROM local_credentials WHERE user_id=$1`, userID)
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[LocalCredential])
	return c, notFound(err)
}

// SetPassword sets the password and forces a new TOTP setup. strength: the class of the new password ("" = unknown,
// stored as NULL).
func SetPassword(ctx context.Context, q Q, userID uuid.UUID, hash, strength string) error {
	_, err := q.Exec(ctx, `INSERT INTO local_credentials (user_id, password_hash, password_strength) VALUES ($1,$2,nullif($3,''))
		ON CONFLICT (user_id) DO UPDATE SET password_hash=$2, password_strength=nullif($3,''), totp_secret_enc=NULL,
			totp_enabled=false, failed_attempts=0, locked_until=NULL, updated_at=now()`, userID, hash, strength)
	return err
}

// SetPasswordStrength stores the class of the current password (legacy passwords, classified at login).
func SetPasswordStrength(ctx context.Context, q Q, userID uuid.UUID, strength string) error {
	_, err := q.Exec(ctx, `UPDATE local_credentials SET password_strength=$2 WHERE user_id=$1`, userID, strength)
	return err
}

// DeleteCredential removes password + TOTP and all passkeys (login reset, invitation accepted) – old credentials
// are invalid immediately.
func DeleteCredential(ctx context.Context, q Q, userID uuid.UUID) error {
	if _, err := q.Exec(ctx, `DELETE FROM local_credentials WHERE user_id=$1`, userID); err != nil {
		return err
	}
	return DeletePasskeys(ctx, q, userID)
}

func EnableTOTP(ctx context.Context, q Q, userID uuid.UUID, secretEnc string) error {
	_, err := q.Exec(ctx, `UPDATE local_credentials SET totp_secret_enc=$2, totp_enabled=true, updated_at=now() WHERE user_id=$1`,
		userID, secretEnc)
	return err
}

func RecordLoginFailure(ctx context.Context, q Q, userID uuid.UUID) error {
	// After a lockout expires, counting starts over (otherwise the very next failed attempt would lock again).
	_, err := q.Exec(ctx, `UPDATE local_credentials SET
		failed_attempts = CASE WHEN locked_until IS NOT NULL AND locked_until <= now() THEN 1 ELSE failed_attempts+1 END,
		locked_until = CASE WHEN locked_until IS NOT NULL AND locked_until <= now() THEN NULL
			WHEN failed_attempts+1 >= 5 THEN now() + interval '15 minutes' ELSE locked_until END
		WHERE user_id=$1`, userID)
	return err
}

func ResetLoginFailures(ctx context.Context, q Q, userID uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE local_credentials SET failed_attempts=0, locked_until=NULL WHERE user_id=$1`, userID)
	return err
}

type LocalAccount struct {
	UserID       uuid.UUID `db:"user_id"`
	TenantID     uuid.UUID `db:"tenant_id"`
	TenantName   string    `db:"tenant_name"`
	TenantSlug   string    `db:"tenant_slug"`
	Email        string    `db:"email"`
	Role         string    `db:"role"`
	TenantStatus string    `db:"tenant_status"`
}

// FindLocalAccounts finds accounts with a password by email or UPN (across tenants):
// admins everywhere, everyone else only in tenants with authMode "manual".
func FindLocalAccounts(ctx context.Context, q Q, login string) ([]LocalAccount, error) {
	rows, _ := q.Query(ctx, `SELECT u.id AS user_id, u.tenant_id, t.name AS tenant_name, t.slug AS tenant_slug, u.email, u.role,
		t.status AS tenant_status
		FROM users u JOIN tenants t ON t.id=u.tenant_id JOIN local_credentials c ON c.user_id=u.id
		WHERE (lower(u.email)=lower($1) OR lower(coalesce(u.upn,''))=lower($1))
		  AND u.account_enabled AND (u.role IN ('tenant_admin','super_admin') OR t.settings->>'authMode' = 'manual')
		ORDER BY t.name`, login)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[LocalAccount])
}

// LinkedAccount: account of the same person (email/UPN) in a tenant.
type LinkedAccount struct {
	UserID     uuid.UUID `db:"user_id" json:"userId"`
	TenantID   uuid.UUID `db:"tenant_id" json:"tenantId"`
	TenantName string    `db:"tenant_name" json:"tenantName"`
	TenantSlug string    `db:"tenant_slug" json:"tenantSlug"`
	Role       string    `db:"role" json:"role"`
	HasLocal   bool      `db:"has_local" json:"hasLocal"`
}

// LinkedAccounts (sys pool): active accounts with the same email or UPN in non-locked tenants.
func LinkedAccounts(ctx context.Context, q Q, email, upn string) ([]LinkedAccount, error) {
	if upn == "" {
		upn = email
	}
	rows, _ := q.Query(ctx, `SELECT u.id AS user_id, u.tenant_id, t.name AS tenant_name, t.slug AS tenant_slug, u.role,
		EXISTS (SELECT 1 FROM local_credentials c WHERE c.user_id=u.id) AS has_local
		FROM users u JOIN tenants t ON t.id=u.tenant_id
		WHERE u.account_enabled AND t.status <> 'inactive'
		  AND (lower(u.email) IN (lower($1), lower($2)) OR lower(coalesce(u.upn,'')) IN (lower($1), lower($2)))
		ORDER BY t.name`, email, upn)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[LinkedAccount])
}

// ---- Invitations ----

type Invitation struct {
	ID         uuid.UUID  `db:"id" json:"id"`
	TenantID   uuid.UUID  `db:"tenant_id" json:"tenantId"`
	TenantName string     `db:"tenant_name" json:"tenantName"`
	TenantSlug string     `db:"tenant_slug" json:"tenantSlug"`
	UserID     uuid.UUID  `db:"user_id" json:"userId"`
	Email      string     `db:"email" json:"email"`
	Name       string     `db:"display_name" json:"displayName"`
	Role       string     `db:"role" json:"role"`
	ExpiresAt  time.Time  `db:"expires_at" json:"expiresAt"`
	AcceptedAt *time.Time `db:"accepted_at" json:"acceptedAt"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	// current state of the invited account (decides TOTP and whether the link still works)
	UserRole       string `db:"user_role" json:"-"`
	AccountEnabled bool   `db:"account_enabled" json:"-"`
	// the account's address when the invitation was created (lower case; "" for older rows) – accepting it proves
	// only that address (super admin elevation, api/elevation.go)
	SentTo string `db:"sent_to" json:"-"`
	// who created the invitation (admin or, for player invitations, the inviting player)
	CreatedBy *uuid.UUID `db:"created_by" json:"-"`
	// player invitation of a family relative (00079): the family person it was sent for; nil for admin invitations
	FamilyPersonID *uuid.UUID `db:"family_person_id" json:"-"`
}

const invitationSelect = `SELECT i.id, i.tenant_id, t.name AS tenant_name, t.slug AS tenant_slug, i.user_id, u.email, u.display_name, i.role,
	i.expires_at, i.accepted_at, i.created_at, u.role AS user_role, u.account_enabled, coalesce(i.sent_to, '') AS sent_to,
	i.created_by, i.family_person_id
	FROM invitations i JOIN users u ON u.id=i.user_id JOIN tenants t ON t.id=i.tenant_id`

func CreateInvitation(ctx context.Context, q Q, tenantID, userID uuid.UUID, role, tokenHash string, expires time.Time, by uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO invitations (tenant_id, user_id, role, token_hash, expires_at, created_by, sent_to)
		VALUES ($1,$2,$3,$4,$5,$6,(SELECT lower(email) FROM users WHERE id=$2))`, tenantID, userID, role, tokenHash, expires, by)
	return err
}

// ReplaceInvitation creates a personal invitation and drops the person's pending (not yet accepted) ones in the
// same statement – a resent invitation invalidates the previous link.
func ReplaceInvitation(ctx context.Context, q Q, tenantID, userID uuid.UUID, role, tokenHash string, expires time.Time, by uuid.UUID) error {
	_, err := q.Exec(ctx, `WITH revoked AS (DELETE FROM invitations WHERE user_id=$2 AND accepted_at IS NULL)
		INSERT INTO invitations (tenant_id, user_id, role, token_hash, expires_at, created_by, sent_to)
		VALUES ($1,$2,$3,$4,$5,$6,(SELECT lower(email) FROM users WHERE id=$2))`, tenantID, userID, role, tokenHash, expires, by)
	return err
}

// ReplacePersonInvitation: ReplaceInvitation for a player invitation of a family relative – remembers the family
// person (accepting the link credits the inviter and runs the family join effects, api/family_invite.go).
func ReplacePersonInvitation(ctx context.Context, q Q, tenantID, userID, personID uuid.UUID, role, tokenHash string, expires time.Time, by uuid.UUID) error {
	_, err := q.Exec(ctx, `WITH revoked AS (DELETE FROM invitations WHERE user_id=$2 AND accepted_at IS NULL)
		INSERT INTO invitations (tenant_id, user_id, role, token_hash, expires_at, created_by, sent_to, family_person_id)
		VALUES ($1,$2,$3,$4,$5,$6,(SELECT lower(email) FROM users WHERE id=$2),$7)`, tenantID, userID, role, tokenHash, expires, by, personID)
	return err
}

// PendingInvitations (sys pool): creation time of the open (not accepted, not expired) invitation per user.
func PendingInvitations(ctx context.Context, q Q, tenantID uuid.UUID, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	out := map[uuid.UUID]time.Time{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT user_id, max(created_at) FROM invitations
		WHERE tenant_id=$1 AND user_id = ANY($2) AND accepted_at IS NULL AND expires_at > now() GROUP BY user_id`, tenantID, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

func GetInvitation(ctx context.Context, q Q, tokenHash string) (Invitation, error) {
	rows, _ := q.Query(ctx, invitationSelect+` WHERE i.token_hash=$1`, tokenHash)
	inv, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Invitation])
	return inv, notFound(err)
}

// ClaimInvitation marks the invitation as used; false if it was already used or has expired (single use, also
// under concurrent requests).
func ClaimInvitation(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE invitations SET accepted_at=now() WHERE id=$1 AND accepted_at IS NULL AND expires_at > now()`, id)
	return tag.RowsAffected() == 1, err
}

func ListInvitations(ctx context.Context, q Q, tenantID uuid.UUID) ([]Invitation, error) {
	rows, _ := q.Query(ctx, invitationSelect+` WHERE i.tenant_id=$1 ORDER BY i.created_at DESC LIMIT 50`, tenantID)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Invitation])
}

// ---- Directory overrides (admin opt-out before/after import) ----

func DirectoryOverrides(ctx context.Context, q Q, tenantID uuid.UUID) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT entra_oid, admin_opt_out FROM directory_overrides WHERE tenant_id=$1`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var oid string
		var opt bool
		if err := rows.Scan(&oid, &opt); err != nil {
			return nil, err
		}
		out[oid] = opt
	}
	return out, rows.Err()
}

func SetDirectoryOverride(ctx context.Context, q Q, tenantID uuid.UUID, oid string, adminOptOut bool) error {
	_, err := q.Exec(ctx, `INSERT INTO directory_overrides (tenant_id, entra_oid, admin_opt_out) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id, entra_oid) DO UPDATE SET admin_opt_out=$3`, tenantID, oid, adminOptOut)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE users SET admin_opt_out=$3 WHERE tenant_id=$1 AND entra_oid=$2`, tenantID, oid, adminOptOut)
	return err
}

// DirectoryUsersAsCandidates: demo directory (tenants without Entra) – all accounts incl. deactivated ones.
func DirectoryUsersAsCandidates(ctx context.Context, q Q, tenantID uuid.UUID) ([]DemoUser, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, coalesce(u.entra_oid, u.id::text) AS oid, u.email, coalesce(u.upn,'') AS upn,
		u.display_name, coalesce(u.given_name,'') AS given_name, coalesce(u.surname,'') AS surname,
		coalesce(d.name,'') AS department, coalesce(u.job_title,'') AS job_title, coalesce(u.location,'') AS location,
		u.groups, u.account_enabled, u.hire_date, u.role
		FROM users u LEFT JOIN departments d ON d.id=u.department_id WHERE u.tenant_id=$1 ORDER BY u.display_name`, tenantID)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[DemoUser])
}

type DemoUser struct {
	ID          uuid.UUID  `db:"id"`
	OID         string     `db:"oid"`
	Email       string     `db:"email"`
	UPN         string     `db:"upn"`
	DisplayName string     `db:"display_name"`
	GivenName   string     `db:"given_name"`
	Surname     string     `db:"surname"`
	Department  string     `db:"department"`
	JobTitle    string     `db:"job_title"`
	Location    string     `db:"location"`
	Groups      []string   `db:"groups"`
	Enabled     bool       `db:"account_enabled"`
	HireDate    *time.Time `db:"hire_date"`
	Role        string     `db:"role"`
}
