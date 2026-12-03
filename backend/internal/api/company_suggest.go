package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/jobs"
	"github.com/teamguess/backend/internal/store"
)

// ---- Company question suggestions (players) ----

// suggestCompanyQuestion: POST /api/company-questions/suggest – same body as the admin editor.
// AI pre-check as a normal moderation (counts against the AI quota), followed by manual review.
func (s *Server) suggestCompanyQuestion(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	var in game.CompanyInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	id, err := s.Engine.SuggestCompanyQuestion(r.Context(), t.ID, principal(r).UserID, in)
	if errors.Is(err, game.ErrTooManySuggestions) {
		writeErr(w, http.StatusTooManyRequests, "too_many_suggestions")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Queue.Enqueue(r.Context(), jobs.KindModerate, jobs.TenantPayload{TenantID: t.ID, QuestionID: id},
		"mod:"+id.String()+":suggest:"+time.Now().Format("150405.000"), time.Time{})
	writeJSON(w, 201, map[string]any{"id": id, "status": "pending"})
}

// myCompanySuggestions: GET /api/company-questions/mine – summary (numbers); family tenants additionally list the
// suggestions themselves ("questions", admin list shape incl. resolved options, status incl. converted/convertedTo) for
// the my-questions page and the suggestion editor (company suggestions belong to the company: summary only).
func (s *Server) myCompanySuggestions(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	sum, err := s.Engine.MySuggestionSummary(r.Context(), t.ID, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !t.IsFamily() {
		writeJSON(w, 200, sum)
		return
	}
	list, err := s.Engine.MySuggestions(r.Context(), t, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"submitted": sum.Submitted, "accepted": sum.Accepted, "pending": sum.Pending,
		"rejected": sum.Rejected, "points": sum.Points, "questions": list})
}

// companyEditorOptions: GET /api/company-questions/options – departments, locations and short-code toggle for the editor.
func (s *Server) companyEditorOptions(w http.ResponseWriter, r *http.Request) {
	s.writeCompanyEditorOptions(w, r, tenantFrom(r.Context()))
}

// companyPeople: GET /api/company-questions/people?q=&answerType= – people search, only people with the answer type's attribute.
func (s *Server) companyPeople(w http.ResponseWriter, r *http.Request) {
	if searchTooShort(r.URL.Query().Get("q")) { // players: only from 2 characters (admins: empty search too)
		writeErr(w, 400, "query_too_short")
		return
	}
	s.writeCompanyPeople(w, r, tenantFrom(r.Context()))
}

func (s *Server) writeCompanyEditorOptions(w http.ResponseWriter, r *http.Request, t store.Tenant) {
	o, err := s.Engine.GetCompanyEditorOptions(r.Context(), t)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, o)
}

func (s *Server) writeCompanyPeople(w http.ResponseWriter, r *http.Request, t store.Tenant) {
	list, err := s.Engine.SearchCompanyPeople(r.Context(), t, r.URL.Query().Get("q"), r.URL.Query().Get("answerType"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"people": list})
}
