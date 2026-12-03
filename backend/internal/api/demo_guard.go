package api

import (
	"bytes"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

// ---- Demo tenants: hardening against vandalism ----
//
// Demo tenants are public: anybody can enter them as an anonymous guest (demo.go). Everything a visitor does there
// must stay harmless and short-lived:
//   - no inviting (family invites, referral links, join/lobby links), no emails, no web push (demoGuard + the
//     respective handlers), no credentials or AI connections that would outlive the 60-minute guest session
//     (auth.DemoSessionAge);
//   - uploads at most DemoUploadMaxBytes (uploadLimit), guest data and uploads are purged when the session has
//     ended (game.CleanupExpiredGuests), and the whole tenant is reset to its seeded state every night
//     (demo_reset.go);
//   - stricter rate limits on content creation, chat writes and destructive family edits are refused.
//
// Staff (moderators, admins, super admins – also visiting or elevated ones) are not restricted.

// DemoUploadMaxBytes: maximum size of one uploaded file (photos, question/chat images) in demo tenants.
const DemoUploadMaxBytes = 1 << 20

// demoUploadOverhead: multipart framing and small form fields (crop JSON, editor state) on top of the file(s).
const demoUploadOverhead = 64 << 10

// errDemoForbidden: the action is not available in demo tenants (403).
const errDemoForbidden = "demo_forbidden"

// errDemoUploadTooLarge: an upload in a demo tenant exceeds DemoUploadMaxBytes (413, with "maxBytes").
const errDemoUploadTooLarge = "demo_upload_too_large"

// demoRestricted: the request comes from a non-staff account (guest or player) of a demo tenant.
func demoRestricted(p auth.Principal, t store.Tenant) bool {
	if !t.Settings.Demo {
		return false
	}
	if p.SuperAdmin || p.Visitor != nil || p.IsSuperAdmin() {
		return false
	}
	// staff without admin mode act as players (RealRole keeps the real role) – still staff; impersonation sessions
	// act as the impersonated person and are restricted like them
	if p.Impersonation == nil && (store.IsStaffRole(p.Role) || store.IsStaffRole(p.RealRole)) {
		return false
	}
	return true
}

// demoRule: one route (method + path below /api) that demo restrictions apply to. limit > 0: rate limit per
// account and hour instead of a refusal.
type demoRule struct {
	method string
	path   *regexp.Regexp
	limit  int64
	group  string // rate limit bucket
}

const demoID = `[^/]+`

func demoRoute(method, pattern string) demoRule {
	return demoRule{method: method, path: regexp.MustCompile(`^/api` + strings.ReplaceAll(pattern, "{id}", demoID) + `/?$`)}
}

func demoLimit(method, pattern, group string, limit int64) demoRule {
	r := demoRoute(method, pattern)
	r.group, r.limit = group, limit
	return r
}

// demoRules: refused (403 demo_forbidden) or rate-limited routes for restricted demo accounts.
var demoRules = []demoRule{
	// inviting people: relatives by email, referral links (invite points)
	demoRoute("POST", "/family/persons/{id}/invite"),
	demoRoute("GET", "/me/referral"),
	demoRoute("GET", "/me/referrals"),
	// web push devices (no notifications from demo tenants)
	demoRoute("POST", "/push/subscriptions"),
	// credentials / long-lived access: would outlive the short guest session
	demoRoute("POST", "/me/password"),
	demoRoute("PUT", "/me/password"),
	demoRoute("POST", "/me/totp/setup"),
	demoRoute("POST", "/me/totp/enable"),
	demoRoute("POST", "/me/reauth/start"),
	demoRoute("POST", "/me/reauth/verify"),
	demoRoute("POST", "/me/passkeys/register/start"),
	demoRoute("POST", "/me/passkeys/register/finish"),
	demoRoute("POST", "/oauth/authorize"),
	demoRoute("POST", "/me/delete/start"),
	demoRoute("POST", "/me/delete"),
	// chat: no writes (nobody reads demo chats; spam and photo uploads)
	demoRoute("POST", "/chat/direct"),
	demoRoute("POST", "/chat/upload"),
	demoRoute("POST", "/chat/{id}/messages"),
	demoRoute("POST", "/chat/groups"),
	demoRoute("PATCH", "/chat/{id}/group"),
	demoRoute("PUT", "/chat/{id}/group/photo"),
	demoRoute("DELETE", "/chat/{id}/group/photo"),
	demoRoute("POST", "/chat/{id}/members"),
	demoRoute("DELETE", "/chat/{id}/members/{id}"),
	demoRoute("PUT", "/chat/{id}/members/{id}/role"),
	// the seeded family: no deleting, renaming or photo changes of persons, no deleting relations
	demoRoute("PUT", "/family/persons/{id}"),
	demoRoute("DELETE", "/family/persons/{id}"),
	demoRoute("PUT", "/family/persons/{id}/photo"),
	demoRoute("POST", "/family/persons/{id}/photo"),
	demoRoute("DELETE", "/family/persons/{id}/photo"),
	demoRoute("PUT", "/family/persons/{id}/photo/crop"),
	demoRoute("DELETE", "/family/relations/{id}"),
	// content creation and reports: rate limits per account and hour
	demoLimit("POST", "/questions", "create", 10),
	demoLimit("PUT", "/questions/{id}", "create", 10),
	demoLimit("POST", "/company-questions/suggest", "create", 10),
	demoLimit("PUT", "/company-questions/mine/{id}", "create", 10),
	demoLimit("POST", "/uploads", "upload", 10),
	demoLimit("POST", "/game/instance/{id}/report", "report", 10),
	demoLimit("POST", "/me/report-messages/{id}", "message", 20),
	demoLimit("POST", "/me/question-messages/{id}", "message", 20),
	demoLimit("POST", "/family/persons", "family", 20),
	demoLimit("POST", "/family/relations", "family", 20),
}

// demoGuard applies demoRules to restricted accounts of demo tenants (after requireAuth).
func (s *Server) demoGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, t := principal(r), tenantFrom(r.Context())
		if !demoRestricted(p, t) {
			next.ServeHTTP(w, r)
			return
		}
		for _, rule := range demoRules {
			if rule.method != r.Method || !rule.path.MatchString(r.URL.Path) {
				continue
			}
			if rule.limit == 0 {
				writeErr(w, http.StatusForbidden, errDemoForbidden)
				return
			}
			if s.limit(r.Context(), "demo:"+rule.group+":"+p.UserID.String(), rule.limit, time.Hour) {
				w.Header().Set("Retry-After", "3600")
				writeErr(w, http.StatusTooManyRequests, "rate_limited")
				return
			}
			break
		}
		next.ServeHTTP(w, r)
	})
}

