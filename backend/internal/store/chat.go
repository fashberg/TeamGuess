package store

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Chat (step 1: 1:1 conversations; schema ready for groups – migration 00075) ----
//
// Message texts arrive here already encrypted (api/chat.go, secret.Box); the store never sees plaintext.

const (
	ChatDirect = "direct"
	ChatGroup  = "group"

	// chat_members.role
	ChatMember    = "member"
	ChatModerator = "moderator"

	// chat_messages.kind
	ChatText   = "text"
	ChatSystem = "system"
)

// ChatUser: display data and chat eligibility of an account.
type ChatUser struct {
	ID       uuid.UUID
	Name     string
	PhotoKey *string
	// Active: enabled, not soft-deleted, not opted out (self or admin), role may play (players and staff; employees
	// not yet unlocked can't) and not an anonymous demo guest – only active accounts can be chat partners.
	Active bool
	Guest  bool
}

// chatUserCols: id, name, current photo (admin override, own photo, else the linked family person's photo – as in
// DuelPlayers) and the eligibility.
const chatUserCols = `u.id, u.display_name, coalesce(u.overrides->>'photoKey', u.photo_key, (SELECT fp.photo_key FROM family_persons fp
		WHERE fp.user_id = u.id AND fp.photo_key IS NOT NULL AND fp.deleted_at IS NULL LIMIT 1)),
	(u.account_enabled AND u.deleted_at IS NULL AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest
		AND u.role IN ('player', 'moderator', 'tenant_admin', 'super_admin')), u.guest`

