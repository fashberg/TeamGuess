package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// ---- Group chats (step 2 of the chat; family edition only) ----
//
// Everyone (14+) creates groups with people they may see (the family visibility filter, mutually like the 1:1 chat);
// the creator is the first moderator. Moderators (1–4) rename the group, change its picture, add members (choosing how
// much of the history the new member sees: all / the last N days / only new messages → chat_members.visible_from),
// appoint further moderators and remove members or moderators. Members leave themselves; when the last moderator
// leaves, the longest member becomes moderator automatically (no hand-over dialog – a group never stays without one;
// the same repair runs after account deletions). The last member leaving deletes the group with its picture.
// People under 14 can't be added (and don't see groups). Membership and title changes appear as system messages in
// the timeline (unencrypted metadata with user ids, see migration 00083); realtime: "chat" for the system messages,
// "chat_group" {conversationId} to everyone affected (members before and after) so clients reload list/info.

const (
	chatGroupTitleMax     = 60  // characters (runes)
	chatGroupMaxMembers   = 100 // incl. the creator
	chatGroupMaxModerator = 4
	chatGroupHistoryDays  = 365 // "last N days" upper bound
	chatGroupsPerHour     = 20  // groups created per person and hour
)

var (
	errChatNotModerator  = httpErr{status: http.StatusForbidden, code: "chat_not_moderator"}
	errChatModeratorMax  = httpErr{status: http.StatusConflict, code: "chat_moderator_limit"}
	errChatLastModerator = httpErr{status: http.StatusConflict, code: "chat_last_moderator"}
	errChatGroupFull     = httpErr{status: http.StatusConflict, code: "chat_group_full"}
)

// chatGroupPhotoURL: the member-only URL of a group picture (versioned by the key, so a new picture isn't cached).
func chatGroupPhotoURL(convID uuid.UUID, key *string) *string {
	if key == nil || *key == "" {
		return nil
	}
	v := strings.TrimSuffix((*key)[strings.LastIndex(*key, "/")+1:], ".jpg")
	u := "/api/chat/" + convID.String() + "/group/photo?v=" + v
	return &u
}

// chatGroupTitle validates a group name: trimmed, 1–chatGroupTitleMax characters, one line.
func chatGroupTitle(raw string) (string, error) {
	title := strings.Join(strings.Fields(raw), " ")
	if title == "" {
		return "", httpErr{status: 400, code: "title_missing"}
	}
	if !utf8.ValidString(title) || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return "", httpErr{status: 400, code: "bad_request"}
	}
	if utf8.RuneCountInString(title) > chatGroupTitleMax {
		return "", httpErr{status: 400, code: "title_too_long"}
	}
	return title, nil
}

// chatGroupCandidate: may actor put user into a group? Active login, both may see each other (family visibility
// filter), not under 14 (errChatMinor).
func (s *Server) chatGroupCandidate(ctx context.Context, tx pgx.Tx, t store.Tenant, actor, user uuid.UUID, users map[uuid.UUID]store.ChatUser) error {
	if actor == user {
		return errChatNotAvailable
	}
	if u, ok := users[user]; !ok || !u.Active {
		return errChatNotAvailable
	}
	if minor, err := game.IsUnder14(ctx, tx, t, user); err != nil {
		return err
	} else if minor {
		return errChatMinor
	}
	ok, err := s.Engine.MutuallyVisible(ctx, tx, t, actor, user)
	if err != nil {
		return err
	}
	if !ok {
		return errChatNotAvailable
	}
	return nil
}

// chatGroupEffects: what a group change publishes after the commit.
type chatGroupEffects struct {
	conv     uuid.UUID
	msgs     []chatMessageJSON // system messages (to the members after the change)
	members  []uuid.UUID       // members after the change
	notify   map[uuid.UUID]bool
	photoDel []string // storage keys to delete
}

func (e *chatGroupEffects) touch(ids ...uuid.UUID) {
	if e.notify == nil {
		e.notify = map[uuid.UUID]bool{}
	}
	for _, id := range ids {
		e.notify[id] = true
	}
}

