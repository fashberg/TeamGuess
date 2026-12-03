package api

// Error reporting: every rejected API request (4xx) is logged with its error code so problems players run into
// ("Das darfst du hier nicht ändern") show up in the super admin log viewer, and the web app reports errors that
// never reach the API (JavaScript crashes, network failures) via POST /api/client-errors.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// expectedCodes: 4xx answers that are normal game/app flow, not errors – logged as warnings only.
var expectedCodes = map[string]bool{
	"unauthenticated": true, "rate_limited": true, "too_fast": true, "no_question": true, "already_answered": true,
	"expired": true, "daily_limit": true, "questions_required": true, "too_few_people": true,
	"family_view_too_small": true, "plan_limit": true, "account_disabled": true, "invalid_credentials": true,
	"invalid_code": true, "duplicate_person": true, "auto_overlap": true,
}

// errBodyMax: how much of an error response is kept to read its {"error": code}.
const errBodyMax = 1024

// capped collects at most errBodyMax bytes of a response body.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := errBodyMax - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// errorCode: the "error" field of a JSON error body ("" if none).
func errorCode(body []byte) string {
	var v struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &v)
	return v.Error
}

// logClientError logs a rejected request: unexpected codes (forbidden, invalid_*, not_found …) as errors, flow
// codes (expectedCodes, 401, 429) as warnings.
func logClientError(r *http.Request, status int, code string, d time.Duration) {
	// plain media (photos, audio) is noise; question images (/api/media/q/…) are part of a served question
	if status == 499 || (strings.HasPrefix(r.URL.Path, "/api/media/") && !strings.HasPrefix(r.URL.Path, "/api/media/q/")) ||
		r.URL.Path == "/api/client-errors" {
		return
	}
	if status == http.StatusUnauthorized || status == http.StatusTooManyRequests || expectedCodes[code] {
		slog.WarnContext(r.Context(), "request rejected", "status", status, "code", code, "dur", d)
		return
	}
	slog.ErrorContext(r.Context(), "request error", "status", status, "code", code, "dur", d)
}

// clientErrorsPerHour: reports accepted per user and hour (a crash loop must not flood the log table).
const clientErrorsPerHour = 30

// clientError: POST /api/client-errors – an error in the web app that the API never saw (JavaScript error,
// unhandled promise rejection, render crash, network failure). Logged as "client error".
func (s *Server) clientError(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind     string `json:"kind"`     // js | rejection | render | network
		Message  string `json:"message"`  // error message
		Stack    string `json:"stack"`    // shortened stack trace
		Page     string `json:"page"`     // path of the page (no query string)
		Endpoint string `json:"endpoint"` // network: API path that failed
		Agent    string `json:"agent"`    // user agent
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !oneOf(in.Kind, "js", "rejection", "render", "network") {
		in.Kind = "js"
	}
	cut := func(s string, n int) string {
		s = strings.ToValidUTF8(s, "")
		for len(s) > n {
			_, size := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-size]
		}
		return s
	}
	page, _, _ := strings.Cut(in.Page, "?") // no query strings (tokens)
	endpoint, _, _ := strings.Cut(in.Endpoint, "?")
	slog.ErrorContext(r.Context(), "client error", "kind", in.Kind, "message", cut(in.Message, 500), "stack", cut(in.Stack, 2000),
		"page", cut(page, 200), "endpoint", cut(endpoint, 200), "agent", cut(in.Agent, 200))
	w.WriteHeader(http.StatusNoContent)
}
