package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// ---- Conversation on question reports (store/report_messages.go) ----
//
// Staff (moderators + admins) write to the reporter of a report; the reporter sees unread threads after login
// (/api/me reportMessages + GET /api/me/report-messages) and answers with text and/or an outcome
// (resolved | still_broken). A "resolved" reply closes the thread until staff writes again; the staff verdict on
// the question (dismiss/confirm, /api/admin/reports/resolve) stays a separate decision.

const (
	reportRepliesPerDay = 30 // player replies per person and day
	reportReplyMailGap  = time.Hour
)

var errThreadNotFound = httpErr{status: http.StatusNotFound, code: "not_found"}

func reportIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "reportId"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return uuid.Nil, false
	}
	return id, true
}

// cleanMessageBody trims the body and checks the length ("" allowed – the caller decides whether it is required).
func cleanMessageBody(w http.ResponseWriter, body string) (string, bool) {
	body = strings.TrimSpace(body)
	if utf8.RuneCountInString(body) > store.ReportMessageMax {
		writeErr(w, http.StatusBadRequest, "body_too_long")
		return "", false
	}
	return body, true
}

// staffReport loads a report for a staff endpoint (family visibility filter for moderators → 404).
func (s *Server) staffReport(w http.ResponseWriter, r *http.Request, t store.Tenant, id uuid.UUID) (store.ReportBrief, bool) {
	var rep store.ReportBrief
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		rep, e = store.GetReportBrief(r.Context(), tx, id)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return rep, false
	}
	if p := principal(r); t.FamilyVisibilityOn() && !store.IsAdminRole(p.Role) && !s.reportKeyVisible(r.Context(), t, p.UserID, rep.Key) {
		writeErr(w, http.StatusNotFound, "not_found")
		return rep, false
	}
	return rep, true
}

// adminReportMessages: GET /api/admin/reports/{reportId}/messages – the thread with the reporter (marks the
// reporter's messages as read by staff).
func (s *Server) adminReportMessages(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, ok := reportIDParam(w, r)
	if !ok {
		return
	}
	rep, ok := s.staffReport(w, r, t, id)
	if !ok {
		return
	}
	var msgs []store.ReportMessage
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if msgs, e = store.ListReportMessages(r.Context(), tx, id); e != nil {
			return e
		}
		_, e = store.MarkReportMessagesRead(r.Context(), tx, id, store.ReportMsgPlayer)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"reportId": id, "reporterId": rep.ReporterID, "status": rep.Status,
		"state": store.ThreadState(msgs), "messages": msgs})
}

// adminPostReportMessage: POST /api/admin/reports/{reportId}/messages {body} – staff message to the reporter.
func (s *Server) adminPostReportMessage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, ok := reportIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	body, ok := cleanMessageBody(w, in.Body)
	if !ok {
		return
	}
	if body == "" {
		writeErr(w, http.StatusBadRequest, "body_required")
		return
	}
	rep, ok := s.staffReport(w, r, t, id)
	if !ok {
		return
	}
	p := principal(r)
	var msg store.ReportMessage
	var unread int
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if msg, e = store.InsertReportMessage(r.Context(), tx, t.ID, id, p.UserID, store.ReportMsgStaff, body, store.ReportMsgMessage); e != nil {
			return e
		}
		// answering is reading: the reporter's earlier messages count as read by staff
		if _, e = store.MarkReportMessagesRead(r.Context(), tx, id, store.ReportMsgPlayer); e != nil {
			return e
		}
		unread, e = store.CountPlayerUnreadThreads(r.Context(), tx, rep.ReporterID)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: report reply", "tenant", t.ID, "report", id, "key", rep.Key, "by", p.UserID,
		"user", rep.ReporterID)
	s.Hub.ToUser(r.Context(), rep.ReporterID, realtimeEvent("report_message", map[string]any{"reportId": id, "reportMessages": unread}))
	writeJSON(w, 200, map[string]any{"message": msg})
}

// ---- Player side ----

type playerThreadQuestion struct {
	Text     string  `json:"text"` // in the player's language (tenant question language if it has only one)
	TextDe   string  `json:"textDe"`
	TextEn   string  `json:"textEn"`
	Kind     string  `json:"kind"`     // personalized | company | auto | special
	Template *string `json:"template"` // auto/special questions
}

