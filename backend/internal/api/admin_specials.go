package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/store"
)

// ---- Automatic questions: overview by level ----

type tierTemplate struct {
	Key        string  `json:"key"`
	MinTier    int     `json:"minTier"`
	MinLevel   int     `json:"minLevel,omitempty"` // only from this level (within the tier)
	Inactive   bool    `json:"inactive,omitempty"` // tenant toggle off (e.g. short codes)
	Difficulty int     `json:"difficulty"`
	Condition  string  `json:"condition"`
	PhotoOnly  bool    `json:"photoOnly"`
	Share      float64 `json:"share"`    // share of this tier's autogen questions (without special questions)
	Eligible   int     `json:"eligible"` // people who meet the condition
	store.TemplateStats
}

type tierView struct {
	Tier      int               `json:"tier"`
	FromLevel int               `json:"fromLevel"`
	ToLevel   int               `json:"toLevel"`  // 0 = open-ended
	Distance  game.DistanceBand `json:"distance"` // preferred distance of the person sought
	Templates []tierTemplate    `json:"templates"`
}

func (s *Server) adminAutogenOverview(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var stats map[string]store.TemplateStats
	var dir *game.Directory
	var specials []store.SpecialTemplate
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		if stats, err = store.AutogenTemplateStats(r.Context(), tx); err != nil {
			return err
		}
		if dir, err = s.Engine.Directory(r.Context(), tx, t.ID); err != nil {
			return err
		}
		specials, err = store.ListSpecials(r.Context(), tx, true)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	templates := game.TemplatesFor(t.Edition) // family tenants: family catalogue
	eligible := map[string]int{}
	for _, tp := range templates {
		for _, u := range dir.Users {
			if tp.Eligible(dir, u) {
				eligible[tp.Key]++
			}
		}
	}
	tiers := []tierView{}
	for tier := 1; tier <= 5; tier++ {
		tv := tierView{Tier: tier, FromLevel: (tier-1)*3 + 1, ToLevel: tier * 3, Distance: game.BandFor(tier)}
		if tier == 5 {
			tv.ToLevel = 0
		}
		// Shares at the end of the tier (then question types with MinLevel within the tier are included too)
		o := game.GenOpts{Level: max(tv.ToLevel, tv.FromLevel), Shortcodes: t.Settings.Shortcodes}
		active := func(tp *game.Template) bool { return tp.Allowed(o) && (tp.Pool == nil || len(tp.Pool(dir)) > 0) }
		total := 0.0
		for i := range templates {
			if tp := &templates[i]; active(tp) {
				total += tp.WeightAt(tier)
			}
		}
		for i := range templates {
			tp := &templates[i]
			if tp.MinTier > tier || game.Tier(tp.MinLevel) > tier {
				continue
			}
			tt := tierTemplate{Key: tp.Key, MinTier: max(tp.MinTier, game.Tier(tp.MinLevel)), Difficulty: tp.Difficulty,
				Condition: tp.Condition, PhotoOnly: tp.PhotoOnly, Inactive: tp.Shortcodes && !o.Shortcodes,
				Eligible: eligible[tp.Key], TemplateStats: stats[tp.Key]}
			if tp.MinLevel > tv.FromLevel {
				tt.MinLevel = tp.MinLevel
			}
			if active(tp) && total > 0 {
				tt.Share = tp.WeightAt(tier) / total
			}
			tv.Templates = append(tv.Templates, tt)
		}
		tiers = append(tiers, tv)
	}
	var total store.TemplateStats
	var special store.TemplateStats
	for key, st := range stats {
		target := &total
		if strings.HasPrefix(key, game.SpecialPrefix) {
			target = &special
		}
		target.Subjects += st.Subjects
		target.Plays += st.Plays
		target.Correct += st.Correct
		target.Skips += st.Skips
		target.Disabled += st.Disabled
	}
	writeJSON(w, 200, map[string]any{
		"tiers": tiers, "total": total, "special": special, "specialsActive": len(specials),
		"specialShare": game.SpecialShare, "easierShare": 1.0 / 3, "people": len(dir.Users),
	})
}

// ---- Special questions ----

type specialView struct {
	store.SpecialTemplate
	ExampleDe string   `json:"exampleDe,omitempty"`
	ExampleEn string   `json:"exampleEn,omitempty"`
	Answer    string   `json:"answer,omitempty"`
	Options   []string `json:"options,omitempty"`
	Playable  bool     `json:"playable"` // condition satisfiable with current data
	store.TemplateStats
}

