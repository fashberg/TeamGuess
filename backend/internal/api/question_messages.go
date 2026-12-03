package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// ---- Moderation messages to the creator of a player question (store/question_messages.go) ----
//
// Staff (moderators + admins) attach a message to a question with a creator – together with approving or
// rejecting it (the same transition as POST /api/admin/questions/{id}/status) or as a plain comment. The creator
// sees unread threads after login (/api/me questionMessages + GET /api/me/question-messages), answers, deactivates
// the question or dismisses the message; editing the question (PUT /api/questions/{id}) adds an "edited" message
// to an existing thread and sends the question through moderation again like every edit.

const questionRepliesPerDay = 30 // creator replies per person and day

func questionIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_id")
		return uuid.Nil, false
	}
	return id, true
}

// viewerQuestionLang: language for question texts shown to the viewer – the tenant's only question language, else
// the viewer's locale setting, else the request language.
func viewerQuestionLang(r *http.Request, t store.Tenant, locale string) string {
	if l := t.Settings.QuestionLang(); l != "" {
		return l
	}
	if locale == "de" || locale == "en" {
		return locale
	}
	return langOf(r)
}

// adminQuestionMessages: GET /api/admin/questions/{id}/messages – the thread with the creator (marks the creator's
// messages as read by staff).
func (s *Server) adminQuestionMessages(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, ok := questionIDParam(w, r)
	if !ok {
		return
	}
	var q store.Question
	var msgs []store.ThreadMessage
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if q, e = store.GetQuestion(r.Context(), tx, id); e != nil {
			return e
		}
		if msgs, e = store.ListQuestionMessages(r.Context(), tx, id); e != nil {
			return e
		}
		_, e = store.MarkQuestionMessagesRead(r.Context(), tx, id, store.ReportMsgPlayer)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"questionId": id, "creatorId": q.CreatorID, "status": q.Status,
		"state": store.QuestionThreadState(msgs), "messages": msgs})
}

// adminPostQuestionMessage: POST /api/admin/questions/{id}/messages {body, action?: approve|reject|comment} – message
// to the creator; approve/reject apply the moderation transition in the same transaction.
func (s *Server) adminPostQuestionMessage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, ok := questionIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Body   string `json:"body"`
		Action string `json:"action"`
	}
	if err := decode(r, &in); err != nil || !oneOf(in.Action, "", "comment", "approve", "reject") {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	body, ok := cleanMessageBody(w, in.Body)
	if !ok {
		return
	}
	kind := store.ReportMsgMessage
	switch in.Action {
	case "approve":
		kind = store.QuestionMsgApproved
	case "reject":
		kind = store.QuestionMsgRejected
	}
	if body == "" && kind == store.ReportMsgMessage {
		writeErr(w, http.StatusBadRequest, "body_required")
		return
	}
	if body == "" && kind == store.QuestionMsgRejected { // every rejection comes with a reason
		writeErr(w, http.StatusBadRequest, "reason_required")
		return
	}
	p := principal(r)
	var msg store.ThreadMessage
	var unread int
	store1 := func(tx pgx.Tx, q store.Question) error {
		to := store.QuestionRecipient(q) // creator, or the suggester of a company/family question suggestion
		if to == uuid.Nil {              // admin company question: nobody to write to
			return httpErr{status: http.StatusConflict, code: "no_creator"}
		}
		var e error
		if msg, e = store.InsertQuestionMessage(r.Context(), tx, t.ID, id, p.UserID, store.ReportMsgStaff, body, kind); e != nil {
			return e
		}
		if _, e = store.MarkQuestionMessagesRead(r.Context(), tx, id, store.ReportMsgPlayer); e != nil {
			return e
		}
		unread, e = store.CountCreatorUnreadThreads(r.Context(), tx, to)
		return e
	}
	var q store.Question
	var err error
	switch in.Action {
	case "approve":
		q, err = s.moderateQuestion(r.Context(), t, id, "active", "", p.UserID, store1)
	case "reject":
		q, err = s.moderateQuestion(r.Context(), t, id, "rejected", "admin", p.UserID, store1)
	default:
		err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
			var e error
			if q, e = store.GetQuestion(r.Context(), tx, id); e != nil {
				return e
			}
			return store1(tx, q)
		})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := q.Status
	switch in.Action {
	case "approve":
		status = "active"
	case "reject":
		status = "rejected"
	}
	slog.InfoContext(r.Context(), "audit: question message", "tenant", t.ID, "question", id, "action", kind, "by", p.UserID,
		"user", store.QuestionRecipient(q))
	s.Hub.ToUser(r.Context(), store.QuestionRecipient(q), realtimeEvent("question_message", map[string]any{"questionId": id, "questionMessages": unread}))
	writeJSON(w, 200, map[string]any{"message": msg, "status": status})
}

