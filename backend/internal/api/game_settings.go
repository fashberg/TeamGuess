package api

import (
	"encoding/json"
	"net/http"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// Platform game defaults (platform admins only): e.g. daily question limit per person.

func (s *Server) adminGetGameSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	gs := s.Engine.LoadGameSettings(r.Context())
	limit, hours := game.DefaultDailyQuestionLimit, 0
	if gs.DailyQuestionLimit != nil {
		limit = *gs.DailyQuestionLimit
	}
	if gs.DailyLimitHours != nil {
		hours = *gs.DailyLimitHours
	}
	face := game.FaceLocal
	if gs.FaceMatch == game.FaceOff {
		face = game.FaceOff
	}
	writeJSON(w, 200, map[string]any{"dailyQuestionLimit": limit, "dailyLimitHours": hours, "default": game.DefaultDailyQuestionLimit,
		"faceMatch": face, "faceAvailable": s.Engine.FaceAvailable()})
}

func (s *Server) adminPutGameSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var in struct {
		DailyQuestionLimit *int `json:"dailyQuestionLimit"`
		DailyLimitHours    *int `json:"dailyLimitHours"`
		// Gesichts-Match platform default: off | local (nil = unchanged)
		FaceMatch *string `json:"faceMatch"`
	}
	if err := decode(r, &in); err != nil || in.DailyQuestionLimit == nil || !validDailyLimit(*in.DailyQuestionLimit) || !validLimitHours(in.DailyLimitHours) {
		writeErr(w, 400, "invalid_daily_limit")
		return
	}
	if in.FaceMatch != nil && *in.FaceMatch != game.FaceOff && *in.FaceMatch != game.FaceLocal {
		writeErr(w, 400, "invalid_face_match")
		return
	}
	old := s.Engine.LoadGameSettings(r.Context())
	next := game.GameSettings{DailyQuestionLimit: in.DailyQuestionLimit, DailyLimitHours: in.DailyLimitHours, FaceMatch: old.FaceMatch}
	if in.FaceMatch != nil {
		next.FaceMatch = *in.FaceMatch
		if next.FaceMatch == game.FaceLocal {
			next.FaceMatch = "" // default
		}
	}
	raw, _ := json.Marshal(next)
	if err := store.SetPlatformSetting(r.Context(), s.DB.Sys, "game", raw); err != nil {
		s.fail(w, r, err)
		return
	}
	game.InvalidateGameSettings()
	// Gesichts-Match platform default changed: tenants inheriting it delete their traits (off) or start analyzing
	if (old.FaceMatch == game.FaceOff) != (next.FaceMatch == game.FaceOff) {
		tenants, err := store.ListTenants(r.Context(), s.DB.Sys)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, t := range tenants {
			if err := s.afterFaceModeChange(r, t.ID, game.ConfiguredFaceMode(old, t), game.ConfiguredFaceMode(next, t)); err != nil {
				s.fail(w, r, err)
				return
			}
		}
	}
	face := game.FaceLocal
	if next.FaceMatch == game.FaceOff {
		face = game.FaceOff
	}
	writeJSON(w, 200, map[string]any{"dailyQuestionLimit": *in.DailyQuestionLimit, "dailyLimitHours": in.DailyLimitHours,
		"faceMatch": face, "faceAvailable": s.Engine.FaceAvailable()})
}

// validDailyLimit: 0 = off, otherwise 1–1000 questions per period.
func validDailyLimit(n int) bool { return n >= 0 && n <= 1000 }

// validLimitHours: nil/0 = calendar day, otherwise a rolling window of 1–168 hours.
func validLimitHours(h *int) bool { return h == nil || (*h >= 0 && *h <= game.MaxDailyLimitHours) }
