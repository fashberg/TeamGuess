package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/brand"
	"github.com/teamguess/backend/internal/store"
)

// Company skin ("brand package", internal/brand): a super admin uploads a ZIP (skin.json + logos, favicon, app
// icon, font) per tenant; the web app renders the private "company" skin from it. The package lives in
// tenant_brands (normalized archive), its files are public under a versioned URL so the skin also applies on
// the login page, the lobby screen and in the PWA manifest:
//
//	GET    /api/brand/{slug}/{version}/{file}     public asset (immutable while the version matches)
//	GET    /api/admin/tenants/{id}/brand          super admin: download the stored package
//	PUT    /api/admin/tenants/{id}/brand          super admin: upload (multipart "file"), replaces the package
//	DELETE /api/admin/tenants/{id}/brand          super admin: remove (the company skin falls back to the default)

// brandView: the brand as the web app gets it (with /me, the public tenant info and the lobby): skin.json with
// the file names replaced by asset URLs.
type brandView struct {
	Name      string        `json:"name"`
	Version   string        `json:"version"`
	Logo      *brand.Logo   `json:"logo,omitempty"`
	Favicon   string        `json:"favicon,omitempty"`
	Icon      string        `json:"icon,omitempty"`
	Font      *brandFont    `json:"font,omitempty"`
	Radius    *int          `json:"radius,omitempty"`
	HeroStyle string        `json:"heroStyle,omitempty"`
	Gradient  []string      `json:"gradient,omitempty"`
	Light     *brand.Colors `json:"light,omitempty"`
	Dark      *brand.Colors `json:"dark,omitempty"`
}

type brandFont struct {
	Family string `json:"family"`
	URL    string `json:"url"`
	Format string `json:"format"` // @font-face format(): woff2 | woff | truetype | opentype
}

// brandOf: the tenant's brand for the web app (nil = no package).
func brandOf(t store.Tenant) *brandView {
	if t.Brand == nil {
		return nil
	}
	var m brand.Manifest
	if json.Unmarshal(t.Brand.Manifest, &m) != nil || m.Name == "" {
		return nil
	}
	url := func(file string) string {
		if file == "" {
			return ""
		}
		return "/api/brand/" + t.Slug + "/" + t.Brand.Version + "/" + file
	}
	v := &brandView{Name: m.Name, Version: t.Brand.Version, Favicon: url(m.Favicon), Icon: url(m.Icon), Radius: m.Radius,
		HeroStyle: m.HeroStyle, Gradient: m.Gradient, Light: m.Light, Dark: m.Dark}
	if m.Logo != nil {
		light, dark := m.Logo.Light, m.Logo.Dark
		if light == "" {
			light = dark
		}
		if dark == "" {
			dark = light
		}
		v.Logo = &brand.Logo{Light: url(light), Dark: url(dark)}
	}
	if m.Font != nil {
		v.Font = &brandFont{Family: m.Font.Family, URL: url(m.Font.File), Format: brand.FontFormat(m.Font.File)}
	}
	return v
}

// ---- public assets ----

// brandFiles caches opened packages (tenant + version → files); versions are content hashes, so entries never
// go stale – the map only needs a size bound.
var brandFiles = struct {
	sync.Mutex
	m map[string]map[string][]byte
}{m: map[string]map[string][]byte{}}

const brandCacheEntries = 32

func (s *Server) brandPackageFiles(r *http.Request, tenantID uuid.UUID) (string, map[string][]byte, error) {
	version, pkg, err := store.TenantBrandPackage(r.Context(), s.DB.Sys, tenantID)
	if err != nil {
		return "", nil, err
	}
	key := tenantID.String() + "/" + version
	brandFiles.Lock()
	files, ok := brandFiles.m[key]
	brandFiles.Unlock()
	if ok {
		return version, files, nil
	}
	if files, err = brand.Open(pkg); err != nil {
		return "", nil, err
	}
	brandFiles.Lock()
	if len(brandFiles.m) >= brandCacheEntries {
		clear(brandFiles.m)
	}
	brandFiles.m[key] = files
	brandFiles.Unlock()
	return version, files, nil
}

