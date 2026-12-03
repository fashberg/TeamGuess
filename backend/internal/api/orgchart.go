package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
)

// lookupChart: GET /directory/chart per person and hour (the page loads it once; RTK Query caches it client-side).
const lookupChart = 60

// directoryChart: the visible org chart of a company tenant (id, name, title, departments, nearest visible manager, photo)
// from the cached directory index – opted-out people, guests and disabled accounts are never included. Family tenants:
// 403 "edition" (they have the family tree).
func (s *Server) directoryChart(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	if t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return
	}
	var people []game.ChartPerson
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		dir, err := s.Engine.Directory(r.Context(), tx, t.ID)
		if err != nil {
			return err
		}
		people = dir.OrgChart()
		if !t.Settings.Shortcodes { // short codes only when enabled (copy: the chart is shared by the cached directory)
			people = append([]game.ChartPerson(nil), people...)
			for i := range people {
				people[i].Code = ""
			}
		}
		return nil
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if people == nil {
		people = []game.ChartPerson{}
	}
	w.Header().Set("Cache-Control", "private, max-age=60")
	writeJSON(w, 200, map[string]any{"people": people})
}
