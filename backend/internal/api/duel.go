package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// ---- Live 1:1 duel (game/duel.go) ----
//
// All endpoints answer with the caller's DuelState (GET /api/duel); state changes are also pushed to both
// duelists as {type: "duel", data: <personalized Duel>} and to everyone on the waiting list as {type: "duel_queue"}.

const duelHistoryLimit = 10

// duelUser: the playing user (a visiting super admin has no account in this tenant and cannot duel).
func duelUser(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	p := principal(r)
	if p.Visitor != nil {
		writeErr(w, http.StatusForbidden, "visitor")
		return uuid.Nil, false
	}
	return p.UserID, true
}

func (s *Server) duelFail(w http.ResponseWriter, r *http.Request, err error) {
	for _, e := range []error{game.ErrDuelUnavailable, game.ErrDuelNoQuestions, game.ErrDuelAlreadyAnswered, game.ErrDuelClosed} {
		if errors.Is(err, e) {
			writeErr(w, http.StatusConflict, e.Error())
			return
		}
	}
	s.fail(w, r, err)
}

// writeDuelState answers with the caller's current state.
func (s *Server) writeDuelState(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	st, err := s.Engine.DuelStateFor(r.Context(), tenantFrom(r.Context()), userID)
	if err != nil {
		s.duelFail(w, r, err)
		return
	}
	writeJSON(w, 200, st)
}

// duelAct runs an action and answers with the state.
func (s *Server) duelAct(action func(r *http.Request, userID uuid.UUID) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := duelUser(w, r)
		if !ok {
			return
		}
		if err := action(r, userID); err != nil {
			s.duelFail(w, r, err)
			return
		}
		s.writeDuelState(w, r, userID)
	}
}

func duelID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, store.ErrNotFound
	}
	return id, nil
}

// duelGet: GET /api/duel.
func (s *Server) duelGet(w http.ResponseWriter, r *http.Request) {
	if userID, ok := duelUser(w, r); ok {
		s.writeDuelState(w, r, userID)
	}
}

// duelJoin: POST /api/duel/queue – join the waiting list / heartbeat.
func (s *Server) duelJoin(r *http.Request, userID uuid.UUID) error {
	return s.Engine.DuelJoin(r.Context(), tenantFrom(r.Context()), userID)
}

// duelLeave: DELETE /api/duel/queue.
func (s *Server) duelLeave(r *http.Request, userID uuid.UUID) error {
	return s.Engine.DuelLeave(r.Context(), tenantFrom(r.Context()), userID)
}

// duelChallenge: POST /api/duel/challenge {userId}.
func (s *Server) duelChallenge(r *http.Request, userID uuid.UUID) error {
	var in struct {
		UserID uuid.UUID `json:"userId"`
	}
	if err := decode(r, &in); err != nil || in.UserID == uuid.Nil {
		return game.ValidationError{Code: "bad_request"}
	}
	return s.Engine.DuelChallenge(r.Context(), tenantFrom(r.Context()), userID, in.UserID)
}

// duelReady: POST /api/duel/{id}/ready.
func (s *Server) duelReady(r *http.Request, userID uuid.UUID) error {
	id, err := duelID(r)
	if err != nil {
		return err
	}
	return s.Engine.DuelReady(r.Context(), tenantFrom(r.Context()), userID, id)
}

// duelAnswer: POST /api/duel/{id}/answer {index, choice}.
func (s *Server) duelAnswer(r *http.Request, userID uuid.UUID) error {
	id, err := duelID(r)
	if err != nil {
		return err
	}
	var in struct {
		Index  *int `json:"index"`
		Choice *int `json:"choice"`
	}
	if err := decode(r, &in); err != nil || in.Index == nil || in.Choice == nil || *in.Index < 0 || *in.Choice < 0 || *in.Choice > 3 {
		return game.ValidationError{Code: "bad_request"}
	}
	return s.Engine.DuelAnswer(r.Context(), tenantFrom(r.Context()), userID, id, *in.Index, *in.Choice)
}

