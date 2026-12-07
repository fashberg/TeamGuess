package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// ---- Lobby screen (kiosk dashboard) ----
//
// A tenant admin creates a lobby link <tenant URL>/<slug>/dashboard/?authcode=<code>. The page sends the code in
// the X-Lobby-Code header to GET /api/lobby/{slug}, which returns everything one loop of the screen shows
// (leaderboards, quiz questions, join link + QR code). The code authenticates nothing else: no session, no other
// API. Only its SHA-256 hash is stored (lobby_links); rotating/deleting revokes it immediately.
// Images go through per-response handles (/api/lobby/{slug}/media/{loop}/{n}, Redis, lobbyMediaTTL): only the
// photos of exactly the people/questions of that response are reachable, and the real keys stay server-side.

const (
	lobbyCodeHeader   = "X-Lobby-Code"
	lobbyCookie       = "tg_lobby" // the code after the exchange (POST /api/lobby/{slug}/session), path /api/lobby/{slug}
	lobbyCookieAge    = 400 * 24 * time.Hour
	lobbyCodeBytes    = 32 // → 43 URL-safe characters
	lobbyTopN         = 7  // rows per leaderboard: podium + 4 rows, legible from ~4 m
	lobbyGeneralQs    = 3  // 5 questions per loop: general and perspective alternating (G P G P G)
	lobbyPerspectiveQ = 2
	lobbyRequestsHour = 240 // per IP: the screen fetches once per loop (~2.5 min); several screens behind one IP fit easily
	lobbyMediaTTL     = 3 * time.Hour
)

func lobbyCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func newLobbyCode() string {
	b := make([]byte, lobbyCodeBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// lobbyLinkURL: the dashboard page of the tenant host (subdomain mode) or PUBLIC_URL (single mode).
func (s *Server) lobbyLinkURL(slug, code string) string {
	return s.tenantURL(slug) + "/" + url.PathEscape(slug) + "/dashboard/?authcode=" + url.QueryEscape(code)
}

// lobbyLimited: modest per-IP limit for the public lobby endpoint (valid and invalid codes alike).
func (s *Server) lobbyLimited(r *http.Request) bool {
	key := "rl:lobby:" + clientIP(r) + ":" + time.Now().Format("2006010215")
	n, err := s.RDB.Incr(r.Context(), key).Result()
	if err == nil && n == 1 {
		s.RDB.Expire(r.Context(), key, time.Hour)
	}
	return err == nil && n > lobbyRequestsHour
}

// lobbyCookiePath: the lobby cookie is only sent to this tenant's lobby API.
func lobbyCookiePath(r *http.Request) string {
	return "/api/lobby/" + url.PathEscape(chi.URLParam(r, "slug"))
}

// With iframe embedding allowed (lobby_embed.go) and HTTPS, the cookie is SameSite=None + Partitioned (CHIPS): it is
// sent inside the embedding page's iframe, but kept in that top-level site's own cookie jar.
func (s *Server) setLobbyCookie(w http.ResponseWriter, r *http.Request, t store.Tenant, code string, maxAge int) {
	secure := strings.HasPrefix(s.Cfg.PublicURL, "https://")
	c := &http.Cookie{Name: lobbyCookie, Value: code, Path: lobbyCookiePath(r), HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge}
	if maxAge < 0 && secure { // clearing: also drop a partitioned cookie (a partitioned cookie is only replaced by one)
		p := *c
		p.SameSite, p.Partitioned = http.SameSiteNoneMode, true
		http.SetCookie(w, &p)
	} else if t.Settings.LobbyEmbedOrigin != "" && secure {
		c.SameSite, c.Partitioned = http.SameSiteNoneMode, true
	}
	http.SetCookie(w, c)
}

// lobbySession: POST /api/lobby/{slug}/session with X-Lobby-Code – exchanges the link's code for an HttpOnly cookie,
// so the screen can drop ?authcode= from its address bar (reloads authenticate with the cookie).
func (s *Server) lobbySession(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lobbyTenant(w, r)
	if !ok {
		return
	}
	s.setLobbyCookie(w, r, t, strings.TrimSpace(r.Header.Get(lobbyCodeHeader)), int(lobbyCookieAge.Seconds()))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// lobbyTenant resolves {slug} + the code (X-Lobby-Code header, else the lobby cookie) to the tenant; writes the error
// response otherwise (an invalid cookie is cleared).
func (s *Server) lobbyTenant(w http.ResponseWriter, r *http.Request) (store.Tenant, bool) {
	if s.lobbyLimited(r) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return store.Tenant{}, false
	}
	slug, ok := s.hostSlug(r, chi.URLParam(r, "slug"))
	code := strings.TrimSpace(r.Header.Get(lobbyCodeHeader))
	fromCookie := false
	if c, err := r.Cookie(lobbyCookie); code == "" && err == nil {
		code, fromCookie = strings.TrimSpace(c.Value), true
	}
	invalid := func() { // before writing the response: a cookie that no longer works is cleared
		if fromCookie {
			s.setLobbyCookie(w, r, store.Tenant{}, "", -1)
		}
		writeErr(w, http.StatusUnauthorized, "invalid_code")
	}
	if !ok || slug == "" || code == "" {
		invalid()
		return store.Tenant{}, false
	}
	t, err := s.tenantBySlug(r.Context(), strings.ToLower(slug))
	if err != nil {
		invalid() // unknown tenant: same answer as a wrong code
		return t, false
	}
	var valid bool
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		valid, e = store.UseLobbyLink(r.Context(), tx, lobbyCodeHash(code))
		return e
	}); err != nil {
		s.fail(w, r, err)
		return t, false
	}
	if !valid {
		invalid()
		return t, false
	}
	if t.Status == store.TenantInactive {
		writeErr(w, http.StatusForbidden, "tenant_inactive")
		return t, false
	}
	return t, true
}