// ---- Creator side ----

type creatorThreadQuestion struct {
	Text         string  `json:"text"` // in the creator's language
	TextDe       *string `json:"textDe"`
	TextEn       *string `json:"textEn"`
	Status       string  `json:"status"` // pending | review | active | deactivated | rejected
	StatusReason *string `json:"statusReason"`
}

type creatorThread struct {
	QuestionID uuid.UUID `json:"questionId"`
	// Suggestion: a company/family question suggestion of the person (no editing or deactivating by them)
	Suggestion bool                  `json:"suggestion,omitempty"`
	Question   creatorThreadQuestion `json:"question"`
	Messages   []store.ThreadMessage `json:"messages"`
}

// myQuestionMessages: GET /api/me/question-messages – own questions with unread staff messages (whole threads).
func (s *Server) myQuestionMessages(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var threads []store.CreatorThread
	var settings store.UserSettings
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if settings, e = store.GetSettings(r.Context(), tx, p.UserID, t.ID); e != nil {
			return e
		}
		threads, e = store.CreatorUnreadThreads(r.Context(), tx, p.UserID)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lang := viewerQuestionLang(r, t, settings.Locale)
	out := make([]creatorThread, 0, len(threads))
	for _, th := range threads {
		q := th.Question
		out = append(out, creatorThread{QuestionID: q.ID, Suggestion: q.Category == game.CategoryCompany, Messages: th.Messages, Question: creatorThreadQuestion{
			Text: store.PickLang(deref(q.TextDe), deref(q.TextEn), lang), TextDe: q.TextDe, TextEn: q.TextEn,
			Status: q.Status, StatusReason: q.StatusReason}})
	}
	writeJSON(w, 200, out)
}

var errQuestionThreadNotFound = httpErr{status: http.StatusNotFound, code: "not_found"}

