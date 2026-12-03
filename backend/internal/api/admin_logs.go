package api

import (
	"errors"
	"net/http"

	"github.com/teamguess/backend/internal/logs"
)

// Super admin log viewer (system_logs, package logs). All three endpoints share the filter parameters
// from, to, tenant, level, category, action, critical, user, ip and q (logs.ParseFilter).

func (s *Server) logFilter(w http.ResponseWriter, r *http.Request) (logs.Filter, bool) {
	if !requireSuper(w, r) {
		return logs.Filter{}, false
	}
	f, err := logs.ParseFilter(r.URL.Query())
	if err != nil {
		s.logParamErr(w, r, err)
		return f, false
	}
	return f, true
}

func (s *Server) logParamErr(w http.ResponseWriter, r *http.Request, err error) {
	var pe logs.ParamError
	if errors.As(err, &pe) {
		writeErr(w, http.StatusBadRequest, pe.Code)
		return
	}
	s.fail(w, r, err)
}

// adminLogs: GET /api/admin/logs?…&sort=&dir=&limit=&offset= → {items, total}
func (s *Server) adminLogs(w http.ResponseWriter, r *http.Request) {
	f, ok := s.logFilter(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	items, total, err := logs.List(r.Context(), s.DB.Sys, f, logs.ListOptions{Sort: q.Get("sort"), Dir: q.Get("dir"),
		Limit: queryInt(r, "limit", 100), Offset: queryInt(r, "offset", 0)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total})
}

// adminLogFacets: GET /api/admin/logs/facets?… → {tenants, levels, categories, actions}
func (s *Server) adminLogFacets(w http.ResponseWriter, r *http.Request) {
	f, ok := s.logFilter(w, r)
	if !ok {
		return
	}
	facets, err := logs.GetFacets(r.Context(), s.DB.Sys, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, facets)
}

// adminLogGroups: GET /api/admin/logs/groups?by=tenant,action&… → {groups}
func (s *Server) adminLogGroups(w http.ResponseWriter, r *http.Request) {
	f, ok := s.logFilter(w, r)
	if !ok {
		return
	}
	dims, err := logs.ParseDims(r.URL.Query().Get("by"))
	if err != nil {
		s.logParamErr(w, r, err)
		return
	}
	groups, err := logs.Groups(r.Context(), s.DB.Sys, f, dims)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"groups": groups})
}
