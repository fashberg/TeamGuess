package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Passkey: a WebAuthn credential of an account (migration 00067). Only the public key is stored.
type Passkey struct {
	ID             uuid.UUID  `db:"id" json:"id"`
	TenantID       uuid.UUID  `db:"tenant_id" json:"-"`
	UserID         uuid.UUID  `db:"user_id" json:"-"`
	CredentialID   []byte     `db:"credential_id" json:"-"`
	PublicKey      []byte     `db:"public_key" json:"-"`
	SignCount      int64      `db:"sign_count" json:"-"`
	AAGUID         []byte     `db:"aaguid" json:"-"`
	Transports     []string   `db:"transports" json:"-"`
	BackupEligible bool       `db:"backup_eligible" json:"-"`
	BackupState    bool       `db:"backup_state" json:"-"`
	Name           string     `db:"name" json:"name"`
	CreatedAt      time.Time  `db:"created_at" json:"createdAt"`
	LastUsedAt     *time.Time `db:"last_used_at" json:"lastUsedAt"`
}

// MaxPasskeysPerUser: upper bound of passkeys per account.
const MaxPasskeysPerUser = 20

// ErrPasskeyExists: the credential id is already registered.
var ErrPasskeyExists = errors.New("passkey exists")

const passkeyCols = `id, tenant_id, user_id, credential_id, public_key, sign_count, aaguid, transports, backup_eligible,
	backup_state, name, created_at, last_used_at`

// ListPasskeys: the account's passkeys, oldest first (tenant transaction).
func ListPasskeys(ctx context.Context, q Q, userID uuid.UUID) ([]Passkey, error) {
	rows, _ := q.Query(ctx, `SELECT `+passkeyCols+` FROM user_passkeys WHERE user_id=$1 ORDER BY created_at, id`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Passkey])
}

// CreatePasskey stores a new passkey (tenant transaction); ErrPasskeyExists for a known credential id.
func CreatePasskey(ctx context.Context, q Q, p Passkey) (Passkey, error) {
	rows, _ := q.Query(ctx, `INSERT INTO user_passkeys (tenant_id, user_id, credential_id, public_key, sign_count, aaguid,
		transports, backup_eligible, backup_state, name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+passkeyCols,
		p.TenantID, p.UserID, p.CredentialID, p.PublicKey, p.SignCount, p.AAGUID, nonNilStrings(p.Transports),
		p.BackupEligible, p.BackupState, p.Name)
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Passkey])
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return out, ErrPasskeyExists
	}
	return out, err
}

// RenamePasskey / DeletePasskey: only the account's own passkeys (false = not found).
func RenamePasskey(ctx context.Context, q Q, userID, id uuid.UUID, name string) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE user_passkeys SET name=$3 WHERE id=$1 AND user_id=$2`, id, userID, name)
	return tag.RowsAffected() > 0, err
}

func DeletePasskey(ctx context.Context, q Q, userID, id uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `DELETE FROM user_passkeys WHERE id=$1 AND user_id=$2`, id, userID)
	return tag.RowsAffected() > 0, err
}

// PasskeyByCredentialID: login lookup across tenants (sys pool).
func PasskeyByCredentialID(ctx context.Context, q Q, credentialID []byte) (Passkey, error) {
	rows, _ := q.Query(ctx, `SELECT `+passkeyCols+` FROM user_passkeys WHERE credential_id=$1`, credentialID)
	p, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Passkey])
	return p, notFound(err)
}

// TouchPasskey records a successful login (sys pool).
func TouchPasskey(ctx context.Context, q Q, id uuid.UUID, signCount int64, backupState bool) error {
	_, err := q.Exec(ctx, `UPDATE user_passkeys SET sign_count=$2, backup_state=$3, last_used_at=now() WHERE id=$1`,
		id, signCount, backupState)
	return err
}

// DeletePasskeys removes all passkeys of an account (login reset; sys pool).
func DeletePasskeys(ctx context.Context, q Q, userID uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM user_passkeys WHERE user_id=$1`, userID)
	return err
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ---- verified email (super admin elevation) ----

// MarkEmailVerified records that a login proved control of addr – only if it is the account's current email
// (sys pool).
func MarkEmailVerified(ctx context.Context, q Q, userID uuid.UUID, addr string) error {
	addr = strings.ToLower(strings.TrimSpace(addr))
	if addr == "" {
		return nil
	}
	_, err := q.Exec(ctx, `UPDATE users SET email_verified=$2 WHERE id=$1 AND lower(email)=$2
		AND email_verified IS DISTINCT FROM $2`, userID, addr)
	return err
}

// VerifiedEmail: the account's current email (lower case) if a login proved it, else "" (sys pool).
func VerifiedEmail(ctx context.Context, q Q, userID uuid.UUID) (string, error) {
	var v string
	err := q.QueryRow(ctx, `SELECT CASE WHEN email_verified = lower(email) THEN email_verified ELSE '' END
		FROM users WHERE id=$1`, userID).Scan(&v)
	return v, notFound(err)
}

// SuperAdminEmailExists: an enabled, not deleted super admin account with this email exists (any tenant, Sys).
func SuperAdminEmailExists(ctx context.Context, q Q, email string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role='super_admin' AND lower(email)=lower($1)
		AND account_enabled AND deleted_at IS NULL)`, email).Scan(&ok)
	return ok, err
}

// CountPasskeys (sys pool): number of passkeys of an account.
func CountPasskeys(ctx context.Context, q Q, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM user_passkeys WHERE user_id=$1`, userID).Scan(&n)
	return n, err
}
