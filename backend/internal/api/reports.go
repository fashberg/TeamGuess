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

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// ---- Question reports (game.ReportQuestion) ----

const (
	reportsPerDay     = 20        // reports per person and day
	reportMailEvery   = time.Hour // at most one email per question and hour
	reportMailTimeout = 30 * time.Second
)

// gameReport: POST /api/game/instance/{id}/report {reason, comment} – report an own answered question.
func (s *Server) gameReport(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var in struct {
		Reason  string `json:"reason"`
		Comment string `json:"comment"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	in.Comment = strings.TrimSpace(in.Comment)
	switch {
	case !oneOf(in.Reason, game.ReportReasons...):
		writeErr(w, 400, "bad_reason")
		return
	case in.Reason == "other" && in.Comment == "":
		writeErr(w, 400, "comment_required")
		return
	case utf8.RuneCountInString(in.Comment) > game.ReportCommentMax:
		writeErr(w, 400, "comment_too_long")
		return
	}
	p := principal(r)
	if s.limit(r.Context(), "report:"+p.UserID.String(), reportsPerDay, 24*time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	tenant := tenantFrom(r.Context())
	out, err := s.Engine.ReportQuestion(r.Context(), tenant, p.UserID, id, in.Reason, in.Comment)
	switch {
	case errors.Is(err, store.ErrAlreadyReported):
		writeErr(w, http.StatusConflict, "already_reported")
		return
	case errors.Is(err, game.ErrNotAnswered):
		writeErr(w, http.StatusConflict, "not_answered")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: question reported", "tenant", tenant.ID, "key", out.Key, "reason", in.Reason,
		"inAnswer", out.ReporterInAnswer, "offline", out.Offline)
	if out.TookOffline && out.Creator != uuid.Nil {
		s.Hub.ToUser(r.Context(), out.Creator, realtimeEvent("question_status",
			map[string]any{"questionId": out.QuestionID, "status": "deactivated", "reason": "reported"}))
	}
	s.notifyReport(r.Context(), tenant, out, in.Reason, in.Comment)
	writeJSON(w, 200, map[string]any{"ok": true, "offline": out.Offline})
}

// notifyReport: realtime event to all moderators/admins of the tenant and an email to those with an address
// (throttled per question); sending runs in the background.
func (s *Server) notifyReport(ctx context.Context, tenant store.Tenant, out *game.ReportOutcome, reason, comment string) {
	var staff []store.StaffRecipient
	if err := s.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var e error
		staff, e = store.StaffRecipients(ctx, tx)
		return e
	}); err != nil {
		slog.WarnContext(ctx, "report notification: staff", "tenant", tenant.ID, "err", err)
		return
	}
	if tenant.FamilyVisibilityOn() { // family visibility filter: moderators only hear about questions they can see
		kept := staff[:0]
		for _, u := range staff {
			if s.reportKeyVisible(ctx, tenant, u.ID, out.Key) {
				kept = append(kept, u)
			}
		}
		staff = kept
	}
	ev := realtimeEvent("question_report", map[string]any{"key": out.Key, "kind": out.Kind, "offline": out.Offline, "reason": reason})
	for _, u := range staff {
		s.Hub.ToUser(ctx, u.ID, ev)
	}
	if s.Mailer == nil || len(staff) == 0 || tenant.Settings.Demo || s.limit(ctx, "rpmail:"+tenant.ID.String()+":"+out.Key, 1, reportMailEvery) {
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
		qlang := lang // question text: the tenant's question language if it has only one
		if l := tenant.Settings.QuestionLang(); l != "" {
			qlang = l
		}
		text := store.PickLang(out.TextDe, out.TextEn, qlang)
		msgs = append(msgs, mailer.QuestionReport{Lang: lang, TenantName: tenant.Name, Question: text, Kind: out.Kind,
			Reason: reason, Comment: comment, ReporterName: out.ReporterName, Offline: out.Offline, Link: link, Family: tenant.IsFamily()}.Message(u.Email))
	}
	go func() { // the report is stored either way; a mail failure is only logged
		ctx, cancel := context.WithTimeout(context.Background(), reportMailTimeout)
		defer cancel()
		for _, m := range msgs {
			if err := s.Mailer.Send(ctx, m); err != nil {
				slog.WarnContext(ctx, "report notification failed", "tenant", tenant.ID, "err", err)
				return
			}
		}
	}()
}

// reportKeyVisible: the open or resolved reports of key are about persons userID may see (visibility filter; admins
// always). Errors count as not visible.
func (s *Server) reportKeyVisible(ctx context.Context, t store.Tenant, userID uuid.UUID, key string) bool {
	visible := false
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		dir, _, err := s.Engine.ViewerDirectory(ctx, tx, t, userID)
		if err != nil {
			return err
		}
		grp, err := store.ReportGroupByKey(ctx, tx, key)
		if err != nil {
			return err
		}
		visible, err = game.ReportGroupVisible(ctx, tx, dir, grp)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "report visibility", "tenant", t.ID, "err", err)
		return false
	}
	return visible
}

// adminReports: GET /api/admin/reports?status=open|resolved – reports grouped by question (moderators + admins).
func (s *Server) adminReports(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	resolved := r.URL.Query().Get("status") == "resolved"
	var groups []store.ReportGroup
	var open int
	p := principal(r)
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if groups, e = store.ListReportGroups(r.Context(), tx, resolved, 500); e != nil {
			return e
		}
		if t.FamilyVisibilityOn() && !store.IsAdminRole(p.Role) {
			// family visibility filter: moderators only see reports about questions whose persons they can see
			if groups, e = s.Engine.FilterReportGroups(r.Context(), tx, t, p.UserID, groups); e != nil {
				return e
			}
			openGroups, e := store.ListReportGroups(r.Context(), tx, false, 500)
			if e != nil {
				return e
			}
			openGroups, e = s.Engine.FilterReportGroups(r.Context(), tx, t, p.UserID, openGroups)
			open = len(openGroups)
			return e
		}
		open, e = store.OpenReportKeys(r.Context(), tx)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for gi := range groups { // what each report's answer cost the reporter (refunded if it turns out justified)
		for ri := range groups[gi].Reports {
			rr := &groups[gi].Reports[ri]
			rr.LostPointsView, rr.LostEstimated = game.ReportLostPoints(rr.ReportLoss)
		}
	}
	writeJSON(w, 200, map[string]any{"groups": groups, "openCount": open})
}

// adminResolveReports: POST /api/admin/reports/resolve {key, action: dismiss|confirm, justified?}.
// justified: the reporters were right → each open report's reporter gets the lost points back + the finder's fee
// (default false: points are only granted on purpose; dismiss + justified = a bug that has been fixed).
func (s *Server) adminResolveReports(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Key       string `json:"key"`
		Action    string `json:"action"`
		Justified *bool  `json:"justified"`
	}
	if err := decode(r, &in); err != nil || in.Key == "" || !oneOf(in.Action, "dismiss", "confirm") {
		writeErr(w, 400, "bad_request")
		return
	}
	if p := principal(r); t.FamilyVisibilityOn() && !store.IsAdminRole(p.Role) && !s.reportKeyVisible(r.Context(), t, p.UserID, in.Key) {
		writeErr(w, http.StatusNotFound, "not_found") // family visibility filter: outside the moderator's view
		return
	}
	justified := in.Justified != nil && *in.Justified
	res, err := s.Engine.ResolveReports(r.Context(), t, in.Key, in.Action, principal(r).UserID, justified)
	if errors.Is(err, game.ErrNoOpenReports) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: question reports resolved", "tenant", t.ID, "key", in.Key, "action", in.Action, "by", principal(r).UserID,
		"reports", res.Resolved, "changed", res.Changed, "justified", justified)
	rewarded := 0
	for _, rw := range res.Rewards {
		rewarded += rw.Total()
		slog.InfoContext(r.Context(), "audit: report reward credited", "critical", true, "tenant", t.ID.String(), "key", in.Key,
			"report", rw.ReportID, "by", principal(r).UserID, "user", rw.UserID, "points", rw.Total(), "refund", rw.Refund,
			"finder", rw.Finder)
	}
	if res.Changed && res.Creator != uuid.Nil {
		status, reason := "active", ""
		if res.Offline {
			status, reason = "deactivated", "reported"
		}
		s.Hub.ToUser(r.Context(), res.Creator, realtimeEvent("question_status",
			map[string]any{"questionId": strings.TrimPrefix(in.Key, "q:"), "status": status, "reason": reason}))
	}
	writeJSON(w, 200, map[string]any{"ok": true, "offline": res.Offline, "justified": justified,
		"rewarded": len(res.Rewards), "rewardPoints": rewarded})
}
