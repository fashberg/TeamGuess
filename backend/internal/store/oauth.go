package store

// OAuth 2.1 for the MCP server (internal/api/oauth.go): clients (platform-wide), authorization codes, grants and
// tokens (tenant-scoped, RLS). Codes and tokens are only ever stored as sha256 hashes. Token lookups run on the
// system pool (the tenant is only known from the token), everything a user sees runs inside the tenant.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type OAuthClient struct {
	ID           string    `db:"id"`
	Name         string    `db:"name"`
	RedirectURIs []string  `db:"redirect_uris"`
	CreatedAt    time.Time `db:"created_at"`
}

func CreateOAuthClient(ctx context.Context, q Q, c OAuthClient) error {
	_, err := q.Exec(ctx, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $2, $3)`, c.ID, c.Name, c.RedirectURIs)
	return err
}

func GetOAuthClient(ctx context.Context, q Q, id string) (OAuthClient, error) {
	rows, _ := q.Query(ctx, `SELECT id, name, redirect_uris, created_at FROM oauth_clients WHERE id=$1`, id)
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[OAuthClient])
	return c, notFound(err)
}

// PruneOAuth removes expired codes and tokens and clients that never got (or no longer have) a grant after
// 30 days (system pool).
func PruneOAuth(ctx context.Context, q Q) error {
	for _, sql := range []string{
		`DELETE FROM oauth_codes WHERE expires_at < now() - interval '1 day'`,
		`DELETE FROM oauth_tokens WHERE expires_at < now() - interval '1 day'`,
		`DELETE FROM oauth_clients c WHERE created_at < now() - interval '30 days'
			AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id=c.id)
			AND NOT EXISTS (SELECT 1 FROM oauth_codes o WHERE o.client_id=c.id)`,
	} {
		if _, err := q.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

type OAuthCode struct {
	CodeHash      string     `db:"code_hash"`
	TenantID      uuid.UUID  `db:"tenant_id"`
	UserID        uuid.UUID  `db:"user_id"`
	ClientID      string     `db:"client_id"`
	RedirectURI   string     `db:"redirect_uri"`
	CodeChallenge string     `db:"code_challenge"`
	Resource      string     `db:"resource"`
	Scope         string     `db:"scope"`
	ExpiresAt     time.Time  `db:"expires_at"`
	UsedAt        *time.Time `db:"used_at"`
	GrantID       *uuid.UUID `db:"grant_id"`
}

func InsertOAuthCode(ctx context.Context, q Q, c OAuthCode) error {
	_, err := q.Exec(ctx, `INSERT INTO oauth_codes (code_hash, tenant_id, user_id, client_id, redirect_uri, code_challenge, resource, scope, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, c.CodeHash, c.TenantID, c.UserID, c.ClientID, c.RedirectURI, c.CodeChallenge,
		c.Resource, c.Scope, c.ExpiresAt)
	return err
}

// LockOAuthCode reads a code for update (inside a transaction).
func LockOAuthCode(ctx context.Context, q Q, hash string) (OAuthCode, error) {
	rows, _ := q.Query(ctx, `SELECT code_hash, tenant_id, user_id, client_id, redirect_uri, code_challenge, resource, scope,
		expires_at, used_at, grant_id FROM oauth_codes WHERE code_hash=$1 FOR UPDATE`, hash)
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[OAuthCode])
	return c, notFound(err)
}

// MarkOAuthCodeUsed: the code was exchanged for the tokens of grant.
func MarkOAuthCodeUsed(ctx context.Context, q Q, hash string, grant uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE oauth_codes SET used_at=now(), grant_id=$2 WHERE code_hash=$1`, hash, grant)
	return err
}

type OAuthGrant struct {
	ID         uuid.UUID  `db:"id" json:"id"`
	TenantID   uuid.UUID  `db:"tenant_id" json:"-"`
	UserID     uuid.UUID  `db:"user_id" json:"-"`
	ClientID   string     `db:"client_id" json:"-"`
	ClientName string     `db:"client_name" json:"clientName"`
	Resource   string     `db:"resource" json:"-"`
	Scope      string     `db:"scope" json:"scope"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	LastUsedAt *time.Time `db:"last_used_at" json:"lastUsedAt"`
}

