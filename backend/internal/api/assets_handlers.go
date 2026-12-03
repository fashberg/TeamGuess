package api

import (
	"bytes"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/teamguess/backend/internal/assets"
)

// audioAsset: GET /api/media/audio/{file} – music/sounds only for signed-in people (supports Range).
func (s *Server) audioAsset(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "file")
	if !strings.HasSuffix(name, ".mp3") || strings.ContainsAny(name, `/\`) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.serveAsset(w, r, "audio/"+name, "audio/mpeg", "private, max-age=604800")
}

// sbom: GET /api/about/sbom – dependencies + licenses (about page), signed-in only.
func (s *Server) sbom(w http.ResponseWriter, r *http.Request) {
	s.serveAsset(w, r, "sbom.json", "application/json", "private, max-age=3600")
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name, contentType, cache string) {
	data, etag, ok := assets.File(name)
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
