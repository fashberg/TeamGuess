package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Flags (bot detection, game.DetectBots) ----

// adminFlags: GET /api/admin/flags?tenant=&status=open|resolved – flags and hidden people.
func (s *Server) adminFlags(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	resolved := r.URL.Query().Get("status") == "resolved"
	var flags []store.PlayerFlag
	var hidden []store.HiddenUserRow
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if flags, e = store.ListFlags(r.Context(), tx, resolved, 200); e != nil {
			return e
		}
		hidden, e = store.ListHiddenUsers(r.Context(), tx)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if flags == nil {
		flags = []store.PlayerFlag{}
	}
	if hidden == nil {
		hidden = []store.HiddenUserRow{}
	}
	writeJSON(w, 200, map[string]any{"flags": flags, "hidden": hidden})
}

// adminResolveFlag: POST /api/admin/flags/{id}/resolve {unhide} – resolved; with unhide back into the leaderboards.
func (s *Server) adminResolveFlag(w http.ResponseWriter, r *http.Request) {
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
		Unhide bool `json:"unhide"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeErr(w, 400, "bad_request")
			return
		}
	}
	var userID uuid.UUID
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if userID, e = store.ResolveFlag(r.Context(), tx, id, principal(r).UserID); e != nil {
			return e
		}
		if in.Unhide {
			return store.SetLeaderboardHidden(r.Context(), tx, userID, false)
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Unhide {
		s.Board.SetHidden(r.Context(), t.ID, false, userID)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// adminSetLeaderboardHidden: PUT /api/admin/users/{id}/leaderboard {hidden} – manually hide/show.
func (s *Server) adminSetLeaderboardHidden(w http.ResponseWriter, r *http.Request) {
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
		Hidden *bool `json:"hidden"`
	}
	if err := decode(r, &in); err != nil || in.Hidden == nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		return store.SetLeaderboardHidden(r.Context(), tx, id, *in.Hidden)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Board.SetHidden(r.Context(), t.ID, *in.Hidden, id)
	writeJSON(w, 200, map[string]any{"ok": true, "hidden": *in.Hidden})
}