type playerThread struct {
	ReportID   uuid.UUID             `json:"reportId"`
	Question   playerThreadQuestion  `json:"question"`
	ReportedAt time.Time             `json:"reportedAt"`
	Reason     string                `json:"reason"`
	Comment    string                `json:"comment"`
	Messages   []store.ReportMessage `json:"messages"`
	Reward     *threadReward         `json:"reward,omitempty"` // justified report: points credited (kind "reward" message)
}

// threadReward: points credited for a justified report (points = refund + finder).
type threadReward struct {
	Points int `json:"points"`
	Refund int `json:"refund"`
	Finder int `json:"finder"`
}

func rewardOf(rep store.ReportBrief) *threadReward {
	if rep.RewardPoints == nil {
		return nil
	}
	refund := 0
	if rep.RewardRefund != nil {
		refund = *rep.RewardRefund
	}
	return &threadReward{Points: *rep.RewardPoints, Refund: refund, Finder: *rep.RewardPoints - refund}
}

// myReportMessages: GET /api/me/report-messages – the caller's reports with unread staff messages (whole threads).
func (s *Server) myReportMessages(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var threads []store.PlayerThread
	var settings store.UserSettings
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if settings, e = store.GetSettings(r.Context(), tx, p.UserID, t.ID); e != nil {
			return e
		}
		threads, e = store.PlayerUnreadThreads(r.Context(), tx, p.UserID)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lang := settings.Locale
	if lang != "de" && lang != "en" {
		lang = langOf(r)
	}
	if l := t.Settings.QuestionLang(); l != "" {
		lang = l
	}
	out := make([]playerThread, 0, len(threads))
	for _, th := range threads {
		rep := th.Report
		out = append(out, playerThread{ReportID: rep.ID, ReportedAt: rep.CreatedAt, Reason: rep.Reason, Comment: rep.Comment,
			Messages: th.Messages, Reward: rewardOf(rep), Question: playerThreadQuestion{Text: store.PickLang(rep.TextDe, rep.TextEn, lang),
				TextDe: rep.TextDe, TextEn: rep.TextEn, Kind: rep.Kind, Template: rep.Template}})
	}
	writeJSON(w, 200, out)
}

// ownReportThread loads the caller's report that has at least one staff message (else errThreadNotFound).
func ownReportThread(ctx context.Context, tx pgx.Tx, userID, id uuid.UUID) (store.ReportBrief, []store.ReportMessage, error) {
	rep, err := store.GetReportBrief(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && rep.ReporterID != userID) {
		return rep, nil, errThreadNotFound
	}
	if err != nil {
		return rep, nil, err
	}
	msgs, err := store.ListReportMessages(ctx, tx, id)
	if err != nil {
		return rep, nil, err
	}
	for _, m := range msgs {
		if m.AuthorRole == store.ReportMsgStaff {
			return rep, msgs, nil
		}
	}
	return rep, nil, errThreadNotFound // players can't start a conversation
}

// myReportReply: POST /api/me/report-messages/{reportId} {body?, outcome?: resolved|still_broken} – the reporter's
// answer; marks the staff messages as read and notifies staff.
func (s *Server) myReportReply(w http.ResponseWriter, r *http.Request) {
	id, ok := reportIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Body    string `json:"body"`
		Outcome string `json:"outcome"`
	}
	if err := decode(r, &in); err != nil || !oneOf(in.Outcome, "", store.ReportMsgResolved, store.ReportMsgStillBroken) {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	body, ok := cleanMessageBody(w, in.Body)
	if !ok {
		return
	}
	if body == "" && in.Outcome == "" {
		writeErr(w, http.StatusBadRequest, "body_required")
		return
	}
	kind := in.Outcome
	if kind == "" {
		kind = store.ReportMsgMessage
	}
	p, t := principal(r), tenantFrom(r.Context())
	if s.limit(r.Context(), "reportreply:"+p.UserID.String(), reportRepliesPerDay, 24*time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var rep store.ReportBrief
	var msg store.ReportMessage
	var reporterName string
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var msgs []store.ReportMessage
		var e error
		if rep, msgs, e = ownReportThread(r.Context(), tx, p.UserID, id); e != nil {
			return e
		}
		if store.ThreadState(msgs) == store.ThreadResolved {
			return httpErr{status: http.StatusConflict, code: "thread_closed"}
		}
		if msg, e = store.InsertReportMessage(r.Context(), tx, t.ID, id, p.UserID, store.ReportMsgPlayer, body, kind); e != nil {
			return e
		}
		if _, e = store.MarkReportMessagesRead(r.Context(), tx, id, store.ReportMsgStaff); e != nil {
			return e
		}
		u, e := store.GetUser(r.Context(), tx, p.UserID)
		reporterName = u.DisplayName
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "report thread: reporter replied", "tenant", t.ID, "report", id, "kind", kind)
	s.notifyReportReply(r.Context(), t, rep, reporterName, kind, body)
	writeJSON(w, 200, map[string]any{"message": msg, "state": stateAfter(kind)})
}

