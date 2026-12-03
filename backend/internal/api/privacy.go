package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/store"
)

// Privacy notice: per tenant (tenants.settings privacyDe/privacyEn), otherwise global default
// (platform_settings "privacy"). Shown on /about.

const maxPrivacyText = ai.MaxDocumentInput

type privacyTexts struct {
	TextDe   string `json:"textDe"`
	TextEn   string `json:"textEn"`
	Operator string `json:"operator,omitempty"` // operator for the {operator} placeholder (global only)
}

func (s *Server) globalPrivacy(ctx context.Context) privacyTexts {
	var p privacyTexts
	if raw, err := store.GetPlatformSetting(ctx, s.DB.Sys, "privacy"); err == nil {
		_ = json.Unmarshal(raw, &p)
	}
	return p
}

// GET /api/about/privacy – effective text for the caller's tenant.
//
//go:embed defaults/privacy_de.txt
var defaultPrivacyDe string

//go:embed defaults/privacy_en.txt
var defaultPrivacyEn string

//go:embed defaults/privacy_family_de.txt
var defaultPrivacyFamilyDe string

//go:embed defaults/privacy_family_en.txt
var defaultPrivacyFamilyEn string

// fillPrivacy replaces placeholders: {company} = tenant, {operator} = operator (setting, otherwise tenant).
func fillPrivacy(text, company, operator string) string {
	if operator == "" {
		operator = company
	}
	return strings.NewReplacer("{company}", company, "{operator}", operator).Replace(text)
}

// GET /api/about/privacy – effective text for the caller's tenant (tenant → global → default from the repo).
func (s *Server) privacy(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	g := s.globalPrivacy(r.Context())
	de, en, source := t.Settings.PrivacyDe, t.Settings.PrivacyEn, "tenant"
	if de == "" && en == "" && t.IsFamily() { // family edition: own default (the global text is company-oriented)
		de, en, source = defaultPrivacyFamilyDe, defaultPrivacyFamilyEn, "default"
	}
	if de == "" && en == "" {
		de, en, source = g.TextDe, g.TextEn, "global"
	}
	if de == "" && en == "" {
		de, en, source = defaultPrivacyDe, defaultPrivacyEn, "default"
	}
	writeJSON(w, 200, map[string]any{"textDe": fillPrivacy(de, t.Name, g.Operator), "textEn": fillPrivacy(en, t.Name, g.Operator), "source": source})
}

// Neutral operator names for the public privacy page when neither a global operator nor an imprint is configured.
const (
	neutralOperatorDe = "dem Betreiber dieser Installation" // dative: "auf Servern von …", "von … betrieben"
	neutralOperatorEn = "the operator of this installation"
)

// publicOperator: operator named on the public privacy page – global setting, otherwise the first imprint line
// (env IMPRINT), otherwise a neutral phrase in the given language ("de" | "en").
func (s *Server) publicOperator(g privacyTexts, lang string) string {
	if g.Operator != "" {
		return g.Operator
	}
	if len(s.Cfg.Imprint) > 0 {
		return s.Cfg.Imprint[0]
	}
	if lang == "de" {
		return neutralOperatorDe
	}
	return neutralOperatorEn
}

// publicPrivacy: GET /api/public/privacy – the platform privacy notice and the legal notice (env IMPRINT /
// IMPRINT_EMAIL) for the product website (/privacy-impress.html): global text, otherwise the default;
// {company} becomes a neutral phrase.
func (s *Server) publicPrivacy(w http.ResponseWriter, r *http.Request) {
	g := s.globalPrivacy(r.Context())
	de, en := g.TextDe, g.TextEn
	if de == "" && en == "" {
		de, en = defaultPrivacyDe, defaultPrivacyEn
	}
	opDe, opEn := s.publicOperator(g, "de"), s.publicOperator(g, "en")
	imprint := s.Cfg.Imprint
	if imprint == nil {
		imprint = []string{}
	}
	// family edition: always the current default family text (families have no own privacy notice per tenant)
	writeJSON(w, 200, map[string]any{"textDe": fillPrivacy(de, "der jeweiligen Organisation", opDe),
		"textEn": fillPrivacy(en, "the respective organisation", opEn), "operatorDe": opDe, "operatorEn": opEn,
		"imprint": imprint, "imprintEmail": s.Cfg.ImprintEmail,
		"familyDe": strings.Replace(fillPrivacy(defaultPrivacyFamilyDe, "{company}", opDe), "die Familie {company}", "die jeweilige Familie", 1),
		"familyEn": strings.Replace(fillPrivacy(defaultPrivacyFamilyEn, "{company}", opEn), "the {company} family", "the respective family", 1)})
}