// system stores a timeline event and renders it for the realtime event.
func (s *Server) chatGroupSystem(ctx context.Context, tx pgx.Tx, t store.Tenant, e *chatGroupEffects, actor uuid.UUID, ev store.ChatSystemEvent) error {
	m, err := store.InsertChatSystem(ctx, tx, t.ID, e.conv, actor, ev)
	if err != nil {
		return err
	}
	out, err := s.chatMessagesJSON(ctx, tx, uuid.Nil, true, []store.ChatMessage{m}, nil)
	if err != nil {
		return err
	}
	e.msgs = append(e.msgs, out...)
	return nil
}

// finish reloads the members (for the realtime fan-out) after the change.
func (e *chatGroupEffects) finish(ctx context.Context, tx pgx.Tx) error {
	ms, err := store.ChatGroupMembers(ctx, tx, e.conv)
	if err != nil {
		return err
	}
	e.members = e.members[:0]
	for _, m := range ms {
		e.members = append(e.members, m.UserID)
	}
	e.touch(e.members...)
	return nil
}

func (s *Server) publishGroup(ctx context.Context, e *chatGroupEffects) {
	for _, k := range e.photoDel {
		if err := storage.DeletePhoto(ctx, s.Storage, k); err != nil {
			slog.WarnContext(ctx, "chat group picture not deleted", "conversation", e.conv, "err", err)
		}
	}
	for _, m := range e.msgs {
		ev := realtime.Event{Type: "chat", Data: map[string]any{"conversationId": e.conv, "message": m}}
		for _, u := range e.members {
			s.Hub.ToUser(ctx, u, ev)
		}
	}
	ev := realtime.Event{Type: "chat_group", Data: map[string]any{"conversationId": e.conv}}
	for u := range e.notify {
		s.Hub.ToUser(ctx, u, ev)
	}
}

// chatGroupTx runs fn for a group the caller is a member of (404 otherwise or for 1:1 chats); moderator = the caller
// must moderate it. Effects are published after the commit.
func (s *Server) chatGroupTx(w http.ResponseWriter, r *http.Request, moderator bool,
	fn func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error) (*chatGroupEffects, bool) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	e := &chatGroupEffects{conv: convID}
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if conv.Kind != store.ChatGroup {
			return store.ErrNotFound
		}
		if err := s.chatGate(r.Context(), tx, t, p.UserID, conv); err != nil {
			return err
		}
		if !conv.IsModerator() {
			// a group without moderator (account deletions) gets one before anyone is refused
			promoted, err := store.EnsureChatModerator(r.Context(), tx, convID)
			if err != nil {
				return err
			}
			if promoted != nil {
				if err := s.chatGroupSystem(r.Context(), tx, t, e, *promoted, store.ChatSystemEvent{Type: store.ChatEvModeratorAuto,
					Users: []uuid.UUID{*promoted}}); err != nil {
					return err
				}
				if *promoted == p.UserID {
					conv.Role = store.ChatModerator
				}
			}
		}
		if moderator && !conv.IsModerator() {
			return errChatNotModerator
		}
		e.touch(conv.Members...)
		if err := fn(tx, conv, e); err != nil {
			return err
		}
		return e.finish(r.Context(), tx)
	})
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	s.publishGroup(r.Context(), e)
	return e, true
}

