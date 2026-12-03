package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Chat notifications: Web Push subscriptions and the daily chat email (migration 00082) ----
//
// Nothing here ever touches message contents: push payloads and the daily email only use sender names, counts and
// conversation ids.

// PushSubscription: one subscribed browser/app installation of an account.
type PushSubscription struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"-"`
	Endpoint   string     `json:"-"`
	P256dh     string     `json:"-"`
	Auth       string     `json:"-"`
	Label      string     `json:"label"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

const pushCols = `id, user_id, endpoint, p256dh, auth, label, created_at, last_used_at`

func scanPushSubs(rows pgx.Rows, err error) ([]PushSubscription, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertPushSubscription stores (or refreshes) a device subscription of userID. Re-subscribing the same endpoint
// updates the keys, the label and the session that owns it.
func UpsertPushSubscription(ctx context.Context, q Q, tenantID, userID uuid.UUID, endpoint, p256dh, auth, label, sessionRef string) (uuid.UUID, error) {
	var ref *string
	if sessionRef != "" {
		ref = &sessionRef
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO push_subscriptions (tenant_id, user_id, endpoint, p256dh, auth, label, session_ref)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id, endpoint) DO UPDATE SET p256dh=EXCLUDED.p256dh, auth=EXCLUDED.auth, label=EXCLUDED.label,
			session_ref=EXCLUDED.session_ref
		RETURNING id`, tenantID, userID, endpoint, p256dh, auth, label, ref).Scan(&id)
	return id, err
}

// PushSubscriptionsOf: the devices of userID, newest first.
func PushSubscriptionsOf(ctx context.Context, q Q, userID uuid.UUID) ([]PushSubscription, error) {
	return scanPushSubs(q.Query(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE user_id=$1 ORDER BY created_at DESC, id`, userID))
}

// DeletePushEndpoint removes userID's subscription of one endpoint (this device); returns the rows deleted.
func DeletePushEndpoint(ctx context.Context, q Q, userID uuid.UUID, endpoint string) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id=$1 AND endpoint=$2`, userID, endpoint)
	return tag.RowsAffected(), err
}

// DeletePushSubscription removes one of userID's devices by id (ErrNotFound if it isn't theirs).
func DeletePushSubscription(ctx context.Context, q Q, userID, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id=$1 AND id=$2`, userID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeletePushBySession removes the subscriptions registered by a session (logout of that device).
func DeletePushBySession(ctx context.Context, q Q, sessionRef string) (int64, error) {
	if sessionRef == "" {
		return 0, nil
	}
	tag, err := q.Exec(ctx, `DELETE FROM push_subscriptions WHERE session_ref=$1`, sessionRef)
	return tag.RowsAffected(), err
}