// demoUploadCheck (inside uploadLimit): demo tenants accept at most DemoUploadMaxBytes per file. The body is
// read into memory with a hard cap before any handler parses or decodes it (a request whose declared length is
// already too large is refused without reading it), then every multipart file part is measured. false: answered
// with 413 demo_upload_too_large.
func (s *Server) demoUploadCheck(w http.ResponseWriter, r *http.Request) bool {
	t := tenantFrom(r.Context())
	if !t.Settings.Demo {
		return true
	}
	maxBody := int64(DemoUploadMaxBytes + demoUploadOverhead)
	if strings.HasSuffix(r.URL.Path, "/uploads") { // question image editor: edited image + unedited original
		maxBody += DemoUploadMaxBytes
	}
	if r.ContentLength > maxBody {
		slog.InfoContext(r.Context(), "demo upload refused", "bytes", r.ContentLength)
		writeDemoUploadTooLarge(w)
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return false
	}
	if int64(len(body)) > maxBody || multipartFileTooLarge(r.Header.Get("Content-Type"), body) {
		slog.InfoContext(r.Context(), "demo upload refused", "bytes", len(body))
		writeDemoUploadTooLarge(w)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return true
}

// multipartFileTooLarge: a file part of the multipart body is larger than DemoUploadMaxBytes (not multipart or
// unparsable: false – the handler answers that).
func multipartFileTooLarge(contentType string, body []byte) bool {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
		return false
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return false
		}
		n, _ := io.Copy(io.Discard, io.LimitReader(part, DemoUploadMaxBytes+1))
		part.Close()
		if part.FileName() != "" && n > DemoUploadMaxBytes {
			return true
		}
	}
}

func writeDemoUploadTooLarge(w http.ResponseWriter) {
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": errDemoUploadTooLarge, "maxBytes": DemoUploadMaxBytes})
}

// demoLimitsOf: the demo restrictions for GET /api/me (null outside demo tenants) – the client pre-checks uploads
// and shows when a guest session ends.
func demoLimitsOf(t store.Tenant, p auth.Principal) any {
	if !t.Settings.Demo {
		return nil
	}
	out := map[string]any{"uploadMaxBytes": DemoUploadMaxBytes}
	if p.Demo {
		out["sessionEndsAt"] = p.SessionExpiresAt()
	}
	return out
}