// cachedBrandFiles: files of the tenant's current version from the cache without touching the package column.
func cachedBrandFiles(tenantID uuid.UUID, version string) (map[string][]byte, bool) {
	brandFiles.Lock()
	defer brandFiles.Unlock()
	f, ok := brandFiles.m[tenantID.String()+"/"+version]
	return f, ok
}

// brandAsset: GET /api/brand/{slug}/{version}/{file} – public (login page, lobby, manifest). On a tenant host only
// that tenant's files. A different version than the current one serves the current file uncached (stale page).
func (s *Server) brandAsset(w http.ResponseWriter, r *http.Request) {
	slug, ok := s.hostSlug(r, chi.URLParam(r, "slug"))
	file, version := chi.URLParam(r, "file"), chi.URLParam(r, "version")
	ctype := brand.ContentType(file)
	if !ok || !brand.ValidName(file) || ctype == "" {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	t, err := s.tenantBySlug(r.Context(), slug)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	var files map[string][]byte
	current := ""
	if t.Brand != nil && t.Brand.Version == version {
		files, _ = cachedBrandFiles(t.ID, version)
		current = version
	}
	if files == nil {
		if current, files, err = s.brandPackageFiles(r, t.ID); err != nil {
			writeErr(w, http.StatusNotFound, "not_found")
			return
		}
	}
	data, ok := files[file]
	if !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	if current == version {
		h.Set("Cache-Control", "public, max-age=86400") // static content is cached for at most 24 h
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	// SVGs opened directly: no script, no external loads (they are validated on upload as well)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-site")
	http.ServeContent(w, r, file, time.Time{}, bytes.NewReader(data))
}

// ---- super admin ----

func (s *Server) brandTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	if !requireSuper(w, r) {
		return store.Tenant{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return store.Tenant{}, false
	}
	return t, true
}

// adminGetBrand: download the stored (normalized) package – edit it and upload it again.
func (s *Server) adminGetBrand(w http.ResponseWriter, r *http.Request) {
	t, ok := s.brandTenant(w, r)
	if !ok {
		return
	}
	_, pkg, err := store.TenantBrandPackage(r.Context(), s.DB.Sys, t.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+t.Slug+`-skin.zip"`)
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(pkg)
}

// adminPutBrand: upload a package (multipart field "file"); validation errors → 400 with code + detail.
func (s *Server) adminPutBrand(w http.ResponseWriter, r *http.Request) {
	t, ok := s.brandTenant(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, brand.MaxUploadBytes+64<<10)
	f, _, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, brand.ErrTooLarge)
			return
		}
		writeErr(w, 400, "file_missing")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, brand.MaxUploadBytes+1))
	if err != nil {
		writeErr(w, 400, "file_missing")
		return
	}
	pkg, err := brand.Parse(data)
	if err != nil {
		if e, ok := brand.ErrorOf(err); ok {
			writeJSON(w, 400, map[string]string{"error": e.Code, "detail": e.Detail})
			return
		}
		s.fail(w, r, err)
		return
	}
	manifest, err := json.Marshal(pkg.Manifest)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := principal(r)
	if err := store.SetTenantBrand(r.Context(), s.DB.Sys, t.ID, pkg.Version, manifest, pkg.Zip, p.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(t.ID)
	slog.InfoContext(r.Context(), "audit: brand package uploaded", "tenant", t.ID.String(), "by", p.UserID, "name", pkg.Manifest.Name,
		"version", pkg.Version, "bytes", len(pkg.Zip), "critical", true)
	t.Brand = &store.TenantBrand{Version: pkg.Version, Manifest: manifest}
	writeJSON(w, 200, map[string]any{"brand": brandOf(t)})
}

// adminDeleteBrand: remove the package; tenant settings that reference the company skin stay (they apply again
// after a new upload) and resolve to the tenant default meanwhile.
func (s *Server) adminDeleteBrand(w http.ResponseWriter, r *http.Request) {
	t, ok := s.brandTenant(w, r)
	if !ok {
		return
	}
	existed, err := store.DeleteTenantBrand(r.Context(), s.DB.Sys, t.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.invalidateTenant(t.ID)
	if existed {
		slog.InfoContext(r.Context(), "audit: brand package removed", "tenant", t.ID.String(), "by", principal(r).UserID, "critical", true)
	}
	writeJSON(w, 200, map[string]any{"brand": nil})
}