// chatGroupCreate: POST /api/chat/groups {title, memberIds} → the new group (list entry shape). Family tenants only;
// members must be selectable for the creator (chatGroupCandidate), at least one besides the creator.
func (s *Server) chatGroupCreate(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !t.IsFamily() {
		writeErr(w, http.StatusForbidden, errChatNotAvailable.code)
		return
	}
	var in struct {
		Title     string      `json:"title"`
		MemberIDs []uuid.UUID `json:"memberIds"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	title, err := chatGroupTitle(in.Title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	seen := map[uuid.UUID]bool{p.UserID: true}
	var members []uuid.UUID
	for _, id := range in.MemberIDs {
		if id != uuid.Nil && !seen[id] {
			seen[id] = true
			members = append(members, id)
		}
	}
	if len(members) == 0 {
		writeErr(w, 400, "members_missing")
		return
	}
	if len(members)+1 > chatGroupMaxMembers {
		s.fail(w, r, errChatGroupFull)
		return
	}
	if s.limit(r.Context(), "chatgroup:"+p.UserID.String(), chatGroupsPerHour, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var out chatConvJSON
	e := &chatGroupEffects{}
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if minor, err := game.IsUnder14(r.Context(), tx, t, p.UserID); err != nil {
			return err
		} else if minor {
			return errChatMinor
		}
		users, err := store.ChatUsers(r.Context(), tx, members)
		if err != nil {
			return err
		}
		for _, id := range members {
			if err := s.chatGroupCandidate(r.Context(), tx, t, p.UserID, id, users); err != nil {
				return err
			}
		}
		id, err := store.CreateChatGroup(r.Context(), tx, t.ID, p.UserID, title, members)
		if err != nil {
			return err
		}
		e.conv = id
		if err := s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvCreated, Title: title}); err != nil {
			return err
		}
		if err := e.finish(r.Context(), tx); err != nil {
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
	s.publishGroup(r.Context(), e)
	slog.InfoContext(r.Context(), "chat group created", "tenant", t.ID, "by", p.UserID, "conversation", e.conv, "members", len(members)+1)
	writeJSON(w, 200, out)
}

type chatGroupMemberJSON struct {
	chatMemberJSON
	Role string `json:"role"`
	Me   bool   `json:"me,omitempty"`
}

// chatGroupInfo: GET /api/chat/{id}/group → {id, title, photo, role, members (moderators first, incl. the caller),
// hasMessages (written messages exist → adding asks about the history), maxModerators, maxMembers}.
func (s *Server) chatGroupInfo(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var out map[string]any
	_, ok := s.chatGroupTx(w, r, false, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		ms, err := store.ChatGroupMembers(r.Context(), tx, conv.ID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(ms))
		role := conv.Role
		for _, m := range ms {
			ids = append(ids, m.UserID)
			if m.UserID == p.UserID {
				role = m.Role // may just have been promoted (chatGroupTx)
			}
		}
		users, err := store.ChatUsers(r.Context(), tx, ids)
		if err != nil {
			return err
		}
		kids, err := s.Engine.KidsSet(r.Context(), tx, t)
		if err != nil {
			return err
		}
		members := make([]chatGroupMemberJSON, 0, len(ms))
		for _, m := range ms {
			u, ok := users[m.UserID]
			if !ok {
				continue
			}
			mj := chatGroupMemberJSON{chatMemberJSON: chatMemberJSON{UserID: m.UserID, Name: u.Name, Kids: kids[m.UserID]}, Role: m.Role, Me: m.UserID == p.UserID}
			if u.Active {
				mj.Photo = photoURLOf(u.PhotoKey)
			}
			members = append(members, mj)
		}
		has, err := store.ChatHasMessages(r.Context(), tx, conv.ID)
		if err != nil {
			return err
		}
		out = map[string]any{"id": conv.ID, "title": conv.Title, "photo": chatGroupPhotoURL(conv.ID, conv.PhotoKey), "role": role,
			"members": members, "hasMessages": has, "maxModerators": chatGroupMaxModerator, "maxMembers": chatGroupMaxMembers}
		return nil
	})
	if ok {
		writeJSON(w, 200, out)
	}
}

// chatGroupUpdate: PATCH /api/chat/{id}/group {title} → {ok} (moderators).
func (s *Server) chatGroupUpdate(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		Title string `json:"title"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	title, err := chatGroupTitle(in.Title)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		if conv.Title != nil && *conv.Title == title {
			return nil
		}
		if err := store.SetChatGroupTitle(r.Context(), tx, conv.ID, title); err != nil {
			return err
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvRenamed, Title: title})
	}); ok {
		writeJSON(w, 200, map[string]any{"ok": true, "title": title})
	}
}