type lobbyPerson struct {
	Rank       int    `json:"rank"`
	Name       string `json:"name"`
	Photo      string `json:"photo,omitempty"`
	Points     int64  `json:"points"`
	Department string `json:"department,omitempty"`
}

type lobbyOption struct {
	De     string `json:"de"`
	En     string `json:"en"`
	Image  string `json:"image,omitempty"`
	Person bool   `json:"person,omitempty"`
	Newbie bool   `json:"newbie,omitempty"` // started less than 6 weeks ago (🌱 stamp)
}

type lobbyQuestion struct {
	Kind      string        `json:"kind"` // general | perspective (generated for a random player, who is never shown)
	Template  string        `json:"template,omitempty"`
	Category  string        `json:"category,omitempty"`
	TextDe    string        `json:"textDe"`
	TextEn    string        `json:"textEn"`
	Image     string        `json:"image,omitempty"`
	Options   []lobbyOption `json:"options"`
	Correct   int           `json:"correct"`
	PhotoOnly bool          `json:"photoOnly,omitempty"`
	Reveal    *store.Reveal `json:"reveal,omitempty"`
}

// lobbyMedia collects the media keys of one response and hands out handles.
type lobbyMedia struct {
	prefix string // /api/lobby/{slug}/media/{loop}/
	keys   []string
	idx    map[string]int
}

func (m *lobbyMedia) handle(key string) string {
	if key == "" {
		return ""
	}
	n, ok := m.idx[key]
	if !ok {
		n = len(m.keys)
		m.keys = append(m.keys, key)
		m.idx[key] = n
	}
	return m.prefix + strconv.Itoa(n)
}

func (m *lobbyMedia) handlePtr(key *string) string {
	if key == nil {
		return ""
	}
	return m.handle(*key)
}

// lobbyReveal: the reveal without internal ids, images as handles.
func (m *lobbyMedia) reveal(rv *store.Reveal) *store.Reveal {
	if rv == nil {
		return nil
	}
	c := *rv
	c.UserID, c.PersonID, c.SubjectID, c.ManagerID, c.Code = nil, nil, nil, nil, ""
	c.ManagerImage = "" // the lobby card names the manager as text only
	// viewer-relative texts ("deine Großtante", "Anna ist deine …") make no sense for an anonymous audience
	c.Kinship, c.KinshipEn, c.ExplainDe, c.ExplainEn = "", "", "", ""
	c.Image = m.handle(c.Image)
	if len(rv.People) > 0 {
		c.People = make([]store.RevealPerson, len(rv.People))
		for i, p := range rv.People {
			p.ID = uuid.Nil
			p.Image = m.handle(p.Image)
			c.People[i] = p
		}
	}
	return &c
}

// lobby: GET /api/lobby/{slug} (X-Lobby-Code) – the content of one loop of the lobby screen.
func (s *Server) lobby(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lobbyTenant(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	loop := uuid.New()
	media := &lobbyMedia{prefix: "/api/lobby/" + url.PathEscape(t.Slug) + "/media/" + loop.String() + "/", idx: map[string]int{}}

	// Leaderboards: no viewer (uuid.Nil) – hidden, opted-out and deleted people are filtered by the board itself
	board := func(period string) ([]lobbyPerson, error) {
		res, err := s.Board.Top(ctx, t, period, lobbyTopN, uuid.Nil)
		if err != nil {
			return nil, err
		}
		out := make([]lobbyPerson, 0, len(res.Rows))
		for _, row := range res.Rows {
			p := lobbyPerson{Rank: row.Rank, Name: row.Name, Points: row.Points, Photo: media.handlePtr(row.PhotoKey)}
			if row.Department != nil && !t.IsFamily() {
				p.Department = *row.Department
			}
			out = append(out, p)
		}
		return out, nil
	}
	week, err := board(leaderboard.PeriodWeek)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	all, err := board(leaderboard.PeriodAll)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	qs, err := s.Engine.LobbyQuiz(ctx, t, lobbyGeneralQs, lobbyPerspectiveQ)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	quiz := make([]lobbyQuestion, 0, len(qs))
	for _, q := range qs {
		lq := lobbyQuestion{Kind: q.Kind, Template: q.Template, Category: q.Category, TextDe: q.TextDe, TextEn: q.TextEn,
			Image: media.handle(q.Image), Correct: q.Correct, PhotoOnly: q.PhotoOnly, Reveal: media.reveal(q.Reveal)}
		for i, o := range q.Options {
			lq.Options = append(lq.Options, lobbyOption{De: o.De, En: o.En, Image: media.handle(o.Image), Person: o.Person || o.Ref != nil,
				Newbie: i < len(q.Newbies) && q.Newbies[i]})
		}
		quiz = append(quiz, lq)
	}

	if len(media.keys) > 0 {
		b, _ := json.Marshal(media.keys)
		if err := s.RDB.Set(ctx, lobbyMediaKey(loop), b, lobbyMediaTTL).Err(); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	join := s.tenantURL(t.Slug) // the bare domain is enough: "/" leads to the login
	png, err := qrcode.Encode(join, qrcode.Medium, 1024)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"tenant":  map[string]any{"name": t.Name, "slug": t.Slug, "edition": t.Edition, "skin": s.skinFor(ctx, t), "brand": brandOf(t)},
		"joinUrl": join,
		"qr":      "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		"week":    week,
		"all":     all,
		"quiz":    quiz,
	})
}