// CreateOAuthGrant stores a new grant; older grants of the same user for the same client are replaced (a client
// that re-authorizes doesn't pile up entries in the settings list).
func CreateOAuthGrant(ctx context.Context, q Q, g OAuthGrant) error {
	if _, err := q.Exec(ctx, `DELETE FROM oauth_grants WHERE user_id=$1 AND client_id=$2`, g.UserID, g.ClientID); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO oauth_grants (id, tenant_id, user_id, client_id, resource, scope) VALUES ($1,$2,$3,$4,$5,$6)`,
		g.ID, g.TenantID, g.UserID, g.ClientID, g.Resource, g.Scope)
	return err
}

// DeleteOAuthGrant removes a grant with all its tokens.
func DeleteOAuthGrant(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM oauth_grants WHERE id=$1`, id)
	return err
}

// DeleteUserOAuthGrant: a user revokes one of their own connections (ErrNotFound if it isn't theirs).
func DeleteUserOAuthGrant(ctx context.Context, q Q, userID, id uuid.UUID) (OAuthGrant, error) {
	rows, _ := q.Query(ctx, `DELETE FROM oauth_grants g USING oauth_clients c WHERE g.id=$1 AND g.user_id=$2 AND c.id=g.client_id
		RETURNING g.id, g.tenant_id, g.user_id, g.client_id, c.name AS client_name, g.resource, g.scope, g.created_at, g.last_used_at`, id, userID)
	g, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[OAuthGrant])
	return g, notFound(err)
}

// ListOAuthGrants: the user's connected AI assistants, newest first.
func ListOAuthGrants(ctx context.Context, q Q, userID uuid.UUID) ([]OAuthGrant, error) {
	rows, _ := q.Query(ctx, `SELECT g.id, g.tenant_id, g.user_id, g.client_id, c.name AS client_name, g.resource, g.scope,
		g.created_at, g.last_used_at FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id
		WHERE g.user_id=$1 ORDER BY g.created_at DESC`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[OAuthGrant])
}

func TouchOAuthGrant(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE oauth_grants SET last_used_at=now() WHERE id=$1`, id)
	return err
}

const (
	OAuthAccess  = "access"
	OAuthRefresh = "refresh"
)

// OAuthToken: a token row joined with its grant.
type OAuthToken struct {
	TokenHash string     `db:"token_hash"`
	GrantID   uuid.UUID  `db:"grant_id"`
	TenantID  uuid.UUID  `db:"tenant_id"`
	UserID    uuid.UUID  `db:"user_id"`
	ClientID  string     `db:"client_id"`
	Resource  string     `db:"resource"`
	Scope     string     `db:"scope"`
	Kind      string     `db:"kind"`
	ExpiresAt time.Time  `db:"expires_at"`
	RotatedAt *time.Time `db:"rotated_at"`
}

func InsertOAuthToken(ctx context.Context, q Q, grant, tenant uuid.UUID, hash, kind string, expires time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO oauth_tokens (token_hash, grant_id, tenant_id, kind, expires_at) VALUES ($1,$2,$3,$4,$5)`,
		hash, grant, tenant, kind, expires)
	return err
}

// GetOAuthToken looks a token up by hash (ErrNotFound if unknown; expiry and rotation are checked by the caller).
func GetOAuthToken(ctx context.Context, q Q, hash string) (OAuthToken, error) {
	rows, _ := q.Query(ctx, `SELECT t.token_hash, t.grant_id, t.tenant_id, g.user_id, g.client_id, g.resource, g.scope, t.kind,
		t.expires_at, t.rotated_at FROM oauth_tokens t JOIN oauth_grants g ON g.id=t.grant_id WHERE t.token_hash=$1`, hash)
	t, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[OAuthToken])
	return t, notFound(err)
}

// RotateOAuthToken marks a refresh token as used; false if it was rotated already (concurrent or replayed use).
func RotateOAuthToken(ctx context.Context, q Q, hash string) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE oauth_tokens SET rotated_at=now() WHERE token_hash=$1 AND rotated_at IS NULL`, hash)
	return tag.RowsAffected() == 1, err
}

// DeleteOAuthToken removes a single token (revocation of an access token).
func DeleteOAuthToken(ctx context.Context, q Q, hash string) error {
	_, err := q.Exec(ctx, `DELETE FROM oauth_tokens WHERE token_hash=$1`, hash)
	return err
}
