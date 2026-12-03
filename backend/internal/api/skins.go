package api

import (
	"context"
	"slices"

	"github.com/teamguess/backend/internal/store"
)

// Skins (appearance). The web app defines the actual themes (web/src/theme.ts, same ids and the same
// "private" tag); the backend only knows the registry. Private skins are never part of the implicit "all skins"
// set and are only offered when a tenant lists them explicitly or uses one as its default. Only super admins may
// allow or assign a private skin to a tenant. "company" is the tenant's own brand package (brand.go): it exists
// only for tenants that have one – without a package it is dropped from the allowed list and the tenant default
// falls back as if it weren't set.
type skinDef struct {
	ID         string
	Private    bool
	NeedsBrand bool
}

// companySkin renders the tenant's brand package (internal/brand).
const companySkin = "company"

var skinRegistry = []skinDef{
	{ID: "default"},
	{ID: companySkin, Private: true, NeedsBrand: true},
	{ID: "arcade"},
	{ID: "notebook"},
	{ID: "glass"},
	{ID: "rocket"},
	{ID: "slate"},
}

func validSkin(s string) bool { return findSkin(s).ID != "" }

func privateSkin(s string) bool { return findSkin(s).Private }

// usableSkin: known and, for the company skin, backed by a brand package.
func usableSkin(s string, hasBrand bool) bool {
	d := findSkin(s)
	return d.ID != "" && (!d.NeedsBrand || hasBrand)
}

func findSkin(id string) skinDef {
	for _, d := range skinRegistry {
		if d.ID == id {
			return d
		}
	}
	return skinDef{}
}

// skinInfo is what /api/me exposes so the UI can show the skin picker.
type skinInfo struct {
	Allowed       []string `json:"allowed"`       // skins the player may choose (in display order)
	TenantDefault string   `json:"tenantDefault"` // skin used when the player has no (allowed) own choice
	Effective     string   `json:"effective"`     // skin to render
	Choice        string   `json:"choice"`        // the player's stored choice ("" = tenant default)
}

// tenantDefaultSkin resolves the tenant's default skin: its own skin, otherwise the platform default; if an
// allowed list is set and that skin isn't in it, the first allowed skin.
func tenantDefaultSkin(ts store.TenantSettings, platformDefault string, hasBrand bool) string {
	def := platformDefault
	if usableSkin(ts.Skin, hasBrand) {
		def = ts.Skin
	}
	if !usableSkin(def, hasBrand) {
		def = "default"
	}
	if list := usableSkins(ts.AllowedSkins, hasBrand); len(list) > 0 && !slices.Contains(list, def) {
		def = list[0]
	}
	return def
}

// allowedSkins: the explicit list (valid ids, display order), or all public skins plus the tenant default
// (which adds a private skin back for tenants that use it as their default).
func allowedSkins(ts store.TenantSettings, platformDefault string, hasBrand bool) []string {
	if list := usableSkins(ts.AllowedSkins, hasBrand); len(list) > 0 {
		return list
	}
	def := tenantDefaultSkin(ts, platformDefault, hasBrand)
	out := []string{}
	for _, d := range skinRegistry {
		if !d.Private || d.ID == def {
			out = append(out, d.ID)
		}
	}
	return out
}

// resolveSkins: effective skin = the player's choice if the tenant allows it, else the tenant default
// (which falls back to the platform default).
func resolveSkins(ts store.TenantSettings, platformDefault, choice string, hasBrand bool) skinInfo {
	info := skinInfo{Allowed: allowedSkins(ts, platformDefault, hasBrand), TenantDefault: tenantDefaultSkin(ts, platformDefault, hasBrand), Choice: choice}
	info.Effective = info.TenantDefault
	if choice != "" && slices.Contains(info.Allowed, choice) {
		info.Effective = choice
	}
	return info
}

// validSkins filters to known ids, deduplicated, in the canonical order of the registry.
func validSkins(list []string) []string {
	out := []string{}
	for _, d := range skinRegistry {
		if slices.Contains(list, d.ID) {
			out = append(out, d.ID)
		}
	}
	return out
}

// usableSkins: validSkins without the company skin when the tenant has no brand package.
func usableSkins(list []string, hasBrand bool) []string {
	return slices.DeleteFunc(validSkins(list), func(id string) bool { return !usableSkin(id, hasBrand) })
}

// newBrandSkin: does next newly use a skin that needs a brand package (rejected while the tenant has none;
// settings that already reference it may stay – they apply again once a package is uploaded)?
func newBrandSkin(cur, next store.TenantSettings) bool {
	uses := func(ts store.TenantSettings, id string) bool {
		return ts.Skin == id || slices.Contains(ts.AllowedSkins, id)
	}
	for _, d := range skinRegistry {
		if d.NeedsBrand && uses(next, d.ID) && !uses(cur, d.ID) {
			return true
		}
	}
	return false
}

// newPrivateSkins: does next allow or assign a private skin that cur didn't already have? (tenant admins may
// keep what the super admin set up, but not add private skins themselves)
func newPrivateSkins(cur, next store.TenantSettings) bool {
	if privateSkin(next.Skin) && next.Skin != cur.Skin && !slices.Contains(cur.AllowedSkins, next.Skin) {
		return true
	}
	for _, s := range next.AllowedSkins {
		if privateSkin(s) && !slices.Contains(cur.AllowedSkins, s) && s != cur.Skin {
			return true
		}
	}
	return false
}

// validateTenantSkins checks the (merged) tenant skin settings; returns an error code or "".
func validateTenantSkins(ts *store.TenantSettings) string {
	if ts.Skin != "" && !validSkin(ts.Skin) {
		return "invalid_skin"
	}
	for _, s := range ts.AllowedSkins {
		if !validSkin(s) {
			return "invalid_skin"
		}
	}
	ts.AllowedSkins = validSkins(ts.AllowedSkins) // normalized: dedupe + canonical order
	if len(ts.AllowedSkins) > 0 && ts.Skin != "" && !slices.Contains(ts.AllowedSkins, ts.Skin) {
		return "skin_not_allowed"
	}
	return ""
}

func (s *Server) skinsFor(ctx context.Context, t store.Tenant, choice string) skinInfo {
	return resolveSkins(t.Settings, s.defaultSkin(ctx), choice, t.Brand != nil)
}