func lobbyMediaKey(loop uuid.UUID) string { return "lobby:media:" + loop.String() }

// lobbyMediaFile: GET /api/lobby/{slug}/media/{loop}/{n} – an image of a lobby response (handle valid lobbyMediaTTL).
func (s *Server) lobbyMediaFile(w http.ResponseWriter, r *http.Request) {
	loop, err := uuid.Parse(chi.URLParam(r, "loop"))
	n, nerr := strconv.Atoi(chi.URLParam(r, "n"))
	slug, ok := s.hostSlug(r, chi.URLParam(r, "slug"))
	if err != nil || nerr != nil || n < 0 || !ok {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	t, err := s.tenantBySlug(r.Context(), strings.ToLower(slug))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	b, err := s.RDB.Get(r.Context(), lobbyMediaKey(loop)).Bytes()
	var keys []string
	if err != nil || json.Unmarshal(b, &keys) != nil || n >= len(keys) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	key := keys[n]
	// defence in depth: only this tenant's files, never crop originals/sidecars
	if !strings.HasPrefix(key, t.ID.String()+"/") || strings.Contains(key, "..") || storage.IsPhotoSidecar(key) {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.streamMedia(w, r, key, "private, max-age=3600")
}

// ---- Admin: lobby link (tenant admins of the tenant, super admins) ----

func (s *Server) writeLobbyLink(w http.ResponseWriter, l *store.LobbyLink, link, embedOrigin string) {
	if l == nil {
		writeJSON(w, 200, map[string]any{"active": false, "embedOrigin": embedOrigin})
		return
	}
	out := map[string]any{"active": true, "createdAt": l.CreatedAt, "lastUsedAt": l.LastUsedAt, "embedOrigin": embedOrigin}
	if link != "" {
		out["link"] = link // only right after creating/rotating: the code itself is not stored
	}
	writeJSON(w, 200, out)
}

func (s *Server) adminGetLobbyLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	var l store.LobbyLink
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		l, e = store.GetLobbyLink(r.Context(), tx)
		return e
	})
	if errors.Is(err, store.ErrNotFound) {
		s.writeLobbyLink(w, nil, "", t.Settings.LobbyEmbedOrigin)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeLobbyLink(w, &l, "", t.Settings.LobbyEmbedOrigin)
}

// adminCreateLobbyLink creates or rotates the link (the previous one stops working).
func (s *Server) adminCreateLobbyLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	if t.Settings.Demo { // demo tenants: no links into the tenant
		writeErr(w, http.StatusForbidden, errDemoForbidden)
		return
	}
	code := newLobbyCode()
	var l store.LobbyLink
	var rotated bool
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		_, e := store.GetLobbyLink(r.Context(), tx)
		rotated = e == nil
		if err := store.SetLobbyLink(r.Context(), tx, t.ID, lobbyCodeHash(code), principal(r).UserID); err != nil {
			return err
		}
		l, e = store.GetLobbyLink(r.Context(), tx)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := "audit: lobby screen link created"
	if rotated {
		msg = "audit: lobby screen link rotated"
	}
	slog.InfoContext(r.Context(), msg, "tenant", t.ID, "by", principal(r).UserID, "critical", true)
	s.writeLobbyLink(w, &l, s.lobbyLinkURL(t.Slug, code), t.Settings.LobbyEmbedOrigin)
}

func (s *Server) adminDeleteLobbyLink(w http.ResponseWriter, r *http.Request) {
	t, ok := s.inviteLinkTenant(w, r)
	if !ok {
		return
	}
	var deleted bool
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		deleted, e = store.DeleteLobbyLink(r.Context(), tx)
		return e
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	if deleted {
		slog.InfoContext(r.Context(), "audit: lobby screen link revoked", "tenant", t.ID, "by", principal(r).UserID, "critical", true)
	}
	s.writeLobbyLink(w, nil, "", t.Settings.LobbyEmbedOrigin)
}
