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

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family: questions "about someone else" (game/about_other.go), suggestion editing, conversion ----

// questionSubject: the resolved subject of an "about someone else" question for the creator's views.
type questionSubject struct {
	PersonID uuid.UUID `json:"personId"`
	Name     string    `json:"name"`
	Photo    *string   `json:"photo"`
	HasLogin bool      `json:"hasLogin"`
}

// subjectsOf resolves the subjects of the listed questions from the viewer's family directory (nil entries for
// questions without subject; a subject outside the view keeps only its id).
func (s *Server) subjectsOf(ctx context.Context, tx pgx.Tx, t store.Tenant, viewer uuid.UUID, qs []store.Question) (map[uuid.UUID]*questionSubject, error) {
	out := map[uuid.UUID]*questionSubject{}
	need := false
	for _, q := range qs {
		need = need || q.SubjectPersonID != nil
	}
	if !need || !t.IsFamily() {
		return out, nil
	}
	dir, _, err := s.Engine.ViewerDirectory(ctx, tx, t, viewer)
	if err != nil {
		return nil, err
	}
	for _, q := range qs {
		if q.SubjectPersonID == nil {
			continue
		}
		sub := &questionSubject{PersonID: *q.SubjectPersonID}
		if e := dir.Any(*q.SubjectPersonID); e != nil {
			sub.Name, sub.Photo = e.Name, e.PhotoKey
		}
		if dir.IsFamily() {
			if p := dir.Family().Persons[*q.SubjectPersonID]; p != nil {
				sub.HasLogin = p.UserID != nil
			}
		}
		out[q.ID] = sub
	}
	return out, nil
}