func (s *Server) adminSpecials(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	var list []store.SpecialTemplate
	var stats map[string]store.TemplateStats
	var dir *game.Directory
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if err := game.EnsureSpecials(r.Context(), tx, t.ID); err != nil {
			return err
		}
		var err error
		if list, err = store.ListSpecials(r.Context(), tx, false); err != nil {
			return err
		}
		if stats, err = store.AutogenTemplateStats(r.Context(), tx); err != nil {
			return err
		}
		dir, err = s.Engine.Directory(r.Context(), tx, t.ID)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hash, generatedAt, _ := store.GetSpecialHash(r.Context(), s.DB.Sys, t.ID)
	out := []specialView{}
	for _, sp := range list {
		v := specialView{SpecialTemplate: sp, TemplateStats: stats[game.SpecialPrefix+sp.ID.String()]}
		if g, ok := game.GenerateSpecial(dir, sp, t.Name, nil); ok {
			v.Playable, v.ExampleDe, v.ExampleEn, v.Answer = true, g.TextDe, g.TextEn, g.Options[g.Correct].De
			for _, o := range g.Options {
				v.Options = append(v.Options, o.De)
			}
		}
		out = append(out, v)
	}
	aiSettings := s.Engine.AISettings(r.Context(), t)
	writeJSON(w, 200, map[string]any{"specials": out, "generatedAt": generatedAt,
		"upToDate": hash != "" && hash == game.DirectoryHash(dir), "aiEnabled": aiSettings.Enabled,
		"fields": game.SpecialFields, "kinds": game.SpecialKinds, "ops": game.SpecialOps})
}

func (s *Server) adminCreateSpecial(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	var in ai.SpecialSuggestion
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	singleLangSpecial(t, &in)
	if err := ai.ValidateSpecial(&in); err != nil {
		writeErr(w, 400, "invalid_special")
		return
	}
	sp := store.SpecialTemplate{TenantID: t.ID, Kind: in.Kind, Field: in.Field, Op: in.Op, ValueMode: in.ValueMode,
		Value: in.Value, MinCount: in.MinCount, MinLevel: in.MinLevel, TextDe: in.TextDe, TextEn: in.TextEn,
		Source: "admin", Enabled: true}
	var id uuid.UUID
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		id, err = store.InsertSpecial(r.Context(), tx, sp)
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

// adminPreviewSpecial computes an example for a (not yet saved) template.
func (s *Server) adminPreviewSpecial(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	var in ai.SpecialSuggestion
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	singleLangSpecial(t, &in)
	if err := ai.ValidateSpecial(&in); err != nil {
		writeJSON(w, 200, map[string]any{"valid": false, "error": err.Error()})
		return
	}
	var dir *game.Directory
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var err error
		dir, err = s.Engine.Directory(r.Context(), tx, t.ID)
		return err
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	sp := store.SpecialTemplate{Kind: in.Kind, Field: in.Field, Op: in.Op, ValueMode: in.ValueMode, Value: in.Value,
		MinCount: in.MinCount, TextDe: in.TextDe, TextEn: in.TextEn}
	g, ok := game.GenerateSpecial(dir, sp, t.Name, nil)
	if !ok {
		writeJSON(w, 200, map[string]any{"valid": true, "playable": false})
		return
	}
	opts := []string{}
	for _, o := range g.Options {
		opts = append(opts, o.De)
	}
	writeJSON(w, 200, map[string]any{"valid": true, "playable": true, "exampleDe": g.TextDe, "exampleEn": g.TextEn,
		"answer": g.Options[g.Correct].De, "options": opts})
}

func (s *Server) adminPatchSpecial(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "sid"))
	if err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		if _, err := store.GetSpecial(r.Context(), tx, id); err != nil {
			return err
		}
		return store.SetSpecialEnabled(r.Context(), tx, id, in.Enabled)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) adminDeleteSpecial(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "sid"))
	if err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		sp, err := store.GetSpecial(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if sp.Source == "builtin" {
			return errBuiltin
		}
		return store.DeleteSpecial(r.Context(), tx, id)
	})
	if err == errBuiltin {
		writeErr(w, 409, "builtin_not_deletable")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

var errBuiltin = &apiError{"builtin"}

type apiError struct{ msg string }

func (e *apiError) Error() string { return e.msg }

// adminGenerateSpecials regenerates the AI suggestions immediately (regardless of the change hash).
func (s *Server) adminGenerateSpecials(w http.ResponseWriter, r *http.Request) {
	t, ok := s.adminTenant(w, r)
	if !ok || !noFamily(w, t) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := s.Engine.RefreshSpecials(ctx, t.ID, true)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "ai_failed", "message": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"result": res})
}

// noFamily: special questions (built-in and AI) don't exist in family tenants → 403 "edition".
func noFamily(w http.ResponseWriter, t store.Tenant) bool {
	if t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return false
	}
	return true
}
