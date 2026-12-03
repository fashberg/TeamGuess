package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/ai"
)

// adminQuestionOverlapCheck: POST /api/admin/questions/{id}/overlap-check – staff check whether a question flagged as a
// possible duplicate of an automatic question really asks for recorded data (family tree, profile/org chart).
// Deterministic first, then the AI (charged like the editor previews; without AI the deterministic result).
// Response: game.OverlapCheck {verdict, explanationDe, explanationEn, facts, factsEn, aiUsed, aiNote?}.
func (s *Server) adminQuestionOverlapCheck(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return
	}
	p := principal(r)
	key := "ovc:" + p.UserID.String() + ":" + time.Now().Format("2006010215")
	if n, _ := s.RDB.Incr(r.Context(), key).Result(); n == 1 {
		s.RDB.Expire(r.Context(), key, time.Hour)
	} else if n > 120 {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	note := ""
	judge := func(ctx context.Context, in ai.OverlapCheckInput) (ai.OverlapCheckResult, error) {
		settings := s.Engine.AISettings(ctx, t)
		if !settings.Enabled {
			note = "disabled"
			return ai.OverlapCheckResult{}, errors.New("ai disabled")
		}
		provider, err := s.Engine.Provider(settings)
		if err != nil {
			note = "unavailable"
			return ai.OverlapCheckResult{}, err
		}
		refund, err := s.Engine.ChargeAI(ctx, t, settings, p.UserID)
		if err != nil {
			note = "quota"
			return ai.OverlapCheckResult{}, err
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		res, err := ai.JudgeOverlap(cctx, provider, settings.Hints, in)
		if err != nil {
			refund() // failed calls don't count
			note = "failed"
			slog.WarnContext(ctx, "overlap check: ai", "tenant", t.ID, "question", id, "err", err)
		}
		return res, err
	}
	res, err := s.Engine.CheckQuestionOverlap(r.Context(), t, id, judge)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.AINote = note
	slog.InfoContext(r.Context(), "question overlap check", "tenant", t.ID, "question", id, "by", p.UserID,
		"verdict", res.Verdict, "aiUsed", res.AIUsed, "aiNote", note, "facts", len(res.FactsDe))
	writeJSON(w, 200, res)
}
