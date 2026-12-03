package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/store"
)

// ---- Company questions (admin) ----

func (s *Server) adminCompanyQuestions(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	qs := r.URL.Query()
	f := store.CompanyQuestionFilter{Status: qs.Get("status"), Query: qs.Get("q"), Sort: qs.Get("sort")}
	f.Limit, _ = strconv.Atoi(qs.Get("limit"))
	f.Offset, _ = strconv.Atoi(qs.Get("offset"))
	switch qs.Get("dir") {
	case "asc":
		f.Desc = new(bool)
	case "desc":
		desc := true
		f.Desc = &desc
	}
	page, err := s.Engine.ListCompanyQuestionsPage(r.Context(), t.ID, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, page)
}

// adminCompanyQuestion: GET /api/admin/company-questions/{id}?tenant= – one question (any status) → {question}.
func (s *Server) adminCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	page, err := s.Engine.ListCompanyQuestionsPage(r.Context(), t.ID, store.CompanyQuestionFilter{ID: &id, Limit: 1})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(page.Questions) == 0 {
		writeErr(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, map[string]any{"question": page.Questions[0]})
}

// adminRestoreCompanyQuestion: POST /api/admin/company-questions/{id}/restore – a soft-deleted question comes back
// inactive.
func (s *Server) adminRestoreCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	s.companyDeletedAction(w, r, "restored", s.Engine.RestoreCompanyQuestion)
}

// adminPurgeCompanyQuestion: POST /api/admin/company-questions/{id}/purge – final delete of a soft-deleted question.
func (s *Server) adminPurgeCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	s.companyDeletedAction(w, r, "purged", s.Engine.PurgeCompanyQuestion)
}

func (s *Server) companyDeletedAction(w http.ResponseWriter, r *http.Request, what string,
	fn func(ctx context.Context, tenantID, id uuid.UUID) error) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if err := fn(r.Context(), t.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: company question "+what, "tenant", t.ID, "question", id, "by", principal(r).UserID,
		"critical", what == "purged")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// adminCompanyEditorOptions: GET /api/admin/company-questions/options?tenant= – pick lists of the managed tenant.
func (s *Server) adminCompanyEditorOptions(w http.ResponseWriter, r *http.Request) {
	if t, ok := s.adminTenant(w, r); ok {
		s.writeCompanyEditorOptions(w, r, t)
	}
}

// adminCompanyPeople: GET /api/admin/company-questions/people?tenant=&q=&answerType=
func (s *Server) adminCompanyPeople(w http.ResponseWriter, r *http.Request) {
	if t, ok := s.adminTenant(w, r); ok {
		s.writeCompanyPeople(w, r, t)
	}
}

// enqueueCompanyTranslation: translation as an admin action (doesn't count against the AI quota).
func (s *Server) enqueueCompanyTranslation(r *http.Request, tenantID, id uuid.UUID) {
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: tenantID, QuestionID: id, BypassQuota: true},
		"mod:"+id.String()+":company:"+time.Now().Format("150405.000"), time.Time{})
}

func (s *Server) adminCreateCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var in game.CompanyInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	id, err := s.Engine.CreateCompanyQuestion(r.Context(), t.ID, principal(r).UserID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.enqueueCompanyTranslation(r, t.ID, id)
	writeJSON(w, 201, map[string]any{"id": id, "status": "pending"})
}

func (s *Server) adminUpdateCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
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
	retranslate, err := s.Engine.UpdateCompanyQuestion(r.Context(), t.ID, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if retranslate {
		s.enqueueCompanyTranslation(r, t.ID, id)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "retranslate": retranslate})
}

func (s *Server) adminPatchCompanyQuestion(w http.ResponseWriter, r *http.Request) {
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
		Active *bool `json:"active"`
		Mature *bool `json:"mature"` // 14+ flag (family edition)
	}
	if err := decode(r, &in); err != nil || (in.Active == nil && in.Mature == nil) {
		writeErr(w, 400, "bad_request")
		return
	}
	if in.Mature != nil {
		if err := s.Engine.SetCompanyMature(r.Context(), t.ID, id, *in.Mature); err != nil {
			s.fail(w, r, err)
			return
		}
		if in.Active == nil {
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	if err := s.Engine.SetCompanyActive(r.Context(), t.ID, id, *in.Active); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Engine.ReviewSuggestion(r.Context(), t, id, principal(r).UserID, *in.Active) // suggestion: accept (points) or reject
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) adminDeleteCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	if err := s.Engine.DeleteCompanyQuestion(r.Context(), t.ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	// soft delete: restorable until purgeAt
	writeJSON(w, 200, map[string]any{"ok": true, "purgeAt": store.PurgeAt(time.Now())})
}
