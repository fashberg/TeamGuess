package api

import (
	"testing"

	"github.com/teamguess/backend/internal/config"
)

// TestPublicOperator: global operator setting wins, then the first imprint line, then a neutral phrase.
func TestPublicOperator(t *testing.T) {
	s := &Server{Cfg: config.Config{}}
	if got := s.publicOperator(privacyTexts{}, "de"); got != neutralOperatorDe {
		t.Fatalf("de fallback = %q", got)
	}
	if got := s.publicOperator(privacyTexts{}, "en"); got != neutralOperatorEn {
		t.Fatalf("en fallback = %q", got)
	}
	s.Cfg.Imprint = []string{"Jane Doe", "Main Street 1"}
	if got := s.publicOperator(privacyTexts{}, "en"); got != "Jane Doe" {
		t.Fatalf("imprint operator = %q", got)
	}
	if got := s.publicOperator(privacyTexts{Operator: "ACME Hosting"}, "de"); got != "ACME Hosting" {
		t.Fatalf("global operator = %q", got)
	}
}

// TestPublicPrivacyImprint: GET /api/public/privacy exposes the configured imprint (empty list when unset).
func TestPublicPrivacyImprint(t *testing.T) {
	e := newManualEnv(t)
	e.s.Cfg.Imprint, e.s.Cfg.ImprintEmail = nil, ""
	r := e.do("GET", "/api/public/privacy", nil)
	if r.code != 200 {
		t.Fatalf("status %d", r.code)
	}
	if l, ok := r.body["imprint"].([]any); !ok || len(l) != 0 || r.body["imprintEmail"] != "" {
		t.Fatalf("unset imprint: %v / %v", r.body["imprint"], r.body["imprintEmail"])
	}
	e.s.Cfg.Imprint, e.s.Cfg.ImprintEmail = []string{"Jane Doe", "12345 City"}, "jane@example.com"
	r = e.do("GET", "/api/public/privacy", nil)
	l, _ := r.body["imprint"].([]any)
	if len(l) != 2 || l[0] != "Jane Doe" || r.body["imprintEmail"] != "jane@example.com" {
		t.Fatalf("imprint: %v / %v", r.body["imprint"], r.body["imprintEmail"])
	}
	if r.body["operatorDe"] == "" || r.body["operatorEn"] == "" {
		t.Fatalf("operator missing: %v", r.body)
	}
}
