package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Group chats (step 2 of the chat, family edition; migration 00083, api/chat_groups.go) ----
//
// A group is a chat_conversations row of kind 'group' with a title, an optional picture (photo_key) and members with
// a role (1–4 moderators, enforced by the API) and a visible_from cut-off for the history. Timeline events are
// system messages (kind 'system', the event JSON in system, no encrypted body) – they only reference user ids.

// System message types (chat_messages.system → type).
const (
	ChatEvCreated       = "created"        // actor created the group (title)
	ChatEvAdded         = "added"          // actor added users
	ChatEvRemoved       = "removed"        // actor removed users
	ChatEvLeft          = "left"           // actor left the group
	ChatEvRenamed       = "renamed"        // actor renamed the group (title = the new name)
	ChatEvPhoto         = "photo"          // actor changed the group picture
	ChatEvPhotoRemoved  = "photo_removed"  // actor removed the group picture
	ChatEvModerator     = "moderator"      // actor made users moderators
	ChatEvModeratorOff  = "moderator_off"  // actor took the moderator role from users
	ChatEvModeratorAuto = "moderator_auto" // the last moderator left → users (the longest member) became moderator
)

// ChatSystemEvent: the JSON of a system message.
type ChatSystemEvent struct {
	Type  string      `json:"type"`
	Users []uuid.UUID `json:"users,omitempty"`
	Title string      `json:"title,omitempty"`
}

// ParseChatSystem decodes a system message's event (ok=false for malformed JSON).
func ParseChatSystem(raw []byte) (ChatSystemEvent, bool) {
	var ev ChatSystemEvent
	if len(raw) == 0 || json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
		return ev, false
	}
	return ev, true
}

