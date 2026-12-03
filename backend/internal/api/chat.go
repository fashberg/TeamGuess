package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// ---- Chat (step 1: 1:1 conversations) ----
//
// Family tenants: a regular part of the app – chat with every login one may see (mutually, like the duel waiting
// list). Company tenants: a 1:1 conversation can only be opened between duel opponents (the chat panel at the end
// of a duel); the history stays. Message texts are encrypted at rest (secret.Box, the conversation id as additional
// data); photos live under <tenant>/chat/<sender>/ and are served member-only. Every endpoint checks membership –
// ids from the client are never trusted. Message contents are never logged.

const (
	chatPageSize        = 25
	chatPageMax         = 100
	chatMaxText         = 4000 // characters (runes), after trimming
	chatPreviewLen      = 80   // characters of the last message in the chat list
	chatSendPerMin      = 30   // messages per person and minute
	chatDeliveredPerMin = 120  // delivery acks per person and minute
	chatPeopleMax       = 50   // results of the person search
	chatImageMaxSide    = 1600 // px; photos are re-encoded (EXIF/GPS stripped)
)

var (
	errChatNotAvailable = httpErr{status: http.StatusForbidden, code: "chat_not_available"}
	// errChatMinor: a member is under 14 and the pair's duel window (game.ChatMinorWindow) is closed
	errChatMinor = httpErr{status: http.StatusForbidden, code: "chat_minor"}
)

// chatMinorGate: players under 14 can only chat right after a duel – a conversation with a minor member opens
// (read, write, photos) only while its pair finished a duel within game.ChatMinorWindow; groups with a minor never.
func (s *Server) chatMinorGate(ctx context.Context, tx pgx.Tx, t store.Tenant, kind string, members []uuid.UUID) error {
	minor, err := game.AnyUnder14(ctx, tx, t, members...)
	if err != nil || !minor {
		return err
	}
	if kind != store.ChatDirect || len(members) != 2 {
		return errChatMinor
	}
	open, err := game.ChatWindowOpen(ctx, tx, members[0], members[1], time.Now())
	if err != nil {
		return err
	}
	if !open {
		return errChatMinor
	}
	return nil
}

// chatGate: may userID open the conversation right now? 1:1: chatMinorGate (a minor member only in the duel window);
// groups (family only): the caller must not be under 14 – other members' age doesn't close the group for everyone.
func (s *Server) chatGate(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID, conv store.ChatConv) error {
	if conv.Kind != store.ChatGroup {
		return s.chatMinorGate(ctx, tx, t, conv.Kind, conv.Members)
	}
	if !t.IsFamily() {
		return errChatNotAvailable
	}
	minor, err := game.IsUnder14(ctx, tx, t, userID)
	if err != nil {
		return err
	}
	if minor {
		return errChatMinor
	}
	return nil
}

type chatMemberJSON struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	Photo  *string   `json:"photo"`
	Kids   bool      `json:"kids"`
	// people search for groups (chatPeople ?group=1): why the person can't be picked – "minor" (under 14) or
	// "member" (already in the group)
	Blocked string `json:"blocked,omitempty"`
}

// chatNameJSON: a person referenced by a system message (name of the account, also of former members).
type chatNameJSON struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
}

// chatSystemJSON: a group timeline event (system message) for the client, names resolved.
type chatSystemJSON struct {
	Type  string         `json:"type"`
	Actor chatNameJSON   `json:"actor"`
	Users []chatNameJSON `json:"users"`
	Title string         `json:"title,omitempty"`
}

type chatLastJSON struct {
	ID       uuid.UUID `json:"id"`
	SenderID uuid.UUID `json:"senderId"`
	Text     *string   `json:"text"` // preview (max. chatPreviewLen characters); null for a photo without text
	Image    bool      `json:"image"`
	At       time.Time `json:"at"`
	Status   string    `json:"status,omitempty"` // own message only: sent | delivered | read
	// group timeline event (then text is null)
	System *chatSystemJSON `json:"system,omitempty"`
}