// privacyScope: global only for super admins; otherwise the (selected) tenant.
func (s *Server) privacyScope(w http.ResponseWriter, r *http.Request) (global bool, t store.Tenant, ok bool) {
	if r.URL.Query().Get("scope") == "global" {
		return true, t, requireSuper(w, r)
	}
	t, ok = s.adminTenant(w, r)
	return false, t, ok
}

func (s *Server) adminGetPrivacy(w http.ResponseWriter, r *http.Request) {
	global, t, ok := s.privacyScope(w, r)
	if !ok {
		return
	}
	g := s.globalPrivacy(r.Context())
	if global {
		writeJSON(w, 200, map[string]any{"scope": "global", "textDe": g.TextDe, "textEn": g.TextEn, "operator": g.Operator,
			"defaultDe": defaultPrivacyDe, "defaultEn": defaultPrivacyEn})
		return
	}
	out := map[string]any{"scope": "tenant", "textDe": t.Settings.PrivacyDe, "textEn": t.Settings.PrivacyEn, "global": g}
	if t.IsFamily() { // family tenants fall back to the family default, not to the global text
		out["defaultDe"], out["defaultEn"] = defaultPrivacyFamilyDe, defaultPrivacyFamilyEn
	}
	writeJSON(w, 200, out)
}

func cleanPrivacy(sv string) (string, bool) {
	sv = strings.TrimSpace(strings.ReplaceAll(sv, "\r\n", "\n"))
	return sv, utf8.RuneCountInString(sv) <= maxPrivacyText
}

func (s *Server) adminPutPrivacy(w http.ResponseWriter, r *http.Request) {
	global, t, ok := s.privacyScope(w, r)
	if !ok {
		return
	}
	var in privacyTexts
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	var ok1, ok2 bool
	in.TextDe, ok1 = cleanPrivacy(in.TextDe)
	in.TextEn, ok2 = cleanPrivacy(in.TextEn)
	if !ok1 || !ok2 {
		writeErr(w, 400, "privacy_too_long")
		return
	}
	if global {
		raw, _ := json.Marshal(in)
		if err := store.SetPlatformSetting(r.Context(), s.DB.Sys, "privacy", raw); err != nil {
			s.fail(w, r, err)
			return
		}
	} else {
		if err := store.SetTenantSettingsKeys(r.Context(), s.DB.Sys, t.ID, map[string]any{"privacyDe": in.TextDe, "privacyEn": in.TextEn}); err != nil {
			s.fail(w, r, err)
			return
		}
		s.invalidateTenant(t.ID)
	}
	tenant := "" // platform-wide default text
	if !global {
		tenant = t.ID.String()
	}
	slog.InfoContext(r.Context(), "audit: privacy notice saved", "tenant", tenant, "by", principal(r).UserID)
	writeJSON(w, 200, in)
}

// POST /api/admin/privacy/translate {text, from} – AI translation into the other language (admin action, no daily limit).
func (s *Server) adminTranslatePrivacy(w http.ResponseWriter, r *http.Request) {
	global, t, ok := s.privacyScope(w, r)
	if !ok {
		return
	}
	var in struct {
		Text string `json:"text"`
		From string `json:"from"`
	}
	if err := decode(r, &in); err != nil || (in.From != "de" && in.From != "en") {
		writeErr(w, 400, "bad_request")
		return
	}
	if s.limit(r.Context(), "privacytr:"+principal(r).UserID.String(), 20, 10*time.Minute) {
		writeErr(w, 429, "rate_limited")
		return
	}
	if global { // global text: default AI without tenant hints
		t = store.Tenant{}
	}
	st := s.Engine.AISettings(r.Context(), t)
	if !st.Enabled {
		writeErr(w, 409, "ai_disabled")
		return
	}
	provider, err := s.Engine.Provider(st)
	if err != nil {
		writeErr(w, 409, "ai_unavailable")
		return
	}
	refund, err := s.Engine.ChargeDemoAI(r.Context(), t, st) // demo tenants: from the demo pool
	if s.writeAIQuotaErr(w, err) {
		return
	}
	to := map[string]string{"de": "en", "en": "de"}[in.From]
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	out, err := ai.TranslateDocument(ctx, provider, in.Text, in.From, to, st.Hints)
	if err != nil {
		refund()
	}
	if err == ai.ErrTranslateInput {
		writeErr(w, 400, "privacy_too_long")
		return
	}
	if err != nil {
		writeErr(w, 502, "ai_failed")
		return
	}
	writeJSON(w, 200, map[string]string{"translation": out, "lang": to})
}