// duelCancel: POST /api/duel/{id}/cancel – pending: cancel, running: forfeit.
func (s *Server) duelCancel(r *http.Request, userID uuid.UUID) error {
	id, err := duelID(r)
	if err != nil {
		return err
	}
	return s.Engine.DuelCancel(r.Context(), tenantFrom(r.Context()), userID, id)
}

// duelLeaveMatch: POST /api/duel/{id}/leave – the player left the duel page (running duel or result screen): the
// opponent sees "<name> has left the duel" and no rematch offer. Not a forfeit (that is cancel). Idempotent; sent
// with fetch keepalive when the page is closed.
func (s *Server) duelLeaveMatch(r *http.Request, userID uuid.UUID) error {
	id, err := duelID(r)
	if err != nil {
		return err
	}
	return s.Engine.DuelLeaveMatch(r.Context(), tenantFrom(r.Context()), userID, id)
}

// duelHistory: GET /api/duel/history – the caller's last finished duels.
func (s *Server) duelHistory(w http.ResponseWriter, r *http.Request) {
	userID, ok := duelUser(w, r)
	if !ok {
		return
	}
	rows, err := s.Engine.DuelHistory(r.Context(), tenantFrom(r.Context()), userID, duelHistoryLimit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type opponent struct {
		UserID uuid.UUID `json:"userId"`
		Name   string    `json:"name"`
		Photo  *string   `json:"photo"`
	}
	type row struct {
		ID              uuid.UUID `json:"id"`
		Opponent        opponent  `json:"opponent"`
		FinishedAt      string    `json:"finishedAt"`
		MyCorrect       int       `json:"myCorrect"`
		OpponentCorrect int       `json:"opponentCorrect"`
		MyPoints        int       `json:"myPoints"`
		OpponentPoints  int       `json:"opponentPoints"`
		Result          string    `json:"result"` // won | lost | tie
		Forfeit         bool      `json:"forfeit"`
		Bonus           int       `json:"bonus"`
	}
	out := []row{}
	for _, h := range rows {
		res := "tie"
		if h.Winner != nil {
			res = "lost"
			if *h.Winner == userID {
				res = "won"
			}
		}
		var photo *string
		if h.OpponentPhoto != nil && *h.OpponentPhoto != "" {
			u := "/api/media/" + *h.OpponentPhoto
			photo = &u
		}
		out = append(out, row{ID: h.ID, Opponent: opponent{h.OpponentID, h.OpponentName, photo},
			FinishedAt: h.FinishedAt.UTC().Format("2006-01-02T15:04:05.000Z"), MyCorrect: h.MyCorrect, OpponentCorrect: h.OpponentCorrect,
			MyPoints: h.MyPoints, OpponentPoints: h.OpponentPoints, Result: res, Forfeit: h.ForfeitBy != nil, Bonus: h.Bonus})
	}
	writeJSON(w, 200, map[string]any{"duels": out})
}

// duelMedia: GET /api/duel/{id}/media/{q}/{n} – an image of a started duel question (participants only).
func (s *Server) duelMedia(w http.ResponseWriter, r *http.Request) {
	userID, ok := duelUser(w, r)
	if !ok {
		return
	}
	id, err := duelID(r)
	q, qerr := strconv.Atoi(chi.URLParam(r, "q"))
	n, nerr := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || qerr != nil || nerr != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	t := tenantFrom(r.Context())
	key, err := s.Engine.DuelMedia(r.Context(), t, userID, id, q, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// defence in depth: only this tenant's files, never crop originals/sidecars
	if !strings.HasPrefix(key, t.ID.String()+"/") || strings.Contains(key, "..") || storage.IsPhotoSidecar(key) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.streamMedia(w, r, key, "private, max-age=3600")
}