type chatConvJSON struct {
	ID        uuid.UUID        `json:"id"`
	Kind      string           `json:"kind"`
	Title     *string          `json:"title"`
	Members   []chatMemberJSON `json:"members"` // the other members (without the caller)
	Last      *chatLastJSON    `json:"last"`
	Unread    int              `json:"unread"`
	UpdatedAt time.Time        `json:"updatedAt"`
	// groups: picture URL (member-only, /api/chat/{id}/group/photo?v=…) and the caller's role (member | moderator)
	Photo *string `json:"photo,omitempty"`
	Role  string  `json:"role,omitempty"`
}

type chatMessageJSON struct {
	ID       uuid.UUID `json:"id"`
	SenderID uuid.UUID `json:"senderId"`
	Text     *string   `json:"text"`  // null for a photo without text
	Image    *string   `json:"image"` // URL (/api/chat/media/{id}) or null
	At       time.Time `json:"at"`
	Status   string    `json:"status,omitempty"` // own messages only: sent | delivered | read (ticks)
	// groups: the sender's name (also of former members, whom the client's member list doesn't know)
	SenderName string `json:"senderName,omitempty"`
	// group timeline event (system message: no text, no image, no status)
	System *chatSystemJSON `json:"system,omitempty"`
}

// chatReceipt: a member's delivered/read marks moved forward → {type:"chat_receipt"} to the other members, so senders
// update their ticks live (own messages with at <= readAt are read, <= deliveredAt delivered).
// Groups: ticks turn blue only when all members read → each member gets the aggregate over the members other than
// themselves (group = the members' marks, store.GroupReceipts).
type chatReceipt struct {
	mark    store.ChatMark
	members []uuid.UUID
	group   []store.ChatMemberMark
}

func (s *Server) publishReceipts(ctx context.Context, userID uuid.UUID, rs []chatReceipt) {
	for _, rc := range rs {
		ev := realtime.Event{Type: "chat_receipt", Data: map[string]any{"conversationId": rc.mark.ConversationID, "userId": userID,
			"deliveredAt": rc.mark.Delivered, "readAt": rc.mark.Read}}
		for _, m := range rc.members {
			if m == userID {
				continue
			}
			if rc.group != nil {
				agg := store.GroupReceipts(rc.group, m)
				ev = realtime.Event{Type: "chat_receipt", Data: map[string]any{"conversationId": rc.mark.ConversationID, "userId": userID,
					"deliveredAt": agg.Delivered, "readAt": agg.Read, "group": true}}
			}
			s.Hub.ToUser(ctx, m, ev)
		}
	}
}