// DropPushSubscription removes a subscription the push service reported as gone (404/410).
func DropPushSubscription(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM push_subscriptions WHERE id=$1`, id)
	return err
}

// TouchPushSubscriptions records a successful delivery.
func TouchPushSubscriptions(ctx context.Context, q Q, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `UPDATE push_subscriptions SET last_used_at=now() WHERE id = ANY($1)`, ids)
	return err
}

// PushTarget: a device to notify about a chat message, with the recipient's language setting.
type PushTarget struct {
	PushSubscription
	Locale string // auto | de | en
}

// ChatPushTargets: the devices of those recipients that are members of the conversation and want chat pushes –
// active accounts (enabled, not deleted, no demo guest), user_settings.chat_push on (default), the conversation not
// muted. The sender is never a target.
func ChatPushTargets(ctx context.Context, q Q, convID, senderID uuid.UUID, recipients []uuid.UUID) ([]PushTarget, error) {
	if len(recipients) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `SELECT p.id, p.user_id, p.endpoint, p.p256dh, p.auth, p.label, p.created_at, p.last_used_at,
			coalesce(s.locale, 'auto')
		FROM push_subscriptions p
		JOIN users u ON u.id = p.user_id
		JOIN chat_members m ON m.conversation_id = $1 AND m.user_id = p.user_id
		LEFT JOIN user_settings s ON s.user_id = p.user_id
		WHERE p.user_id = ANY($2) AND p.user_id <> $3
		  AND u.account_enabled AND u.deleted_at IS NULL AND NOT u.guest
		  AND coalesce(s.chat_push, true) AND NOT m.muted
		ORDER BY p.user_id, p.created_at`, convID, recipients, senderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushTarget
	for rows.Next() {
		var t PushTarget
		if err := rows.Scan(&t.ID, &t.UserID, &t.Endpoint, &t.P256dh, &t.Auth, &t.Label, &t.CreatedAt, &t.LastUsedAt, &t.Locale); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ChatConvLabel: kind and title of a conversation (group chats show their title in the notification).
func ChatConvLabel(ctx context.Context, q Q, convID uuid.UUID) (kind string, title *string, err error) {
	err = q.QueryRow(ctx, `SELECT kind, title FROM chat_conversations WHERE id=$1`, convID).Scan(&kind, &title)
	return kind, title, notFound(err)
}

// ---- Daily chat email ----

// ChatMailUnread: unread messages of one sender in one conversation for a digest candidate.
type ChatMailUnread struct {
	ConversationID uuid.UUID
	SenderID       uuid.UUID
	Count          int
	Latest         time.Time
}

// ChatMailCandidate: a user who gets the daily chat email (before the minor filter of the caller).
type ChatMailCandidate struct {
	UserID uuid.UUID
	Email  string
	Locale string // auto | de | en
	Unread []ChatMailUnread
}

// ChatMailCandidates: users of the current tenant with unread chat messages that arrived at or before cutoff
// (≈ 1 hour ago) and after the last digest's coverage, who did not get a digest since dayStart (the start of the
// tenant's local day) – enabled, not deleted, not opted out, no demo guest, user_settings.chat_mail on (default),
// only unmuted conversations, only other members' text messages (no group system events) the member may see
// (chat_members.visible_from), sent after they joined (a shared history isn't unread). Email addresses are filtered by the caller (HasMailbox).
func ChatMailCandidates(ctx context.Context, q Q, cutoff, dayStart time.Time) ([]ChatMailCandidate, error) {
	rows, err := q.Query(ctx, `SELECT u.id, u.email, coalesce(s.locale, 'auto'), x.conversation_id, x.sender_id, count(*), max(x.created_at)
		FROM chat_members m
		JOIN users u ON u.id = m.user_id
		LEFT JOIN user_settings s ON s.user_id = u.id
		LEFT JOIN chat_mail_digests d ON d.user_id = u.id
		JOIN chat_messages x ON x.conversation_id = m.conversation_id AND x.sender_id <> m.user_id AND x.deleted_at IS NULL
			AND x.kind = 'text'
			AND x.created_at > coalesce(m.last_read_at, '-infinity'::timestamptz)
			AND x.created_at >= coalesce(m.visible_from, '-infinity'::timestamptz)
			AND x.created_at >= m.joined_at -- a history shared with a new group member never counts as unread
			AND x.created_at > coalesce(d.covered_until, '-infinity'::timestamptz)
			AND x.created_at <= $1
		WHERE u.account_enabled AND u.deleted_at IS NULL AND NOT u.guest AND NOT u.user_opt_out
		  AND coalesce(s.chat_mail, true) AND NOT m.muted
		  AND (d.sent_at IS NULL OR d.sent_at < $2)
		GROUP BY u.id, u.email, s.locale, x.conversation_id, x.sender_id
		ORDER BY u.id, max(x.created_at) DESC`, cutoff, dayStart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMailCandidate
	for rows.Next() {
		var uid, conv, sender uuid.UUID
		var email, locale string
		var n int
		var latest time.Time
		if err := rows.Scan(&uid, &email, &locale, &conv, &sender, &n, &latest); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].UserID != uid {
			out = append(out, ChatMailCandidate{UserID: uid, Email: email, Locale: locale})
		}
		c := &out[len(out)-1]
		c.Unread = append(c.Unread, ChatMailUnread{ConversationID: conv, SenderID: sender, Count: n, Latest: latest})
	}
	return out, rows.Err()
}

// ChatMembersOf: the member ids per conversation.
func ChatMembersOf(ctx context.Context, q Q, convIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	if len(convIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT conversation_id, user_id FROM chat_members WHERE conversation_id = ANY($1)`, convIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c, u uuid.UUID
		if err := rows.Scan(&c, &u); err != nil {
			return nil, err
		}
		out[c] = append(out[c], u)
	}
	return out, rows.Err()
}

// MarkChatMailSent records a digest: messages up to coveredUntil are never mailed about again.
func MarkChatMailSent(ctx context.Context, q Q, tenantID, userID uuid.UUID, sentAt, coveredUntil time.Time) error {
	_, err := q.Exec(ctx, `INSERT INTO chat_mail_digests (user_id, tenant_id, sent_at, covered_until) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET sent_at=EXCLUDED.sent_at, covered_until=greatest(chat_mail_digests.covered_until, EXCLUDED.covered_until)`,
		userID, tenantID, sentAt, coveredUntil)
	return err
}

// ---- VAPID key pair (platform_settings "webpush") ----

// InsertPlatformSettingIfAbsent stores value unless the key exists; returns the stored value either way (the first
// writer wins when several instances race).
func InsertPlatformSettingIfAbsent(ctx context.Context, q Q, key string, value json.RawMessage) (json.RawMessage, error) {
	if _, err := q.Exec(ctx, `INSERT INTO platform_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`, key, value); err != nil {
		return nil, err
	}
	raw, err := GetPlatformSetting(ctx, q, key)
	if errors.Is(err, ErrNotFound) {
		return nil, errors.New("platform setting vanished")
	}
	return raw, err
}
