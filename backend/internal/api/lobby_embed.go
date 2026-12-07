package api

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Lobby screen in an iframe ----
//
// A tenant admin may allow exactly one origin (e.g. an intranet page) to embed the lobby screen /<slug>/dashboard.
// The web middleware asks GET /api/lobby/{slug}/embed and then sends `frame-ancestors 'self' <origin>` instead of
// 'none' and no X-Frame-Options for that page; the lobby cookie becomes SameSite=None + Partitioned (lobby.go).
// Nothing else of the app can be framed.

// embedOriginRe: https://host[:port] or https://*.domain[:port] – no path, query, credentials or wildcards elsewhere.
var embedOriginRe = regexp.MustCompile(`^https://(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(:[0-9]{1,5})?$`)
var embedOriginDevRe = regexp.MustCompile(`^http://(localhost|127\.0\.0\.1|[a-z0-9.-]+\.lvh\.me)(:[0-9]{1,5})?$`)

// normalizeEmbedOrigin trims, lower-cases and drops a trailing slash; ok=false if it is no valid origin.
func (s *Server) normalizeEmbedOrigin(in string) (string, bool) {
	o := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in)), "/")
	if o == "" {
		return "", true
	}
	if len(o) > 253 {
		return "", false
	}
	if embedOriginRe.MatchString(o) {
		// a wildcard needs a domain with at least two labels below it (https://*.example.com, not https://*.com)
		if !strings.HasPrefix(o, "https://*.") || strings.Count(o, ".") >= 2 {
			return o, true
		}
		return "", false
	}
	if s.Cfg.DevAuth && embedOriginDevRe.MatchString(o) {
		return o, true
	}
	return "", false
}

// lobbyEmbed: GET /api/lobby/{slug}/embed – public: the origin allowed to frame the dashboard ("" = none).
// It is no secret: the dashboard page sends it in its CSP header anyway.
func (s *Server) lobbyEmbed(w http.ResponseWriter, r *http.Request) {
	origin := ""
	if slug, ok := s.hostSlug(r, chi.URLParam(r, "slug")); ok && slug != "" {
		if t, err := s.tenantBySlug(r.Context(), strings.ToLower(slug)); err == nil && t.Status != store.TenantInactive {
			origin = t.Settings.LobbyEmbedOrigin
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"origin": origin})
}

// adminPutLobbyEmbed: PUT /api/admin/tenants/{id}/lobby-link/embed {origin} – "" = no embedding.
func (s *Server) adminPutLobbyEmbed(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	var in struct {
		Origin string `json:"origin"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	origin, valid := s.normalizeEmbedOrigin(in.Origin)
	if !valid {
		writeErr(w, http.StatusBadRequest, "invalid_origin")
		return
	}
	if t.Settings.Demo && origin != "" {
		writeErr(w, http.StatusForbidden, errDemoForbidden)
		return
	}
	if err := store.SetLobbyEmbedOrigin(r.Context(), s.DB.Sys, t.ID, origin); err != nil {
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(t.ID)
	if origin != t.Settings.LobbyEmbedOrigin {
		slog.InfoContext(r.Context(), "audit: lobby screen embedding changed", "tenant", t.ID, "from", t.Settings.LobbyEmbedOrigin,
			"to", origin, "by", principal(r).UserID, "critical", true)
	}
	writeJSON(w, 200, map[string]string{"embedOrigin": origin})
}
