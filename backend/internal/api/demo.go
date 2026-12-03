package api

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/seed"
	"github.com/teamguess/backend/internal/store"
)

// ---- Demo tenants (settings.demo): anonymous guests, demo directory, shared AI pool ----

// demoEnterPerHour: guest accounts per IP and hour (POST /api/auth/demo/enter).
const demoEnterPerHour = 10

// demoReady: tenant is a demo tenant and open → the login page only shows "Enter demo".
func demoReady(t store.Tenant) bool { return t.Settings.Demo && t.Open() }

// guestName: "Gast 4821" / "Guest 4821".
func guestName(lang string, n int) string {
	if lang == "de" {
		return fmt.Sprintf("Gast %04d", n)
	}
	return fmt.Sprintf("Guest %04d", n)
}

// requestLang: "de" or "en" from the request body, otherwise from Accept-Language (default en).
func requestLang(r *http.Request, want string) string {
	if want == "de" || want == "en" {
		return want
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language"))), "de") {
		return "de"
	}
	return "en"
}

// demoEnter creates a new guest player in a demo tenant and signs them in. Host-aware like the other logins
// (tenant host: only that tenant; landing page: no logins), rate-limited per IP.
func (s *Server) demoEnter(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tenant string `json:"tenant"`
		Lang   string `json:"lang"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if s.host(r).Mode == hostLanding {
		writeErr(w, http.StatusForbidden, "wrong_host")
		return
	}
	slug, ok := s.hostSlug(r, in.Tenant)
	if !ok || slug == "" {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	t, err := store.GetTenantBySlug(r.Context(), s.DB.Sys, strings.ToLower(strings.TrimSpace(slug)))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if !t.Settings.Demo {
		writeErr(w, http.StatusNotFound, "not_demo_tenant")
		return
	}
	if !t.Open() {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return
	}
	if code := s.loginHostError(r, t.ID, store.RolePlayer); code != "" {
		writeErr(w, http.StatusForbidden, code)
		return
	}
	// Local development (DEV_AUTH: anyone can sign in as anybody anyway) is exempt so E2E runs don't hit the limit
	if !s.Cfg.DevAuth && s.limit(r.Context(), "demo:enter:"+clientIP(r), demoEnterPerHour, time.Hour) {
		w.Header().Set("Retry-After", "3600")
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	lang := requestLang(r, in.Lang)
	var userID uuid.UUID
	err = s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		name := guestName(lang, rand.IntN(10000))
		for i := 0; i < 5; i++ { // best effort: a free number (nothing breaks with duplicates)
			if taken, err := store.GuestNameTaken(r.Context(), tx, name); err != nil || !taken {
				break
			}
			name = guestName(lang, rand.IntN(10000))
		}
		var err error
		if userID, err = store.CreateGuest(r.Context(), tx, t.ID, name); err != nil {
			return err
		}
		st, err := store.GetSettings(r.Context(), tx, userID, t.ID)
		if err != nil {
			return err
		}
		st.Locale = lang
		return store.SaveSettings(r.Context(), tx, st)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// No invite code: guests must not farm referral points
	s.Engine.OnLogin(r.Context(), t, userID, "")
	s.Engine.WarmDistances(t.ID, userID)
	// Demo: the session ends auth.DemoSessionAge after this login (absolute); the guest's data and uploads are purged
	// afterwards (game.CleanupExpiredGuests)
	if err := s.Sessions.Create(r.Context(), w, auth.Principal{UserID: userID, TenantID: t.ID, Role: store.RolePlayer, Demo: true}); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "demo guest created", "tenant", t.Slug)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// demoTenant loads a tenant for the super admin demo actions (404 unknown, 400 not a demo tenant).
func (s *Server) demoTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	if !requireSuper(w, r) {
		return store.Tenant{}, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, 400, "bad_id")
		return store.Tenant{}, false
	}
	t, err := store.GetTenant(r.Context(), s.DB.Sys, id)
	if err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if !t.Settings.Demo {
		writeErr(w, 400, "not_demo_tenant")
		return t, false
	}
	return t, true
}

// adminDemoData (super admin): replace the demo tenant's fictional colleagues (seed.GenerateDemoDirectory) or,
// for family edition demo tenants, the demo family (seed.GenerateDemoFamily).
func (s *Server) adminDemoData(w http.ResponseWriter, r *http.Request) {
	t, ok := s.demoTenant(w, r)
	if !ok {
		return
	}
	lockKey := "demo:generate:" + t.ID.String()
	if ok, err := s.RDB.SetNX(r.Context(), lockKey, "1", 10*time.Minute).Result(); err == nil && !ok {
		writeErr(w, http.StatusConflict, "already_running")
		return
	}
	// Photos are downloaded – don't abort halfway if the client goes away
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
	defer cancel()
	defer s.RDB.Del(context.WithoutCancel(r.Context()), lockKey)
	var n int
	var err error
	if t.IsFamily() { // family edition: the demo family (35 persons incl. pets)
		n, err = seed.GenerateDemoFamily(ctx, s.DB, s.Storage, t)
	} else {
		n, err = seed.GenerateDemoDirectory(ctx, s.DB, s.Storage, t, seed.DemoDirectorySize)
	}
	s.Engine.InvalidateDirectory(t.ID)
	s.invalidateTenant(t.ID)
	s.dropDemoSnapshot(ctx, t.ID) // the nightly reset snapshots the new data (demo_reset.go)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: demo data generated", "tenant", t.Slug, "by", principal(r).UserID, "people", n)
	writeJSON(w, 200, map[string]int{"people": n})
}

// adminDemoAIReset (super admin): refill the demo tenant's shared AI pool.
func (s *Server) adminDemoAIReset(w http.ResponseWriter, r *http.Request) {
	t, ok := s.demoTenant(w, r)
	if !ok {
		return
	}
	if err := store.ResetDemoAI(r.Context(), s.DB.Sys, t.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "audit: demo ai pool reset", "tenant", t.Slug, "by", principal(r).UserID)
	writeJSON(w, 200, game.AIQuota{Used: 0, Limit: game.DemoAIPool, Pool: true})
}