// stateAfter: thread state after a player message of the given kind.
func stateAfter(kind string) string {
	switch kind {
	case store.ReportMsgResolved:
		return store.ThreadResolved
	case store.ReportMsgStillBroken:
		return store.ThreadStillBroken
	}
	return store.ThreadWaitingStaff
}

// myReportRead: POST /api/me/report-messages/{reportId}/read – dismiss: mark the staff messages as read.
func (s *Server) myReportRead(w http.ResponseWriter, r *http.Request) {
	id, ok := reportIDParam(w, r)
	if !ok {
		return
	}
	p, t := principal(r), tenantFrom(r.Context())
	var n int64
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if _, _, e := ownReportThread(r.Context(), tx, p.UserID, id); e != nil {
			return e
		}
		var e error
		n, e = store.MarkReportMessagesRead(r.Context(), tx, id, store.ReportMsgStaff)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "marked": n})
}

// notifyReportReply: realtime event to the moderators/admins (family visibility filter like notifyReport) and an
// email to those with an address (throttled per report); sending runs in the background.
func (s *Server) notifyReportReply(ctx context.Context, tenant store.Tenant, rep store.ReportBrief, reporterName, kind, body string) {
	var staff []store.StaffRecipient
	if err := s.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var e error
		staff, e = store.StaffRecipients(ctx, tx)
		return e
	}); err != nil {
		slog.WarnContext(ctx, "report reply notification: staff", "tenant", tenant.ID, "err", err)
		return
	}
	if tenant.FamilyVisibilityOn() {
		kept := staff[:0]
		for _, u := range staff {
			if s.reportKeyVisible(ctx, tenant, u.ID, rep.Key) {
				kept = append(kept, u)
			}
		}
		staff = kept
	}
	ev := realtimeEvent("report_reply", map[string]any{"reportId": rep.ID, "key": rep.Key, "kind": kind})
	for _, u := range staff {
		s.Hub.ToUser(ctx, u.ID, ev)
	}
	if s.Mailer == nil || len(staff) == 0 || tenant.Settings.Demo || s.limit(ctx, "rrmail:"+tenant.ID.String()+":"+rep.ID.String(), 1, reportReplyMailGap) {
		return
	}
	link := s.tenantURL(tenant.Slug) + "/admin/reports"
	var msgs []mailer.Message
	for _, u := range staff {
		if !store.HasMailbox(u.Email) {
			continue
		}
		lang := "de"
		if u.Locale == "en" {
			lang = "en"
		}
		qlang := lang
		if l := tenant.Settings.QuestionLang(); l != "" {
			qlang = l
		}
		msgs = append(msgs, mailer.ReportReply{Lang: lang, TenantName: tenant.Name, Question: store.PickLang(rep.TextDe, rep.TextEn, qlang),
			ReporterName: reporterName, Outcome: kind, Body: body, Link: link}.Message(u.Email))
	}
	bg := logs.Detach(ctx)
	go func() { // the reply is stored either way; a mail failure is only logged
		ctx, cancel := context.WithTimeout(bg, reportMailTimeout)
		defer cancel()
		for _, m := range msgs {
			if err := s.Mailer.Send(ctx, m); err != nil {
				slog.WarnContext(ctx, "report reply notification failed", "tenant", tenant.ID, "err", err)
				return
			}
		}
	}()
}