// chatGroupPhotoPut: PUT /api/chat/{id}/group/photo (multipart "file" + optional "crop", like profile photos) →
// {photo} (moderators). Only the rendered square is kept (EXIF/GPS stripped).
func (s *Server) chatGroupPhotoPut(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	img, ok := readPhotoUpload(w, r)
	if !ok {
		return
	}
	key := storage.ChatGroupPhotoKey(t.ID, convID)
	if err := storage.PutPhoto(r.Context(), s.Storage, key, img, false); err != nil {
		s.fail(w, r, err)
		return
	}
	stored := false
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		old, err := store.SetChatGroupPhoto(r.Context(), tx, conv.ID, &key)
		if err != nil {
			return err
		}
		stored = true
		if old != nil {
			e.photoDel = append(e.photoDel, *old)
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvPhoto})
	}); ok {
		writeJSON(w, 200, map[string]any{"photo": chatGroupPhotoURL(convID, &key)})
		return
	}
	if !stored { // refused (not a moderator …) or failed → the uploaded file goes again
		_ = storage.DeletePhoto(r.Context(), s.Storage, key)
	}
}

// chatGroupPhotoDelete: DELETE /api/chat/{id}/group/photo → {ok} (moderators).
func (s *Server) chatGroupPhotoDelete(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		if conv.PhotoKey == nil {
			return nil
		}
		old, err := store.SetChatGroupPhoto(r.Context(), tx, conv.ID, nil)
		if err != nil {
			return err
		}
		if old != nil {
			e.photoDel = append(e.photoDel, *old)
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvPhotoRemoved})
	}); ok {
		writeJSON(w, 200, map[string]any{"ok": true})
	}
}

// chatGroupPhoto: GET /api/chat/{id}/group/photo → the group picture (members only).
func (s *Server) chatGroupPhoto(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	convID, ok := chatConvID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var key string
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		conv, err := store.ChatMembership(r.Context(), tx, convID, p.UserID)
		if err != nil {
			return err
		}
		if conv.Kind != store.ChatGroup || conv.PhotoKey == nil {
			return store.ErrNotFound
		}
		key = *conv.PhotoKey
		return s.chatGate(r.Context(), tx, t, p.UserID, conv)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.streamMedia(w, r, key, "private, max-age=86400")
}

// chatGroupAdd: POST /api/chat/{id}/members {userIds, history: "all" | "days" | "none", days} → {added} (moderators).
// history (default "none") sets what the new members see of the existing messages: everything, the last `days`
// days (1–365) or only messages from now on.
func (s *Server) chatGroupAdd(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		UserIDs []uuid.UUID `json:"userIds"`
		History string      `json:"history"`
		Days    int         `json:"days"`
	}
	if err := decode(r, &in); err != nil || len(in.UserIDs) == 0 {
		writeErr(w, 400, "bad_request")
		return
	}
	switch in.History {
	case "", "none", "all":
	case "days":
		if in.Days < 1 || in.Days > chatGroupHistoryDays {
			writeErr(w, 400, "bad_days")
			return
		}
	default:
		writeErr(w, 400, "bad_history")
		return
	}
	var added []uuid.UUID
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		in2 := map[uuid.UUID]bool{}
		for _, m := range conv.Members {
			in2[m] = true
		}
		var add []uuid.UUID
		for _, id := range in.UserIDs {
			if id != uuid.Nil && !in2[id] {
				in2[id] = true
				add = append(add, id)
			}
		}
		if len(add) == 0 {
			return nil
		}
		if len(conv.Members)+len(add) > chatGroupMaxMembers {
			return errChatGroupFull
		}
		users, err := store.ChatUsers(r.Context(), tx, add)
		if err != nil {
			return err
		}
		for _, id := range add {
			if err := s.chatGroupCandidate(r.Context(), tx, t, p.UserID, id, users); err != nil {
				return err
			}
		}
		var now time.Time // the transaction time: "only new messages" still shows the "added" event of this change
		if err := tx.QueryRow(r.Context(), `SELECT now()`).Scan(&now); err != nil {
			return err
		}
		var from *time.Time
		switch in.History {
		case "all":
		case "days":
			f := now.Add(-time.Duration(in.Days) * 24 * time.Hour)
			from = &f
		default:
			from = &now
		}
		if added, err = store.AddChatMembers(r.Context(), tx, t.ID, conv.ID, add, from); err != nil {
			return err
		}
		if len(added) == 0 {
			return nil
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvAdded, Users: added})
	}); ok {
		if added == nil {
			added = []uuid.UUID{}
		}
		writeJSON(w, 200, map[string]any{"added": added})
	}
}