// ownQuestionThread loads the caller's question that has at least one staff message (else 404).
func ownQuestionThread(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (store.Question, []store.ThreadMessage, error) {
	q, err := store.GetQuestion(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && store.QuestionRecipient(q) != userID) {
		return q, nil, errQuestionThreadNotFound
	}
	if err != nil {
		return q, nil, err
	}
	msgs, err := store.ListQuestionMessages(ctx, tx, id)
	if err != nil {
		return q, nil, err
	}
	if !store.HasStaffMessage(msgs) {
		return q, nil, errQuestionThreadNotFound // creators can't start a conversation
	}
	return q, msgs, nil
}

// myQuestionReply: POST /api/me/question-messages/{id} {body?, action?: "deactivate"} – the creator's answer and/or
// deactivation of the question; marks the staff messages as read and notifies staff.
func (s *Server) myQuestionReply(w http.ResponseWriter, r *http.Request) {
	id, ok := questionIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Body   string `json:"body"`
		Action string `json:"action"`
	}
	if err := decode(r, &in); err != nil || !oneOf(in.Action, "", "deactivate") {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	body, ok := cleanMessageBody(w, in.Body)
	if !ok {
		return
	}
	if body == "" && in.Action == "" {
		writeErr(w, http.StatusBadRequest, "body_required")
		return
	}
	kind := store.ReportMsgMessage
	if in.Action == "deactivate" {
		kind = store.QuestionMsgDeactivated
	}
	p, t := principal(r), tenantFrom(r.Context())
	if s.limit(r.Context(), "qreply:"+p.UserID.String(), questionRepliesPerDay, 24*time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var msg store.ThreadMessage
	var status string
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		q, _, e := ownQuestionThread(r.Context(), tx, p.UserID, id)
		if e != nil {
			return e
		}
		status = q.Status
		if in.Action == "deactivate" && q.Category == game.CategoryCompany { // suggestions belong to the tenant
			return httpErr{status: http.StatusConflict, code: "not_deactivatable"}
		}
		if in.Action == "deactivate" {
			changed, e := store.DeactivateOwnQuestion(r.Context(), tx, id)
			if e != nil {
				return e
			}
			if !changed && q.Status != "deactivated" { // rejected questions can't be deactivated
				return httpErr{status: http.StatusConflict, code: "not_deactivatable"}
			}
			status = "deactivated"
		}
		if msg, e = store.InsertQuestionMessage(r.Context(), tx, t.ID, id, p.UserID, store.ReportMsgPlayer, body, kind); e != nil {
			return e
		}
		_, e = store.MarkQuestionMessagesRead(r.Context(), tx, id, store.ReportMsgStaff)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Action == "deactivate" {
		slog.InfoContext(r.Context(), "question deactivated by its creator", "tenant", t.ID, "question", id)
		s.Hub.ToUser(r.Context(), p.UserID, realtimeEvent("question_status",
			map[string]any{"questionId": id, "status": "deactivated", "reason": "creator"}))
	}
	s.notifyQuestionReply(r.Context(), t, id, kind)
	writeJSON(w, 200, map[string]any{"message": msg, "status": status, "state": store.QuestionThreadState([]store.ThreadMessage{msg})})
}

// myQuestionRead: POST /api/me/question-messages/{id}/read – dismiss: mark the staff messages as read.
func (s *Server) myQuestionRead(w http.ResponseWriter, r *http.Request) {
	id, ok := questionIDParam(w, r)
	if !ok {
		return
	}
	p, t := principal(r), tenantFrom(r.Context())
	var n int64
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if _, _, e := ownQuestionThread(r.Context(), tx, p.UserID, id); e != nil {
			return e
		}
		var e error
		n, e = store.MarkQuestionMessagesRead(r.Context(), tx, id, store.ReportMsgStaff)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "marked": n})
}

// questionEdited: the creator edited their question → if staff wrote about it, store an "edited" message in the
// thread (the staff messages count as read) and notify staff. Errors are only logged (the edit is saved).
func (s *Server) questionEdited(ctx context.Context, t store.Tenant, userID, id uuid.UUID) {
	added := false
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		msgs, err := store.ListQuestionMessages(ctx, tx, id)
		if err != nil || !store.HasStaffMessage(msgs) {
			return err
		}
		if _, err = store.InsertQuestionMessage(ctx, tx, t.ID, id, userID, store.ReportMsgPlayer, "", store.QuestionMsgEdited); err != nil {
			return err
		}
		added = true
		_, err = store.MarkQuestionMessagesRead(ctx, tx, id, store.ReportMsgStaff)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "question thread: edited message", "tenant", t.ID, "question", id, "err", err)
		return
	}
	if added {
		s.notifyQuestionReply(ctx, t, id, store.QuestionMsgEdited)
	}
}

// notifyQuestionReply: realtime event question_reply to the tenant's moderators/admins.
func (s *Server) notifyQuestionReply(ctx context.Context, t store.Tenant, id uuid.UUID, kind string) {
	var staff []store.StaffRecipient
	if err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var e error
		staff, e = store.StaffRecipients(ctx, tx)
		return e
	}); err != nil {
		slog.WarnContext(ctx, "question reply notification: staff", "tenant", t.ID, "err", err)
		return
	}
	ev := realtimeEvent("question_reply", map[string]any{"questionId": id, "kind": kind})
	for _, u := range staff {
		s.Hub.ToUser(ctx, u.ID, ev)
	}
}