// myQuestionsAboutMe: GET /api/me/questions-about-me – questions others asked about me (family; {questions: []}).
func (s *Server) myQuestionsAboutMe(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	list, err := s.Engine.QuestionsAboutMe(r.Context(), t, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	open := 0
	for _, q := range list {
		if q.Status == game.SubjectOpen && q.QuestionStatus == "active" {
			open++
		}
	}
	writeJSON(w, 200, map[string]any{"questions": list, "open": open})
}

// decideQuestionAboutMe: POST /api/me/questions-about-me/{id} {action: accept|reject, reason?}.
func (s *Server) decideQuestionAboutMe(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil || (in.Action != "accept" && in.Action != "reject") {
		writeErr(w, 400, "bad_request")
		return
	}
	accept := in.Action == "accept"
	q, err := s.Engine.DecideAboutMe(r.Context(), t, p.UserID, id, accept, in.Reason)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := game.SubjectAccepted
	if !accept {
		status = game.SubjectRejected
		slog.InfoContext(r.Context(), "audit: question about someone else rejected by the subject", "tenant", t.ID,
			"question", id, "by", p.UserID, "user", q.CreatorID, "withReason", strings.TrimSpace(in.Reason) != "")
	} else {
		slog.InfoContext(r.Context(), "question about someone else accepted by the subject", "tenant", t.ID, "question", id,
			"by", p.UserID)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": status})
}

// detectSubject: POST /api/questions/detect-subject {text, lang?, options?} – family editors: is the general
// question / family question suggestion really about one person? Rate-limited and charged like the translation preview.
func (s *Server) detectSubject(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	if !t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return
	}
	var in struct {
		Text    string   `json:"text"`
		Lang    string   `json:"lang"`
		Options []string `json:"options"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if n := utf8.RuneCountInString(in.Text); n == 0 || n > ai.MaxTranslateInput {
		writeErr(w, 400, "text_length")
		return
	}
	var opts []string
	for _, o := range in.Options {
		if o = strings.TrimSpace(o); o != "" && len(opts) < 6 && utf8.RuneCountInString(o) <= 80 {
			opts = append(opts, o)
		}
	}
	key := "ds:" + p.UserID.String() + ":" + time.Now().Format("2006010215")
	if n, _ := s.RDB.Incr(r.Context(), key).Result(); n == 1 {
		s.RDB.Expire(r.Context(), key, time.Hour)
	} else if n > 60 {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	settings := s.Engine.AISettings(r.Context(), t)
	if !settings.Enabled {
		writeErr(w, http.StatusServiceUnavailable, "ai_disabled")
		return
	}
	provider, err := s.Engine.Provider(settings.Fast()) // editor preflight: fast model (if configured)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "ai_unavailable")
		return
	}
	refund, err := s.Engine.ChargeAI(r.Context(), t, settings, p.UserID)
	if s.writeAIQuotaErr(w, err) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.Engine.DetectSubject(ctx, t, p.UserID, provider, settings.Hints, in.Text, opts)
	if err != nil {
		refund() // failed calls don't count
		if errors.Is(err, game.ErrNotFamily) {
			s.fail(w, r, err)
			return
		}
		slog.WarnContext(r.Context(), "detect subject", "err", err)
		writeErr(w, http.StatusBadGateway, "detect_failed")
		return
	}
	writeJSON(w, 200, res)
}

// writeAIQuotaErr answers an exhausted AI quota like the translation preview (false: no quota error).
func (s *Server) writeAIQuotaErr(w http.ResponseWriter, err error) bool {
	var qe game.AIQuotaError
	switch {
	case !errors.As(err, &qe):
		return false
	case qe.Pool: // demo tenant: shared pool used up, no reset
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_pool_exhausted", "limit": qe.Limit})
	case qe.Monthly: // tenant's monthly plan quota used up (resets on the 1st)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_quota", "reason": "monthly", "limit": qe.Limit, "resetAt": qe.ResetAt})
	default:
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "ai_quota", "limit": qe.Limit, "resetAt": qe.ResetAt})
	}
	return true
}

// updateMySuggestion: PUT /api/company-questions/mine/{id} – the suggester edits a family question suggestion (also an
// accepted one); it goes through the family AI moderation again.
func (s *Server) updateMySuggestion(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in game.CompanyInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	before, err := s.Engine.UpdateSuggestion(r.Context(), t, p.UserID, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	prev := ""
	if before.SuggestionStatus != nil {
		prev = *before.SuggestionStatus
	}
	slog.InfoContext(r.Context(), "audit: family question suggestion edited by the suggester", "tenant", t.ID, "question", id,
		"by", p.UserID, "prevStatus", before.Status, "prevSuggestionStatus", prev)
	s.questionEdited(r.Context(), t, p.UserID, id) // moderation thread: "edited" message + staff notification
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: t.ID, QuestionID: id},
		"mod:"+id.String()+":suggest-edit:"+time.Now().Format("20060102150405.000"), time.Time{})
	writeJSON(w, 200, map[string]any{"id": id, "status": "pending"})
}

// adminConvertCompanyQuestion: POST /api/admin/company-questions/{id}/convert[?preview=1] {subjectPersonId?} – staff
// turn a family question into an own question of the suggester (or themselves), keeping the original answers and the
// correct one (game/convert.go). subjectPersonId only matters for non-person answers: the person the question is about
// (→ "about someone else" mode 2; none → general). preview=1 returns the resulting question without writing anything.
func (s *Server) adminConvertCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		SubjectPersonID *uuid.UUID `json:"subjectPersonId"`
		Preview         bool       `json:"preview"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeErr(w, 400, "bad_request")
			return
		}
	}
	p := principal(r)
	if in.Preview || queryBool(r, "preview") {
		plan, err := s.Engine.PreviewConvertFamilyQuestion(r.Context(), t, p.UserID, id, in.SubjectPersonID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, 200, plan)
		return
	}
	res, err := s.Engine.ConvertFamilyQuestion(r.Context(), t, p.UserID, id, in.SubjectPersonID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: family question converted into an own question", "tenant", t.ID, "question", id,
		"newQuestion", res.QuestionID, "category", res.Category, "by", p.UserID, "user", res.OwnerID, "subject", res.SubjectID)
	writeJSON(w, 200, res)
}

// adminReconvertCompanyQuestion: POST /api/admin/company-questions/{id}/reconvert {preview?} – staff repair the own
// question a family question was converted into by the old rules (updated in place, game.ReconvertFamilyQuestion).
func (s *Server) adminReconvertCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	var in struct {
		Preview bool `json:"preview"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeErr(w, 400, "bad_request")
			return
		}
	}
	preview := in.Preview || queryBool(r, "preview")
	res, err := s.Engine.ReconvertFamilyQuestion(r.Context(), t, id, preview)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !preview && res.Unchanged != nil && !*res.Unchanged {
		p := principal(r)
		slog.InfoContext(r.Context(), "audit: converted family question repaired", "tenant", t.ID, "question", id,
			"derived", res.QuestionID, "prevCategory", res.PrevCategory, "category", res.Category, "subject", res.SubjectID,
			"user", res.OwnerID, "by", p.UserID, "critical", true)
	}
	writeJSON(w, 200, res)
}

// adminConvertedCompanyQuestions: GET /api/admin/company-questions/converted – converted family questions with their
// derived question and whether it follows the current conversion rules.
func (s *Server) adminConvertedCompanyQuestions(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	list, err := s.Engine.ListConvertedFamilyQuestions(r.Context(), t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"questions": list})
}

// queryBool: a truthy query parameter (1, true, yes).
func queryBool(r *http.Request, key string) bool {
	switch strings.ToLower(r.URL.Query().Get(key)) {
	case "1", "true", "yes":
		return true
	}
	return false
}