// chatGroupReceipts loads the member marks of the group conversations among rs (after the marks moved).
func chatGroupReceipts(ctx context.Context, tx pgx.Tx, rs []chatReceipt) ([]chatReceipt, error) {
	if len(rs) == 0 {
		return rs, nil
	}
	ids := make([]uuid.UUID, 0, len(rs))
	for _, rc := range rs {
		ids = append(ids, rc.mark.ConversationID)
	}
	marks, err := store.ChatGroupMarks(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for i := range rs {
		if m, ok := marks[rs[i].mark.ConversationID]; ok {
			rs[i].group = m
		}
	}
	return rs, nil
}

// chatDeliver: marks the conversations delivered for userID (members: conversation id → member ids) and returns the
// receipts to publish after the commit.
func chatDeliver(ctx context.Context, tx pgx.Tx, userID uuid.UUID, members map[uuid.UUID][]uuid.UUID) ([]chatReceipt, error) {
	ids := make([]uuid.UUID, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	marks, err := store.MarkChatDelivered(ctx, tx, userID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]chatReceipt, 0, len(marks))
	for _, m := range marks {
		out = append(out, chatReceipt{mark: m, members: members[m.ConversationID]})
	}
	return chatGroupReceipts(ctx, tx, out)
}

// chatAD: the additional data binding a message ciphertext to its conversation.
func chatAD(convID uuid.UUID) []byte { return convID[:] }

func (s *Server) chatEncrypt(convID uuid.UUID, text string) ([]byte, error) {
	if text == "" {
		return nil, nil
	}
	return s.Box.Seal([]byte(text), chatAD(convID))
}

// chatDecrypt: the plaintext of a stored message (nil = no text or not decryptable – logged without content).
func (s *Server) chatDecrypt(ctx context.Context, m store.ChatMessage) *string {
	if len(m.BodyEnc) == 0 {
		return nil
	}
	if m.EncVersion != 1 {
		slog.WarnContext(ctx, "chat message with unknown encryption version", "message", m.ID, "version", m.EncVersion)
		return nil
	}
	plain, err := s.Box.Open(m.BodyEnc, chatAD(m.ConversationID))
	if err != nil {
		slog.WarnContext(ctx, "chat message not decryptable", "message", m.ID)
		return nil
	}
	t := string(plain)
	return &t
}

func (s *Server) chatMessageJSON(ctx context.Context, m store.ChatMessage) chatMessageJSON {
	if m.Kind == store.ChatSystem {
		return chatMessageJSON{ID: m.ID, SenderID: m.SenderID, At: m.CreatedAt}
	}
	out := chatMessageJSON{ID: m.ID, SenderID: m.SenderID, Text: s.chatDecrypt(ctx, m), At: m.CreatedAt}
	if m.ImageKey != nil {
		u := "/api/chat/media/" + m.ID.String()
		out.Image = &u
	}
	return out
}

// chatNameIDs: the user ids messages refer to (senders and the users of system events) – for ChatUsers.
func chatNameIDs(msgs ...store.ChatMessage) []uuid.UUID {
	var ids []uuid.UUID
	for _, m := range msgs {
		ids = append(ids, m.SenderID)
		if m.Kind == store.ChatSystem {
			if ev, ok := store.ParseChatSystem(m.System); ok {
				ids = append(ids, ev.Users...)
			}
		}
	}
	return ids
}

// chatSystem renders a system message's event with names (users: ChatUsers of chatNameIDs; unknown = deleted
// account → empty name, the client shows a placeholder). nil for other messages.
func chatSystem(m store.ChatMessage, users map[uuid.UUID]store.ChatUser) *chatSystemJSON {
	if m.Kind != store.ChatSystem {
		return nil
	}
	ev, ok := store.ParseChatSystem(m.System)
	if !ok {
		return nil
	}
	out := &chatSystemJSON{Type: ev.Type, Actor: chatNameJSON{UserID: m.SenderID, Name: users[m.SenderID].Name}, Users: []chatNameJSON{}, Title: ev.Title}
	for _, id := range ev.Users {
		out.Users = append(out.Users, chatNameJSON{UserID: id, Name: users[id].Name})
	}
	return out
}

// chatMessagesJSON renders messages for viewer (group: sender names and system events with names; own messages
// with their status from rcpt).
func (s *Server) chatMessagesJSON(ctx context.Context, tx pgx.Tx, viewer uuid.UUID, group bool, msgs []store.ChatMessage, rcpt *store.ChatReceipts) ([]chatMessageJSON, error) {
	users := map[uuid.UUID]store.ChatUser{}
	if group {
		var err error
		if users, err = store.ChatUsers(ctx, tx, chatNameIDs(msgs...)); err != nil {
			return nil, err
		}
	}
	out := make([]chatMessageJSON, 0, len(msgs))
	for _, m := range msgs {
		mj := s.chatMessageJSON(ctx, m)
		mj.System = chatSystem(m, users)
		if group && m.SenderID != viewer {
			mj.SenderName = users[m.SenderID].Name
		}
		if m.SenderID == viewer && m.Kind != store.ChatSystem && rcpt != nil {
			mj.Status = rcpt.Status(m.CreatedAt)
		}
		out = append(out, mj)
	}
	return out, nil
}

func chatPreview(text *string) *string {
	if text == nil {
		return nil
	}
	t := strings.Join(strings.Fields(*text), " ") // one line
	if utf8.RuneCountInString(t) > chatPreviewLen {
		t = string([]rune(t)[:chatPreviewLen-1]) + "…"
	}
	return &t
}

// chatConvs renders list rows for userID (members' names, photos and kids flags loaded in one go).
func (s *Server) chatConvs(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID, rows []store.ChatListRow) ([]chatConvJSON, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.Others(userID)...)
		if r.Last != nil && r.Last.Kind == store.ChatSystem {
			ids = append(ids, chatNameIDs(*r.Last)...)
		}
	}
	users, err := store.ChatUsers(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	kids, err := s.Engine.KidsSet(ctx, tx, t)
	if err != nil {
		return nil, err
	}
	out := make([]chatConvJSON, 0, len(rows))
	for _, r := range rows {
		c := chatConvJSON{ID: r.ID, Kind: r.Kind, Title: r.Title, Members: []chatMemberJSON{}, Unread: r.Unread, UpdatedAt: r.CreatedAt}
		if r.Kind == store.ChatGroup {
			c.Photo = chatGroupPhotoURL(r.ID, r.PhotoKey)
			c.Role = r.Role
		}
		if r.LastMessageAt != nil {
			c.UpdatedAt = *r.LastMessageAt
		}
		for _, id := range r.Others(userID) {
			u, ok := users[id]
			if !ok {
				continue
			}
			m := chatMemberJSON{UserID: id, Name: u.Name, Kids: kids[id]}
			if u.Active { // photos of disabled/opted-out accounts aren't served to others anyway
				m.Photo = photoURLOf(u.PhotoKey)
			}
			c.Members = append(c.Members, m)
		}
		if r.Last != nil {
			c.Last = &chatLastJSON{ID: r.Last.ID, SenderID: r.Last.SenderID, Image: r.Last.ImageKey != nil, At: r.Last.CreatedAt,
				System: chatSystem(*r.Last, users)}
			if r.Last.Kind != store.ChatSystem {
				c.Last.Text = chatPreview(s.chatDecrypt(ctx, *r.Last))
			}
			if r.Last.SenderID == userID && r.Last.Kind != store.ChatSystem {
				c.Last.Status = r.Receipts.Status(r.Last.CreatedAt)
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func photoURLOf(key *string) *string {
	if key == nil || *key == "" {
		return nil
	}
	u := "/api/media/" + *key
	return &u
}

// chatAllowed: may me open a (new) 1:1 conversation with / keep writing to other? Same tenant (RLS), other is an
// active login (players/staff, not opted out, not disabled, no demo guest); family: both may see each other;
// company: they finished a duel together (existing = the conversation exists already, which proves that).
func (s *Server) chatAllowed(ctx context.Context, tx pgx.Tx, t store.Tenant, me, other uuid.UUID, existing bool) error {
	if me == other {
		return errChatNotAvailable
	}
	users, err := store.ChatUsers(ctx, tx, []uuid.UUID{other})
	if err != nil {
		return err
	}
	if u, ok := users[other]; !ok || !u.Active {
		return errChatNotAvailable
	}
	if t.IsFamily() {
		ok, err := s.Engine.MutuallyVisible(ctx, tx, t, me, other)
		if err != nil {
			return err
		}
		if !ok {
			return errChatNotAvailable
		}
		return s.chatMinorGate(ctx, tx, t, store.ChatDirect, []uuid.UUID{me, other})
	}
	if existing {
		return nil
	}
	ok, err := store.ChatPlayedDuel(ctx, tx, me, other)
	if err != nil {
		return err
	}
	if !ok {
		return errChatNotAvailable
	}
	return nil
}

// chatOpenList: userID's chat list without the conversations that are closed right now – those with a member under
// 14 outside the duel window (they reappear after the next duel). Used for the list and every unread count.
func (s *Server) chatOpenList(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID) ([]store.ChatListRow, error) {
	rows, err := store.ChatList(ctx, tx, userID)
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	minors, err := game.Under14Set(ctx, tx, t)
	if err != nil || len(minors) == 0 {
		return rows, err
	}
	now := time.Now()
	out := rows[:0]
	for _, r := range rows {
		minor := false
		for _, m := range r.Members {
			minor = minor || minors[m]
		}
		if r.Kind == store.ChatGroup { // groups: only the caller's age counts (minors can't be added)
			minor = minors[userID]
			if minor {
				continue
			}
		}
		if minor {
			if r.Kind != store.ChatDirect || len(r.Members) != 2 {
				continue
			}
			open, err := game.ChatWindowOpen(ctx, tx, r.Members[0], r.Members[1], now)
			if err != nil {
				return nil, err
			}
			if !open {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// chatUnreadTotal: unread messages over the open conversations (chatOpenList).
func (s *Server) chatUnreadTotal(ctx context.Context, tx pgx.Tx, t store.Tenant, userID uuid.UUID) (int, error) {
	rows, err := s.chatOpenList(ctx, tx, t, userID)
	n := 0
	for _, r := range rows {
		n += r.Unread
	}
	return n, err
}

// chatList: GET /api/chat → {conversations, unreadTotal} (conversations with messages, newest activity first).
func (s *Server) chatList(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convs := []chatConvJSON{}
	total := 0
	minor := false
	var receipts []chatReceipt
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if minor, err = game.IsUnder14(r.Context(), tx, t, p.UserID); err != nil || minor {
			return err // under 14: no chat list (the duel result screen opens its conversation directly)
		}
		rows, err := s.chatOpenList(r.Context(), tx, t, p.UserID)
		if err != nil {
			return err
		}
		if convs, err = s.chatConvs(r.Context(), tx, t, p.UserID, rows); err != nil {
			return err
		}
		for _, c := range convs {
			total += c.Unread
		}
		members := map[uuid.UUID][]uuid.UUID{} // the list was loaded → everything in it is delivered
		for _, row := range rows {
			if row.Unread > 0 {
				members[row.ID] = row.Members
			}
		}
		receipts, err = chatDeliver(r.Context(), tx, p.UserID, members)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.publishReceipts(r.Context(), p.UserID, receipts)
	writeJSON(w, 200, map[string]any{"conversations": convs, "unreadTotal": total, "minor": minor})
}

// chatDirect: POST /api/chat/direct {userId} → the 1:1 conversation with that person (created if needed).
func (s *Server) chatDirect(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		UserID uuid.UUID `json:"userId"`
	}
	if err := decode(r, &in); err != nil || in.UserID == uuid.Nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var out chatConvJSON
	created := false
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		id, err := store.FindDirectChat(r.Context(), tx, p.UserID, in.UserID)
		if errors.Is(err, store.ErrNotFound) {
			if err := s.chatAllowed(r.Context(), tx, t, p.UserID, in.UserID, false); err != nil {
				return err
			}
			id, created, err = store.EnsureDirectChat(r.Context(), tx, t.ID, p.UserID, in.UserID, p.UserID)
		}
		if err != nil {
			return err
		}
		if err := s.chatMinorGate(r.Context(), tx, t, store.ChatDirect, []uuid.UUID{p.UserID, in.UserID}); err != nil {
			return err
		}
		row, err := store.ChatListEntry(r.Context(), tx, p.UserID, id)
		if err != nil {
			return err
		}
		convs, err := s.chatConvs(r.Context(), tx, t, p.UserID, []store.ChatListRow{row})
		if err != nil {
			return err
		}
		out = convs[0]
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if created {
		slog.InfoContext(r.Context(), "chat conversation created", "tenant", t.ID, "by", p.UserID, "user", in.UserID, "conversation", out.ID)
	}
	writeJSON(w, 200, out)
}

// chatConversation: GET /api/chat/{id} → the conversation (same shape as a list entry) – also one without messages
// (e.g. reloading a freshly opened chat). Members only (404), minors' duel window like the messages.
func (s *Server) chatConversation(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var out chatConvJSON
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		row, err := store.ChatListEntry(r.Context(), tx, p.UserID, convID)
		if err != nil {
			return err
		}
		convs, err := s.chatConvs(r.Context(), tx, t, p.UserID, []store.ChatListRow{row})
		if err != nil {
			return err
		}
		out = convs[0]
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}

func chatConvID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	return id, err == nil
}

// chatMessages: GET /api/chat/{id}/messages?before=<messageId>&limit=25 → {messages (oldest first), hasMore}.
func (s *Server) chatMessages(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	limit := chatPageSize
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, 400, "bad_request")
			return
		}
		limit = min(n, chatPageMax)
	}
	var before *uuid.UUID
	if v := r.URL.Query().Get("before"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeErr(w, 400, "bad_request")
			return
		}
		before = &id
	}
	var msgs []store.ChatMessage
	var out []chatMessageJSON
	more := false
	var rcpt store.ChatReceipts
	var receipts []chatReceipt
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		msgs, more, err = store.ChatMessages(r.Context(), tx, convID, conv.VisibleFrom, before, limit)
		if errors.Is(err, store.ErrNotFound) {
			return httpErr{status: 400, code: "bad_before"}
		}
		if err != nil {
			return err
		}
		if rcpt, err = store.ChatReceiptsOf(r.Context(), tx, convID, p.UserID); err != nil {
			return err
		}
		if out, err = s.chatMessagesJSON(r.Context(), tx, p.UserID, conv.Kind == store.ChatGroup, msgs, &rcpt); err != nil {
			return err
		}
		receipts, err = chatDeliver(r.Context(), tx, p.UserID, map[uuid.UUID][]uuid.UUID{convID: conv.Members})
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.publishReceipts(r.Context(), p.UserID, receipts)
	writeJSON(w, 200, map[string]any{"messages": out, "hasMore": more})
}

var chatImageNameRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.jpg$`)

// chatSend: POST /api/chat/{id}/messages {text?, image?} → the message. Text trimmed, ≤ 4000 characters, not empty
// unless a photo (key from POST /api/chat/upload, uploaded by the sender) is attached.
func (s *Server) chatSend(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var in struct {
		Text  string  `json:"text"`
		Image *string `json:"image"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	text := strings.TrimSpace(in.Text)
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		writeErr(w, 400, "bad_request")
		return
	}
	if utf8.RuneCountInString(text) > chatMaxText {
		writeErr(w, 400, "text_too_long")
		return
	}
	var image *string
	if in.Image != nil && *in.Image != "" {
		key := *in.Image
		name, ok := strings.CutPrefix(key, storage.ChatUserPrefix(t.ID, p.UserID))
		if !ok || !chatImageNameRe.MatchString(name) {
			writeErr(w, 400, "invalid_image")
			return
		}
		rc, _, _, err := s.Storage.Get(r.Context(), key)
		if err != nil {
			writeErr(w, 400, "invalid_image")
			return
		}
		rc.Close()
		image = &key
	}
	if text == "" && image == nil {
		writeErr(w, 400, "empty_message")
		return
	}
	if s.limit(r.Context(), "chat:"+p.UserID.String(), chatSendPerMin, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var msg store.ChatMessage
	var conv store.ChatConv
	senderName := ""
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if conv, err = store.ChatMembership(r.Context(), tx, convID, p.UserID); err != nil {
			return err
		}
		if conv.Kind == store.ChatDirect {
			others := conv.Others(p.UserID)
			if len(others) != 1 {
				return errChatNotAvailable
			}
			if err := s.chatAllowed(r.Context(), tx, t, p.UserID, others[0], true); err != nil {
				return err
			}
		} else if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		enc, err := s.chatEncrypt(convID, text)
		if err != nil {
			return err
		}
		if msg, err = store.InsertChatMessage(r.Context(), tx, t.ID, convID, p.UserID, enc, image); err != nil {
			return err
		}
		users, err := store.ChatUsers(r.Context(), tx, []uuid.UUID{p.UserID})
		if err != nil {
			return err
		}
		senderName = users[p.UserID].Name
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := s.chatMessageJSON(r.Context(), msg)
	if conv.Kind == store.ChatGroup {
		out.SenderName = senderName
	}
	ev := realtime.Event{Type: "chat", Data: map[string]any{"conversationId": convID, "message": out, "senderName": senderName}}
	for _, m := range conv.Members { // the sender's other sessions too (no status in the shared event: "sent")
		s.Hub.ToUser(r.Context(), m, ev)
	}
	s.notifyChatPush(r.Context(), t, convID, p.UserID, conv.Others(p.UserID), image != nil) // Web Push (push.go)
	out.SenderName = ""
	out.Status = "sent"
	writeJSON(w, 200, out)
}

// chatGet: GET /api/chat/{id} → the conversation (same shape as in the list); marks it delivered.
func (s *Server) chatGet(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var out chatConvJSON
	var receipts []chatReceipt
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		row, err := store.ChatListEntry(r.Context(), tx, p.UserID, convID)
		if err != nil {
			return err
		}
		convs, err := s.chatConvs(r.Context(), tx, t, p.UserID, []store.ChatListRow{row})
		if err != nil {
			return err
		}
		out = convs[0]
		receipts, err = chatDeliver(r.Context(), tx, p.UserID, map[uuid.UUID][]uuid.UUID{convID: conv.Members})
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.publishReceipts(r.Context(), p.UserID, receipts)
	writeJSON(w, 200, out)
}

// chatDelivered: POST /api/chat/{id}/delivered → {ok} – the client acknowledges a received realtime message (the
// mark only moves when something new arrived, so repeated acks are no-ops; max. chatDeliveredPerMin).
func (s *Server) chatDelivered(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if s.limit(r.Context(), "chatdlv:"+p.UserID.String(), chatDeliveredPerMin, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var receipts []chatReceipt
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		receipts, err = chatDeliver(r.Context(), tx, p.UserID, map[uuid.UUID][]uuid.UUID{convID: conv.Members})
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.publishReceipts(r.Context(), p.UserID, receipts)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// chatRead: POST /api/chat/{id}/read → marks the conversation read (now); {unreadTotal}.
func (s *Server) chatRead(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	total := 0
	var receipts []chatReceipt
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		mark, err := store.MarkChatRead(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		// receipts only within an open conversation (minors: duel window)
		if gate := s.chatGate(r.Context(), tx, t, p.UserID, conv); gate == nil {
			if receipts, err = chatGroupReceipts(r.Context(), tx, []chatReceipt{{mark: mark, members: conv.Members}}); err != nil {
				return err
			}
		} else if he, ok := gate.(httpErr); !ok || he.code != errChatMinor.code {
			return gate
		}
		total, err = s.chatUnreadTotal(r.Context(), tx, t, p.UserID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.publishReceipts(r.Context(), p.UserID, receipts)
	s.Hub.ToUser(r.Context(), p.UserID, realtime.Event{Type: "chat_read", Data: map[string]any{"conversationId": convID}})
	writeJSON(w, 200, map[string]any{"ok": true, "unreadTotal": total})
}

// chatUpload: POST /api/chat/upload (multipart "file", max. 20 MB) → {key} for POST /api/chat/{id}/messages. The
// photo is scaled and re-encoded (EXIF/GPS stripped); unsent uploads are removed by the daily uploads cleanup.
func (s *Server) chatUpload(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "file_missing")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		writeErr(w, 400, "file_too_large")
		return
	}
	img, err := storage.NormalizeImage(data, chatImageMaxSide)
	if errors.Is(err, storage.ErrImageTooLarge) {
		writeErr(w, 400, "image_too_large")
		return
	}
	if err != nil {
		writeErr(w, 400, "invalid_image")
		return
	}
	key := storage.ChatKey(t.ID, p.UserID)
	if err := s.Storage.Put(r.Context(), key, img, "image/jpeg"); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"key": key})
}

// chatMedia: GET /api/chat/media/{messageId} → the photo of a message (members of its conversation only).
func (s *Server) chatMedia(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "messageId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var key string
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		var convID uuid.UUID
		if key, convID, e = store.ChatImage(r.Context(), tx, id, p.UserID); e != nil {
			return e
		}
		conv, e := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if e != nil {
			return e
		}
		return s.chatGate(r.Context(), tx, t, p.UserID, conv)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.streamMedia(w, r, key, "private, max-age=86400")
}

// chatPeople: GET /api/chat/people?q= → [{userId, name, photo, kids}] – the people the caller may start a chat with
// (family: logins both may see; company: duel opponents), by name, at most chatPeopleMax.
// Group pickers (family): ?group=1 (people under 14 are never offered – they can't chat at all);
// &conversation=<id> (a group the caller moderates) marks its members blocked "member".
func (s *Server) chatPeople(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	groupMode := r.URL.Query().Get("group") == "1" && t.IsFamily()
	var inGroup map[uuid.UUID]bool
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 100 {
		q = string([]rune(q)[:100])
	}
	out := []chatMemberJSON{}
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if minor, err := game.IsUnder14(r.Context(), tx, t, p.UserID); err != nil || minor {
			return err // under 14: chats only from the duel result screen
		}
		minors, err := game.Under14Set(r.Context(), tx, t)
		if err != nil {
			return err
		}
		if v := r.URL.Query().Get("conversation"); groupMode && v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				return httpErr{status: 400, code: "bad_request"}
			}
			conv, err := store.ChatMembership(r.Context(), tx, id, p.UserID)
			if err != nil {
				return err
			}
			inGroup = map[uuid.UUID]bool{}
			for _, m := range conv.Members {
				inGroup[m] = true
			}
		}
		var only []uuid.UUID
		if !t.IsFamily() {
			opp, err := store.ChatDuelOpponents(r.Context(), tx, p.UserID)
			if err != nil || len(opp) == 0 {
				return err
			}
			only = opp
		}
		cands, err := store.ChatCandidates(r.Context(), tx, p.UserID, q, only)
		if err != nil {
			return err
		}
		keep, err := s.Engine.UserFilterTx(r.Context(), tx, t, p.UserID)
		if err != nil {
			return err
		}
		kids, err := s.Engine.KidsSet(r.Context(), tx, t)
		if err != nil {
			return err
		}
		for _, c := range cands {
			if len(out) >= chatPeopleMax {
				break
			}
			blocked := ""
			if minors[c.ID] { // never offered to others (chat with minors only right after a duel; never in groups)
				continue
			}
			if inGroup[c.ID] {
				blocked = "member"
			}
			if keep != nil {
				if !keep(c.ID) {
					continue
				}
				if ok, err := s.Engine.MutuallyVisible(r.Context(), tx, t, p.UserID, c.ID); err != nil {
					return err
				} else if !ok {
					continue
				}
			}
			out = append(out, chatMemberJSON{UserID: c.ID, Name: c.Name, Photo: photoURLOf(c.PhotoKey), Kids: kids[c.ID], Blocked: blocked})
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, out)
}
