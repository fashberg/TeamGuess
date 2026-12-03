package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/teamguess/backend/internal/store"
)

// Platform default skin (platform_settings "appearance"): applies to pages without tenant context
// (login, invite) and to tenants without their own skin. Briefly cached (multiple replicas: ≤30 s delay).

var skinCache struct {
	sync.Mutex
	value  string
	loaded time.Time
}

func (s *Server) defaultSkin(ctx context.Context) string {
	skinCache.Lock()
	defer skinCache.Unlock()
	if time.Since(skinCache.loaded) < 30*time.Second {
		return skinCache.value
	}
	v := "default"
	if raw, err := store.GetPlatformSetting(ctx, s.DB.Sys, "appearance"); err == nil {
		var a struct {
			DefaultSkin string `json:"defaultSkin"`
		}
		if json.Unmarshal(raw, &a) == nil && validSkin(a.DefaultSkin) && !privateSkin(a.DefaultSkin) {
			v = a.DefaultSkin
		}
	}
	skinCache.value, skinCache.loaded = v, time.Now()
	return v
}

// skinFor: the tenant's default skin (own skin, otherwise the platform default skin; see skins.go).
func (s *Server) skinFor(ctx context.Context, t store.Tenant) string {
	return tenantDefaultSkin(t.Settings, s.defaultSkin(ctx), t.Brand != nil)
}

func (s *Server) adminGetAppearance(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	writeJSON(w, 200, map[string]string{"defaultSkin": s.defaultSkin(r.Context())})
}

func (s *Server) adminPutAppearance(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var in struct {
		DefaultSkin string `json:"defaultSkin"`
	}
	if err := decode(r, &in); err != nil || !validSkin(in.DefaultSkin) || privateSkin(in.DefaultSkin) { // private skins belong to one tenant
		writeErr(w, 400, "invalid_skin")
		return
	}
	raw, _ := json.Marshal(in)
	if err := store.SetPlatformSetting(r.Context(), s.DB.Sys, "appearance", raw); err != nil {
		s.fail(w, r, err)
		return
	}
	skinCache.Lock()
	skinCache.loaded = time.Time{}
	skinCache.Unlock()
	writeJSON(w, 200, in)
}