// CreateChatGroup creates a group with creator as its first moderator and members as members (whole history visible
// – there is none yet). Duplicates and the creator inside members are ignored.
func CreateChatGroup(ctx context.Context, q Q, tenantID, creator uuid.UUID, title string, members []uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	if err := q.QueryRow(ctx, `INSERT INTO chat_conversations (tenant_id, kind, title, created_by) VALUES ($1, 'group', $2, $3) RETURNING id`,
		tenantID, title, creator).Scan(&id); err != nil {
		return uuid.Nil, err
	}
	if _, err := q.Exec(ctx, `INSERT INTO chat_members (conversation_id, tenant_id, user_id, role) VALUES ($1, $2, $3, 'moderator')`,
		id, tenantID, creator); err != nil {
		return uuid.Nil, err
	}
	if _, err := AddChatMembers(ctx, q, tenantID, id, members, nil); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// AddChatMembers adds users as members (role member) who see the history from visibleFrom on (nil = everything);
// existing members stay untouched. Returns the users actually added.
func AddChatMembers(ctx context.Context, q Q, tenantID, convID uuid.UUID, users []uuid.UUID, visibleFrom *time.Time) ([]uuid.UUID, error) {
	if len(users) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `INSERT INTO chat_members (conversation_id, tenant_id, user_id, role, visible_from)
		SELECT $1, $2, u, 'member', $4 FROM unnest($3::uuid[]) u ON CONFLICT DO NOTHING RETURNING user_id`, convID, tenantID, users, visibleFrom)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// ChatGroupMember: a member of a group with role and joining time.
type ChatGroupMember struct {
	UserID   uuid.UUID
	Role     string
	JoinedAt time.Time
}

// ChatGroupMembers: the members of a conversation, moderators first, then by joining time.
func ChatGroupMembers(ctx context.Context, q Q, convID uuid.UUID) ([]ChatGroupMember, error) {
	rows, err := q.Query(ctx, `SELECT user_id, role, joined_at FROM chat_members WHERE conversation_id=$1
		ORDER BY role = 'moderator' DESC, joined_at, user_id`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatGroupMember
	for rows.Next() {
		var m ChatGroupMember
		if err := rows.Scan(&m.UserID, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RemoveChatMember deletes a membership (removed = it existed).
func RemoveChatMember(ctx context.Context, q Q, convID, userID uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `DELETE FROM chat_members WHERE conversation_id=$1 AND user_id=$2`, convID, userID)
	return tag.RowsAffected() > 0, err
}

// SetChatRole sets a member's role (ErrNotFound if not a member).
func SetChatRole(ctx context.Context, q Q, convID, userID uuid.UUID, role string) error {
	tag, err := q.Exec(ctx, `UPDATE chat_members SET role=$3 WHERE conversation_id=$1 AND user_id=$2`, convID, userID, role)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// EnsureChatModerator: a group without a moderator (the last one left, was removed with their account …) gets its
// longest member as moderator. Returns the promoted user (nil = nothing to do, or the group is empty).
func EnsureChatModerator(ctx context.Context, q Q, convID uuid.UUID) (*uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `UPDATE chat_members SET role='moderator' WHERE conversation_id=$1 AND user_id = (
			SELECT user_id FROM chat_members WHERE conversation_id=$1 ORDER BY joined_at, user_id LIMIT 1)
		AND NOT EXISTS (SELECT 1 FROM chat_members WHERE conversation_id=$1 AND role='moderator')
		AND EXISTS (SELECT 1 FROM chat_conversations WHERE id=$1 AND kind='group') RETURNING user_id`, convID).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// DeleteChatConversation deletes a conversation with its members and messages; returns its picture key (the caller
// deletes the file; message photos are left to the uploads cleanup).
func DeleteChatConversation(ctx context.Context, q Q, convID uuid.UUID) (*string, error) {
	var photo *string
	err := q.QueryRow(ctx, `DELETE FROM chat_conversations WHERE id=$1 RETURNING photo_key`, convID).Scan(&photo)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return photo, err
}

// SetChatGroupTitle renames a group.
func SetChatGroupTitle(ctx context.Context, q Q, convID uuid.UUID, title string) error {
	_, err := q.Exec(ctx, `UPDATE chat_conversations SET title=$2 WHERE id=$1 AND kind='group'`, convID, title)
	return err
}

// SetChatGroupPhoto sets (nil: removes) a group's picture; returns the previous key (the caller deletes the file).
func SetChatGroupPhoto(ctx context.Context, q Q, convID uuid.UUID, key *string) (*string, error) {
	var old *string
	if err := q.QueryRow(ctx, `SELECT photo_key FROM chat_conversations WHERE id=$1 AND kind='group' FOR UPDATE`, convID).Scan(&old); err != nil {
		return nil, notFound(err)
	}
	_, err := q.Exec(ctx, `UPDATE chat_conversations SET photo_key=$2 WHERE id=$1`, convID, key)
	return old, err
}

// InsertChatSystem stores a group timeline event (sent "by" actor, no text) and moves the group to the top of the list.
func InsertChatSystem(ctx context.Context, q Q, tenantID, convID, actor uuid.UUID, ev ChatSystemEvent) (ChatMessage, error) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return ChatMessage{}, err
	}
	m := ChatMessage{ConversationID: convID, SenderID: actor, EncVersion: 1, Kind: ChatSystem, System: raw}
	// clock_timestamp: several events of one transaction keep their order (and come after members joined at now())
	if err := q.QueryRow(ctx, `INSERT INTO chat_messages (tenant_id, conversation_id, sender_id, kind, system, created_at)
		VALUES ($1, $2, $3, 'system', $4, clock_timestamp()) RETURNING id, created_at`, tenantID, convID, actor, raw).Scan(&m.ID, &m.CreatedAt); err != nil {
		return m, err
	}
	_, err = q.Exec(ctx, `UPDATE chat_conversations SET last_message_at = greatest(coalesce(last_message_at, $2), $2) WHERE id=$1`, convID, m.CreatedAt)
	return m, err
}

// ChatHasMessages: the conversation has (non-deleted) messages written by members – system events don't count.
func ChatHasMessages(ctx context.Context, q Q, convID uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM chat_messages WHERE conversation_id=$1 AND kind='text' AND deleted_at IS NULL)`, convID).Scan(&ok)
	return ok, err
}

// ChatMemberMark: one group member's receipt marks.
type ChatMemberMark struct {
	UserID    uuid.UUID
	JoinedAt  time.Time
	Delivered *time.Time
	Read      *time.Time
}

// Effective: the member's marks counting from joining on (see chatReceiptCols) – delivered includes read.
func (m ChatMemberMark) Effective() (delivered, read time.Time) {
	read = m.JoinedAt
	if m.Read != nil && m.Read.After(read) {
		read = *m.Read
	}
	delivered = read
	if m.Delivered != nil && m.Delivered.After(delivered) {
		delivered = *m.Delivered
	}
	return delivered, read
}

// GroupReceipts: the receipts of all members except userID (the minimum of their effective marks), like
// ChatReceiptsOf for a group. Nil times when userID is the only member.
func GroupReceipts(marks []ChatMemberMark, userID uuid.UUID) ChatReceipts {
	var r ChatReceipts
	for _, m := range marks {
		if m.UserID == userID {
			continue
		}
		d, rd := m.Effective()
		if r.Delivered == nil || d.Before(*r.Delivered) {
			r.Delivered = &d
		}
		if r.Read == nil || rd.Before(*r.Read) {
			r.Read = &rd
		}
	}
	return r
}

// ChatGroupMarks: the members' receipt marks of those conversations that are groups (direct ones are missing).
func ChatGroupMarks(ctx context.Context, q Q, convIDs []uuid.UUID) (map[uuid.UUID][]ChatMemberMark, error) {
	out := map[uuid.UUID][]ChatMemberMark{}
	if len(convIDs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT m.conversation_id, m.user_id, m.joined_at, m.last_delivered_at, m.last_read_at
		FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id WHERE c.kind='group' AND m.conversation_id = ANY($1)`, convIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var conv uuid.UUID
		var m ChatMemberMark
		if err := rows.Scan(&conv, &m.UserID, &m.JoinedAt, &m.Delivered, &m.Read); err != nil {
			return nil, err
		}
		out[conv] = append(out[conv], m)
	}
	return out, rows.Err()
}

// LeaveChatGroups removes userID from all their groups (privacy purge, PurgeGameData): groups left without a
// moderator get their longest member as moderator, groups left empty are deleted. Returns the picture keys of the
// deleted groups (the uploads cleanup removes the files if the caller doesn't).
func LeaveChatGroups(ctx context.Context, q Q, userID uuid.UUID) ([]string, error) {
	rows, err := q.Query(ctx, `DELETE FROM chat_members m USING chat_conversations c
		WHERE c.id = m.conversation_id AND c.kind = 'group' AND m.user_id = $1 RETURNING m.conversation_id`, userID)
	if err != nil {
		return nil, err
	}
	convs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	var photos []string
	for _, c := range convs {
		if _, err := EnsureChatModerator(ctx, q, c); err != nil {
			return nil, err
		}
	}
	if len(convs) > 0 {
		keys, err := deleteEmptyChatGroups(ctx, q, `AND id = ANY($1)`, convs)
		if err != nil {
			return nil, err
		}
		photos = append(photos, keys...)
	}
	return photos, nil
}

// DeleteEmptyChatGroups deletes the tenant's groups without members (e.g. after account deletions, which cascade to
// the memberships) and returns their picture keys.
func DeleteEmptyChatGroups(ctx context.Context, q Q, tenantID uuid.UUID) ([]string, error) {
	return deleteEmptyChatGroups(ctx, q, `AND tenant_id = $1`, tenantID)
}

func deleteEmptyChatGroups(ctx context.Context, q Q, cond string, arg any) ([]string, error) {
	rows, err := q.Query(ctx, `DELETE FROM chat_conversations WHERE kind = 'group' `+cond+`
		AND NOT EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = chat_conversations.id) RETURNING photo_key`, arg)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[*string])
	var out []string
	for _, k := range keys {
		if k != nil {
			out = append(out, *k)
		}
	}
	return out, err
}

// EnsureChatModerators promotes a moderator in every group of the tenant that has members but none (lazy repair after
// account deletions; the uploads cleanup job calls it).
func EnsureChatModerators(ctx context.Context, q Q, tenantID uuid.UUID) error {
	rows, err := q.Query(ctx, `SELECT c.id FROM chat_conversations c WHERE c.tenant_id=$1 AND c.kind='group'
		AND EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id)
		AND NOT EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id AND m.role = 'moderator')`, tenantID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := EnsureChatModerator(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}
