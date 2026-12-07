package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LobbyLink: the tenant's lobby screen link (lobby_links). Only the SHA-256 hash of the authcode is stored.
type LobbyLink struct {
	CreatedAt  time.Time  `json:"createdAt"`
	CreatedBy  *uuid.UUID `json:"-"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// GetLobbyLink: the current tenant's lobby link (RLS); ErrNotFound if there is none.
func GetLobbyLink(ctx context.Context, q Q) (LobbyLink, error) {
	var l LobbyLink
	err := q.QueryRow(ctx, `SELECT created_at, created_by, last_used_at FROM lobby_links`).Scan(&l.CreatedAt, &l.CreatedBy, &l.LastUsedAt)
	if err == pgx.ErrNoRows {
		return l, ErrNotFound
	}
	return l, err
}

// SetLobbyLink creates or rotates the tenant's lobby link (the old hash stops working).
func SetLobbyLink(ctx context.Context, q Q, tenantID uuid.UUID, codeHash string, by uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO lobby_links (tenant_id, code_hash, created_by) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id) DO UPDATE SET code_hash=EXCLUDED.code_hash, created_by=EXCLUDED.created_by, created_at=now(), last_used_at=NULL`,
		tenantID, codeHash, by)
	return err
}

// DeleteLobbyLink revokes the tenant's lobby link; false if there was none.
func DeleteLobbyLink(ctx context.Context, q Q) (bool, error) {
	tag, err := q.Exec(ctx, `DELETE FROM lobby_links`)
	return tag.RowsAffected() > 0, err
}

// UseLobbyLink: codeHash is the current tenant's lobby link (RLS) → last_used_at is refreshed (at most once a
// minute, the screen polls every few minutes). False for unknown/rotated/revoked codes.
func UseLobbyLink(ctx context.Context, q Q, codeHash string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM lobby_links WHERE code_hash=$1)`, codeHash).Scan(&ok)
	if err != nil || !ok {
		return false, err
	}
	_, err = q.Exec(ctx, `UPDATE lobby_links SET last_used_at=now()
		WHERE code_hash=$1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, codeHash)
	return true, err
}

// LobbyPlayer: a candidate for the lobby quiz's "from the perspective of" questions.
type LobbyPlayer struct {
	ID       uuid.UUID
	Name     string
	PhotoKey *string
	Level    int
}

// LobbyPlayers: players who may be shown on the lobby screen as the quiz perspective – active accounts that have
// played, not opted out, not hidden from the leaderboards, no guests; most recently active first.
func LobbyPlayers(ctx context.Context, q Q, limit int) ([]LobbyPlayer, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.display_name, u.photo_key, coalesce(s.level, 1)
		FROM users u JOIN player_stats s ON s.user_id = u.id
		WHERE u.account_enabled AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.leaderboard_hidden AND NOT u.guest
		  AND u.deleted_at IS NULL AND s.answered > 0
		ORDER BY s.last_played_date DESC NULLS LAST, s.answered DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LobbyPlayer
	for rows.Next() {
		var p LobbyPlayer
		if err := rows.Scan(&p.ID, &p.Name, &p.PhotoKey, &p.Level); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LeaderboardHiddenUsers: accounts hidden from the leaderboards (users.leaderboard_hidden). The lobby screen keeps
// them out of its quiz too (the normal game still asks about them).
func LeaderboardHiddenUsers(ctx context.Context, q Q) (map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `SELECT id FROM users WHERE leaderboard_hidden`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetLobbyEmbedOrigin stores the origin allowed to embed the tenant's lobby screen ("" removes it).
func SetLobbyEmbedOrigin(ctx context.Context, q Q, tenantID uuid.UUID, origin string) error {
	if origin == "" {
		_, err := q.Exec(ctx, `UPDATE tenants SET settings = settings - 'lobbyEmbedOrigin' WHERE id=$1`, tenantID)
		return err
	}
	_, err := q.Exec(ctx, `UPDATE tenants SET settings = jsonb_set(settings, '{lobbyEmbedOrigin}', to_jsonb($2::text)) WHERE id=$1`, tenantID, origin)
	return err
}