// chatGroupRemove: DELETE /api/chat/{id}/members/{userId} → {ok} – moderators remove a member or moderator (the
// caller themselves: like leaving).
func (s *Server) chatGroupRemove(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	target, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if target == p.UserID {
		s.chatGroupLeave(w, r)
		return
	}
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		removed, err := store.RemoveChatMember(r.Context(), tx, conv.ID, target)
		if err != nil {
			return err
		}
		if !removed {
			return store.ErrNotFound
		}
		e.touch(target)
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvRemoved, Users: []uuid.UUID{target}})
	}); ok {
		writeJSON(w, 200, map[string]any{"ok": true})
	}
}

// chatGroupLeave: POST /api/chat/{id}/leave → {ok, deleted}. The last moderator leaving makes the longest member
// moderator; the last member leaving deletes the group (deleted = true) with its picture and messages.
func (s *Server) chatGroupLeave(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	deleted := false
	if _, ok := s.chatGroupTx(w, r, false, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		if _, err := store.RemoveChatMember(r.Context(), tx, conv.ID, p.UserID); err != nil {
			return err
		}
		if len(conv.Members) <= 1 {
			photo, err := store.DeleteChatConversation(r.Context(), tx, conv.ID)
			if err != nil {
				return err
			}
			if photo != nil {
				e.photoDel = append(e.photoDel, *photo)
			}
			e.msgs = nil
			deleted = true
			return nil
		}
		if err := s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: store.ChatEvLeft}); err != nil {
			return err
		}
		promoted, err := store.EnsureChatModerator(r.Context(), tx, conv.ID)
		if err != nil || promoted == nil {
			return err
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, *promoted, store.ChatSystemEvent{Type: store.ChatEvModeratorAuto, Users: []uuid.UUID{*promoted}})
	}); ok {
		if deleted {
			slog.InfoContext(r.Context(), "chat group deleted (last member left)", "tenant", t.ID, "by", p.UserID, "conversation", chi.URLParam(r, "id"))
		}
		writeJSON(w, 200, map[string]any{"ok": true, "deleted": deleted})
	}
}

// chatGroupRole: PUT /api/chat/{id}/members/{userId}/role {moderator} → {ok} (moderators): appoint (max. 4) or
// withdraw a moderator (at least one stays; the caller may step down when another moderator remains).
func (s *Server) chatGroupRole(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	target, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var in struct {
		Moderator *bool `json:"moderator"`
	}
	if err := decode(r, &in); err != nil || in.Moderator == nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if _, ok := s.chatGroupTx(w, r, true, func(tx pgx.Tx, conv store.ChatConv, e *chatGroupEffects) error {
		ms, err := store.ChatGroupMembers(r.Context(), tx, conv.ID)
		if err != nil {
			return err
		}
		mods, cur := 0, ""
		for _, m := range ms {
			if m.Role == store.ChatModerator {
				mods++
			}
			if m.UserID == target {
				cur = m.Role
			}
		}
		if cur == "" {
			return store.ErrNotFound
		}
		want := store.ChatMember
		ev := store.ChatEvModeratorOff
		if *in.Moderator {
			want, ev = store.ChatModerator, store.ChatEvModerator
		}
		if cur == want {
			return nil
		}
		if want == store.ChatModerator && mods >= chatGroupMaxModerator {
			return errChatModeratorMax
		}
		if want == store.ChatMember && mods <= 1 {
			return errChatLastModerator
		}
		if err := store.SetChatRole(r.Context(), tx, conv.ID, target, want); err != nil {
			return err
		}
		return s.chatGroupSystem(r.Context(), tx, t, e, p.UserID, store.ChatSystemEvent{Type: ev, Users: []uuid.UUID{target}})
	}); ok {
		writeJSON(w, 200, map[string]any{"ok": true})
	}
}