func scanChatUsers(rows pgx.Rows, err error) ([]ChatUser, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatUser
	for rows.Next() {
		var u ChatUser
		if err := rows.Scan(&u.ID, &u.Name, &u.PhotoKey, &u.Active, &u.Guest); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ChatUsers loads the display data of the given accounts (unknown ids are missing from the map).
func ChatUsers(ctx context.Context, q Q, ids []uuid.UUID) (map[uuid.UUID]ChatUser, error) {
	out := map[uuid.UUID]ChatUser{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := scanChatUsers(q.Query(ctx, `SELECT `+chatUserCols+` FROM users u WHERE u.id = ANY($1)`, ids))
	for _, u := range list {
		out[u.ID] = u
	}
	return out, err
}

// ChatCandidates: active accounts of the tenant except userID whose name contains query (case-insensitive; "" =
// all), by name. onlyIDs != nil restricts the result to these accounts.
func ChatCandidates(ctx context.Context, q Q, userID uuid.UUID, query string, onlyIDs []uuid.UUID) ([]ChatUser, error) {
	sql := `SELECT ` + chatUserCols + ` FROM users u WHERE u.id <> $1 AND u.account_enabled AND u.deleted_at IS NULL
		AND NOT u.user_opt_out AND NOT u.admin_opt_out AND NOT u.guest AND u.role IN ('player', 'moderator', 'tenant_admin', 'super_admin')
		AND strpos(lower(u.display_name), lower($2)) > 0`
	args := []any{userID, query}
	if onlyIDs != nil {
		sql += ` AND u.id = ANY($3)`
		args = append(args, onlyIDs)
	}
	return scanChatUsers(q.Query(ctx, sql+` ORDER BY lower(u.display_name), u.id`, args...))
}

// ChatDuelOpponents: everyone userID played a finished 1:1 duel with (duel_results, plus finished duels whose summary
// row is missing) – company tenants open chats only between duel opponents.
func ChatDuelOpponents(ctx context.Context, q Q, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `SELECT CASE WHEN player_a=$1 THEN player_b ELSE player_a END FROM duel_results WHERE player_a=$1 OR player_b=$1
		UNION SELECT CASE WHEN player_a=$1 THEN player_b ELSE player_a END FROM duels WHERE (player_a=$1 OR player_b=$1) AND status='finished'`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ChatPlayedDuel: a and b finished a 1:1 duel together.
func ChatPlayedDuel(ctx context.Context, q Q, a, b uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM duel_results WHERE (player_a=$1 AND player_b=$2) OR (player_a=$2 AND player_b=$1))
		OR EXISTS (SELECT 1 FROM duels WHERE ((player_a=$1 AND player_b=$2) OR (player_a=$2 AND player_b=$1)) AND status='finished')`, a, b).Scan(&ok)
	return ok, err
}

// chatPair: the pair in the stored order (direct_a < direct_b, byte order like Postgres' uuid comparison).
func chatPair(a, b uuid.UUID) (uuid.UUID, uuid.UUID) {
	if bytes.Compare(a[:], b[:]) > 0 {
		return b, a
	}
	return a, b
}

// FindDirectChat: the 1:1 conversation of a and b (ErrNotFound if none).
func FindDirectChat(ctx context.Context, q Q, a, b uuid.UUID) (uuid.UUID, error) {
	lo, hi := chatPair(a, b)
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM chat_conversations WHERE kind='direct' AND direct_a=$1 AND direct_b=$2`, lo, hi).Scan(&id)
	return id, notFound(err)
}

// EnsureDirectChat returns the 1:1 conversation of a and b, creating it (with both memberships) if needed. Safe
// against concurrent calls: the unique pair index decides, the loser reads the winner's row.
func EnsureDirectChat(ctx context.Context, q Q, tenantID, a, b, createdBy uuid.UUID) (id uuid.UUID, created bool, err error) {
	if a == b {
		return uuid.Nil, false, errors.New("chat with oneself")
	}
	lo, hi := chatPair(a, b)
	err = q.QueryRow(ctx, `INSERT INTO chat_conversations (tenant_id, kind, direct_a, direct_b, created_by) VALUES ($1, 'direct', $2, $3, $4)
		ON CONFLICT (tenant_id, direct_a, direct_b) WHERE kind = 'direct' DO NOTHING RETURNING id`, tenantID, lo, hi, createdBy).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id, err = FindDirectChat(ctx, q, a, b)
		return id, false, err
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	if _, err := q.Exec(ctx, `INSERT INTO chat_members (conversation_id, tenant_id, user_id) VALUES ($1, $2, $3), ($1, $2, $4)
		ON CONFLICT DO NOTHING`, id, tenantID, lo, hi); err != nil {
		return uuid.Nil, false, err
	}
	return id, true, nil
}

// ChatConv: a conversation with its member ids (joined first). Role, VisibleFrom: the membership of the user the
// conversation was loaded for (ChatMembership, ChatListRow); PhotoKey: group picture.
type ChatConv struct {
	ID          uuid.UUID
	Kind        string
	Title       *string
	Members     []uuid.UUID
	PhotoKey    *string
	Role        string
	VisibleFrom *time.Time
}

// IsModerator: the loading user moderates the group.
func (c ChatConv) IsModerator() bool { return c.Role == ChatModerator }

// Others: the members except userID.
func (c ChatConv) Others(userID uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range c.Members {
		if m != userID {
			out = append(out, m)
		}
	}
	return out
}

// ChatMembership: the conversation if userID is a member – ErrNotFound otherwise (also for unknown ids, so
// non-members can't probe which conversations exist).
func ChatMembership(ctx context.Context, q Q, convID, userID uuid.UUID) (ChatConv, error) {
	var c ChatConv
	err := q.QueryRow(ctx, `SELECT c.id, c.kind, c.title, (SELECT array_agg(m.user_id ORDER BY m.joined_at, m.user_id) FROM chat_members m WHERE m.conversation_id = c.id),
			c.photo_key, me.role, me.visible_from
		FROM chat_conversations c JOIN chat_members me ON me.conversation_id = c.id AND me.user_id=$2 WHERE c.id=$1`,
		convID, userID).Scan(&c.ID, &c.Kind, &c.Title, &c.Members, &c.PhotoKey, &c.Role, &c.VisibleFrom)
	return c, notFound(err)
}

// ChatMessage: a stored message (text still encrypted).
type ChatMessage struct {
	ID             uuid.UUID
	ConversationID uuid.UUID
	SenderID       uuid.UUID
	BodyEnc        []byte
	EncVersion     int16
	ImageKey       *string
	CreatedAt      time.Time
	// Kind: ChatText or ChatSystem (group timeline event, System = the event JSON, no text)
	Kind   string
	System []byte
}

// ChatListRow: one conversation of the chat list from the perspective of a member.
type ChatListRow struct {
	ChatConv
	CreatedAt     time.Time
	LastMessageAt *time.Time
	Unread        int
	Last          *ChatMessage
	Receipts      ChatReceipts // of the other members (ticks of the caller's own messages)
}

// ChatReceipts: until when the other members (minimum over them) received / read a conversation – nil = not yet
// (or one of them not yet). Delivered includes read.
type ChatReceipts struct {
	Delivered *time.Time
	Read      *time.Time
}

// Status of a message sent at at: "read", "delivered" or "sent".
func (r ChatReceipts) Status(at time.Time) string {
	switch {
	case r.Read != nil && !at.After(*r.Read):
		return "read"
	case r.Delivered != nil && !at.After(*r.Delivered):
		return "delivered"
	}
	return "sent"
}

// chatReceiptCols: ChatReceipts of the members except $1 of conversation c (effective delivered = the later of
// delivered and read per member; any member without a mark → NULL). Groups: a member's marks count from joining on
// (greatest with joined_at) – messages sent before someone joined don't wait for them (see ChatMemberMark.Effective).
const chatReceiptCols = `(SELECT CASE WHEN bool_or(greatest(r.last_delivered_at, r.last_read_at, ` + chatJoinedMark + `) IS NULL) THEN NULL
			ELSE min(greatest(r.last_delivered_at, r.last_read_at, ` + chatJoinedMark + `)) END FROM chat_members r WHERE r.conversation_id = c.id AND r.user_id <> $1),
		(SELECT CASE WHEN bool_or(greatest(r.last_read_at, ` + chatJoinedMark + `) IS NULL) THEN NULL ELSE min(greatest(r.last_read_at, ` + chatJoinedMark + `)) END
			FROM chat_members r WHERE r.conversation_id = c.id AND r.user_id <> $1)`

// chatJoinedMark: the implicit receipt mark of a group member (joined_at; NULL for direct chats – greatest ignores it).
const chatJoinedMark = `CASE WHEN c.kind = 'group' THEN r.joined_at END`

// ChatReceiptsOf: the receipts of the members other than userID.
func ChatReceiptsOf(ctx context.Context, q Q, convID, userID uuid.UUID) (ChatReceipts, error) {
	var r ChatReceipts
	err := q.QueryRow(ctx, `SELECT `+chatReceiptCols+` FROM chat_conversations c WHERE c.id=$2`, userID, convID).Scan(&r.Delivered, &r.Read)
	return r, notFound(err)
}

// ChatMark: a member's receipt marks after a change (Delivered includes read).
type ChatMark struct {
	ConversationID uuid.UUID
	Delivered      *time.Time
	Read           *time.Time
}

// MarkChatDelivered moves userID's delivered mark to now in the given conversations – only where messages of
// others arrived after the current mark (so repeated calls are cheap no-ops); returns the advanced marks.
func MarkChatDelivered(ctx context.Context, q Q, userID uuid.UUID, convIDs []uuid.UUID) ([]ChatMark, error) {
	if len(convIDs) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `UPDATE chat_members m SET last_delivered_at = now()
		WHERE m.user_id = $1 AND m.conversation_id = ANY($2)
		  AND EXISTS (SELECT 1 FROM chat_messages x WHERE x.conversation_id = m.conversation_id AND x.sender_id <> $1 AND x.deleted_at IS NULL
			AND x.kind = 'text' AND x.created_at >= coalesce(m.visible_from, '-infinity'::timestamptz) AND x.created_at > coalesce(greatest(m.last_delivered_at, m.last_read_at), '-infinity'::timestamptz))
		RETURNING m.conversation_id, greatest(m.last_delivered_at, m.last_read_at), m.last_read_at`, userID, convIDs)
	return scanChatMarks(rows, err)
}

func scanChatMarks(rows pgx.Rows, err error) ([]ChatMark, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMark
	for rows.Next() {
		var m ChatMark
		if err := rows.Scan(&m.ConversationID, &m.Delivered, &m.Read); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// chatListSQL: the conversations of $1 (non-deleted messages only, from the member's visible_from on); unread =
// others' text messages after the read marker (groups: and after joining – a shared history doesn't count as unread).
const chatListSQL = `SELECT c.id, c.kind, c.title, (SELECT array_agg(x.user_id ORDER BY x.joined_at, x.user_id) FROM chat_members x WHERE x.conversation_id = c.id),
		c.photo_key, m.role, m.visible_from, c.created_at, c.last_message_at,
		(SELECT count(*) FROM chat_messages u WHERE u.conversation_id = c.id AND u.sender_id <> $1 AND u.deleted_at IS NULL AND u.kind = 'text'
			AND u.created_at >= coalesce(m.visible_from, '-infinity'::timestamptz) AND (c.kind = 'direct' OR u.created_at > m.joined_at)
			AND u.created_at > coalesce(m.last_read_at, '-infinity'::timestamptz)),
		l.id, l.sender_id, l.body_enc, l.enc_version, l.image_key, l.created_at, l.kind, l.system, ` + chatReceiptCols + `
	FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id
	LEFT JOIN LATERAL (SELECT * FROM chat_messages z WHERE z.conversation_id = c.id AND z.deleted_at IS NULL
		AND z.created_at >= coalesce(m.visible_from, '-infinity'::timestamptz)
		ORDER BY z.created_at DESC, z.id DESC LIMIT 1) l ON true
	WHERE m.user_id = $1`

func scanChatList(rows pgx.Rows, err error) ([]ChatListRow, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatListRow
	for rows.Next() {
		var r ChatListRow
		var lid, lsender *uuid.UUID
		var lbody []byte
		var lver *int16
		var limg *string
		var lat *time.Time
		var lkind *string
		var lsys []byte
		if err := rows.Scan(&r.ID, &r.Kind, &r.Title, &r.Members, &r.PhotoKey, &r.Role, &r.VisibleFrom, &r.CreatedAt, &r.LastMessageAt, &r.Unread,
			&lid, &lsender, &lbody, &lver, &limg, &lat, &lkind, &lsys, &r.Receipts.Delivered, &r.Receipts.Read); err != nil {
			return nil, err
		}
		if lid != nil {
			r.Last = &ChatMessage{ID: *lid, ConversationID: r.ID, SenderID: *lsender, BodyEnc: lbody, EncVersion: *lver, ImageKey: limg, CreatedAt: *lat,
				Kind: *lkind, System: lsys}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ChatList: userID's conversations that have at least one message, newest activity first.
func ChatList(ctx context.Context, q Q, userID uuid.UUID) ([]ChatListRow, error) {
	return scanChatList(q.Query(ctx, chatListSQL+` AND c.last_message_at IS NOT NULL ORDER BY c.last_message_at DESC, c.id`, userID))
}

// ChatListEntry: one conversation of userID (ErrNotFound if not a member).
func ChatListEntry(ctx context.Context, q Q, userID, convID uuid.UUID) (ChatListRow, error) {
	rows, err := scanChatList(q.Query(ctx, chatListSQL+` AND c.id = $2`, userID, convID))
	if err != nil {
		return ChatListRow{}, err
	}
	if len(rows) == 0 {
		return ChatListRow{}, ErrNotFound
	}
	return rows[0], nil
}

// InsertChatMessage stores a message, moves the conversation to the top of the list and marks it read for the sender.
func InsertChatMessage(ctx context.Context, q Q, tenantID, convID, senderID uuid.UUID, bodyEnc []byte, imageKey *string) (ChatMessage, error) {
	m := ChatMessage{ConversationID: convID, SenderID: senderID, BodyEnc: bodyEnc, EncVersion: 1, ImageKey: imageKey, Kind: ChatText}
	if err := q.QueryRow(ctx, `INSERT INTO chat_messages (tenant_id, conversation_id, sender_id, body_enc, enc_version, image_key)
		VALUES ($1, $2, $3, $4, 1, $5) RETURNING id, created_at`, tenantID, convID, senderID, bodyEnc, imageKey).Scan(&m.ID, &m.CreatedAt); err != nil {
		return m, err
	}
	if _, err := q.Exec(ctx, `UPDATE chat_conversations SET last_message_at = greatest(coalesce(last_message_at, $2), $2) WHERE id=$1`, convID, m.CreatedAt); err != nil {
		return m, err
	}
	_, err := q.Exec(ctx, `UPDATE chat_members SET last_read_at = greatest(coalesce(last_read_at, $3), $3) WHERE conversation_id=$1 AND user_id=$2`,
		convID, senderID, m.CreatedAt)
	return m, err
}

// ChatMessages: a page of a conversation – the newest limit messages before the message before (nil = the newest),
// oldest first; hasMore = older messages exist. visibleFrom (the reader's membership, nil = everything) hides older
// messages. ErrNotFound if before is not a visible message of the conversation.
func ChatMessages(ctx context.Context, q Q, convID uuid.UUID, visibleFrom *time.Time, before *uuid.UUID, limit int) ([]ChatMessage, bool, error) {
	sql := `SELECT id, conversation_id, sender_id, body_enc, enc_version, image_key, created_at, kind, system FROM chat_messages
		WHERE conversation_id=$1 AND deleted_at IS NULL AND created_at >= coalesce($3::timestamptz, '-infinity'::timestamptz)`
	args := []any{convID, limit + 1, visibleFrom}
	if before != nil {
		var at time.Time
		if err := q.QueryRow(ctx, `SELECT created_at FROM chat_messages WHERE id=$1 AND conversation_id=$2
			AND created_at >= coalesce($3::timestamptz, '-infinity'::timestamptz)`, *before, convID, visibleFrom).Scan(&at); err != nil {
			return nil, false, notFound(err)
		}
		sql += ` AND (created_at, id) < ($4, $5)`
		args = append(args, at, *before)
	}
	rows, err := q.Query(ctx, sql+` ORDER BY created_at DESC, id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.BodyEnc, &m.EncVersion, &m.ImageKey, &m.CreatedAt, &m.Kind, &m.System); err != nil {
			return nil, false, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, more, nil
}

// ChatImage: the image key and conversation of a message userID may see (member of its conversation, sent at or
// after the member's visible_from) – ErrNotFound otherwise or when the message has no image.
func ChatImage(ctx context.Context, q Q, messageID, userID uuid.UUID) (string, uuid.UUID, error) {
	var key *string
	var conv uuid.UUID
	err := q.QueryRow(ctx, `SELECT x.image_key, x.conversation_id FROM chat_messages x WHERE x.id=$1 AND x.deleted_at IS NULL
		AND EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = x.conversation_id AND m.user_id=$2
			AND x.created_at >= coalesce(m.visible_from, '-infinity'::timestamptz))`, messageID, userID).Scan(&key, &conv)
	if err != nil {
		return "", uuid.Nil, notFound(err)
	}
	if key == nil {
		return "", uuid.Nil, ErrNotFound
	}
	return *key, conv, nil
}

// MarkChatRead sets userID's read marker (and with it the delivered marker) of the conversation to now; returns the
// new marks, ErrNotFound if userID is not a member.
func MarkChatRead(ctx context.Context, q Q, convID, userID uuid.UUID) (ChatMark, error) {
	marks, err := scanChatMarks(q.Query(ctx, `UPDATE chat_members SET last_read_at = greatest(coalesce(last_read_at, now()), now()),
			last_delivered_at = greatest(coalesce(last_delivered_at, now()), now())
		WHERE conversation_id=$1 AND user_id=$2 RETURNING conversation_id, last_delivered_at, last_read_at`, convID, userID))
	if err != nil {
		return ChatMark{}, err
	}
	if len(marks) == 0 {
		return ChatMark{}, ErrNotFound
	}
	return marks[0], nil
}

// ReferencedChatImages: which of the keys are still attached to a message (also soft-deleted ones) or are a group
// picture – the uploads cleanup deletes the rest (never sent, the message/account is gone, the group was deleted).
func ReferencedChatImages(ctx context.Context, q Q, tenantID uuid.UUID, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT image_key FROM chat_messages WHERE tenant_id=$1 AND image_key = ANY($2)
		UNION SELECT photo_key FROM chat_conversations WHERE tenant_id=$1 AND photo_key = ANY($2)`, tenantID, keys)
	if err != nil {
		return nil, err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, k := range refs {
		out[k] = true
	}
	return out, err
}

// LastDuelBetween: when a and b last finished a 1:1 duel together (nil = never) – the chat window for minors.
func LastDuelBetween(ctx context.Context, q Q, a, b uuid.UUID) (*time.Time, error) {
	var at *time.Time
	err := q.QueryRow(ctx, `SELECT greatest(
		(SELECT max(finished_at) FROM duel_results WHERE (player_a=$1 AND player_b=$2) OR (player_a=$2 AND player_b=$1)),
		(SELECT max(finished_at) FROM duels WHERE ((player_a=$1 AND player_b=$2) OR (player_a=$2 AND player_b=$1)) AND status='finished'))`,
		a, b).Scan(&at)
	return at, err
}
