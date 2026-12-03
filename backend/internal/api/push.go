package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/store"
)

// ---- Web Push for chat messages ----
//
// Devices subscribe with the browser's Push API (web/public/sw.js shows the notifications); the backend signs pushes
// with a VAPID key pair generated once per installation and stored in platform_settings "webpush" (private key
// encrypted with secret.Box) – no deploy configuration needed. Pushes carry only the sender's name, the group title
// and whether the message is a photo: message texts are never decrypted, sent or logged here.
//
// Endpoints (signed in; visitors and impersonating admins can't subscribe):
//   GET    /api/push/key                 → {publicKey} (VAPID application server key, base64url)
//   GET    /api/push/subscriptions       → {devices: [{id, label, createdAt, lastUsedAt}]}
//   POST   /api/push/subscriptions       {endpoint, keys: {p256dh, auth}} → {id} (upsert of this device)
//   POST   /api/push/unsubscribe         {endpoint} → {ok} (this device)
//   DELETE /api/push/subscriptions/{id}  → {ok} (one of the own devices)

const (
	pushSettingKey      = "webpush"
	pushCoalesce        = 30 * time.Second // max. one push per conversation and recipient within this window
	pushTTL             = 12 * 60 * 60     // seconds the push service keeps an undelivered notification
	pushSendTimeout     = 20 * time.Second // all deliveries of one message
	pushRequestTimeout  = 10 * time.Second // one delivery
	pushMaxDevices      = 20               // per account; older devices are dropped
	pushMaxEndpointSize = 2048
)

// pushHostSuffixes: push services the backend delivers to (Chrome/Edge/Opera/Samsung via FCM, Firefox via Mozilla
// autopush, Safari/iOS via Apple, legacy Edge via WNS). Endpoints come from clients, so anything else is refused –
// the server must never POST to arbitrary URLs (SSRF).
var pushHostSuffixes = []string{"fcm.googleapis.com", "android.googleapis.com", "push.services.mozilla.com",
	"push.apple.com", "notify.windows.com"}

// pushEndpointAllowed validates a subscription endpoint (tests replace it to deliver to an httptest server).
var pushEndpointAllowed = func(raw string) bool {
	if len(raw) > pushMaxEndpointSize {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, sfx := range pushHostSuffixes {
		if host == sfx || strings.HasSuffix(host, "."+sfx) {
			return true
		}
	}
	return false
}

// pushState: VAPID keys (loaded lazily) and the HTTP client for deliveries.
type pushState struct {
	mu      sync.Mutex
	public  string
	private string
	client  webpush.HTTPClient // nil = default client with pushRequestTimeout
}

type vapidSetting struct {
	PublicKey     string `json:"publicKey"`
	PrivateKeyEnc string `json:"privateKeyEnc"`
}

// vapidKeys returns the installation's VAPID key pair, generating and storing it on first use. A stored pair that
// can't be decrypted (ENCRYPTION_KEY changed) is replaced: devices notice the new public key and subscribe again.
func (s *Server) vapidKeys(ctx context.Context) (public, private string, err error) {
	s.push.mu.Lock()
	defer s.push.mu.Unlock()
	if s.push.public != "" {
		return s.push.public, s.push.private, nil
	}
	raw, err := store.GetPlatformSetting(ctx, s.DB.Sys, pushSettingKey)
	switch {
	case errors.Is(err, store.ErrNotFound):
		b, gerr := s.newVAPIDSetting()
		if gerr != nil {
			return "", "", gerr
		}
		raw, err = store.InsertPlatformSettingIfAbsent(ctx, s.DB.Sys, pushSettingKey, b) // another instance may win
		if err == nil {
			slog.InfoContext(ctx, "audit: web push VAPID keys generated", "tenant", "", "critical", true)
		}
	case err != nil:
		return "", "", err
	}
	if err != nil {
		return "", "", err
	}
	var st vapidSetting
	if err := json.Unmarshal(raw, &st); err != nil {
		return "", "", err
	}
	priv, derr := s.Box.Decrypt(st.PrivateKeyEnc)
	if derr != nil || st.PublicKey == "" {
		b, gerr := s.newVAPIDSetting()
		if gerr != nil {
			return "", "", gerr
		}
		if err := store.SetPlatformSetting(ctx, s.DB.Sys, pushSettingKey, b); err != nil {
			return "", "", err
		}
		slog.WarnContext(ctx, "audit: web push VAPID keys replaced (stored keys not decryptable)", "tenant", "", "critical", true)
		_ = json.Unmarshal(b, &st)
		if priv, derr = s.Box.Decrypt(st.PrivateKeyEnc); derr != nil {
			return "", "", derr
		}
	}
	s.push.public, s.push.private = st.PublicKey, priv
	return st.PublicKey, priv, nil
}

// newVAPIDSetting: a fresh key pair as stored in platform_settings (private key encrypted).
func (s *Server) newVAPIDSetting() (json.RawMessage, error) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return nil, err
	}
	enc, err := s.Box.Encrypt(priv)
	if err != nil {
		return nil, err
	}
	return json.Marshal(vapidSetting{PublicKey: pub, PrivateKeyEnc: enc})
}

func (s *Server) pushKey(w http.ResponseWriter, r *http.Request) {
	pub, _, err := s.vapidKeys(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"publicKey": pub})
}

func (s *Server) pushList(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var devs []store.PushSubscription
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		devs, e = store.PushSubscriptionsOf(r.Context(), tx, p.UserID)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if devs == nil {
		devs = []store.PushSubscription{}
	}
	writeJSON(w, 200, map[string]any{"devices": devs})
}

// validPushKey: base64url (padded or not) of exactly n bytes.
func validPushKey(v string, n int) bool {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
	return err == nil && len(b) == n
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if !validPushKey(in.Keys.P256dh, 65) || !validPushKey(in.Keys.Auth, 16) {
		writeErr(w, 400, "invalid_subscription")
		return
	}
	if !pushEndpointAllowed(in.Endpoint) {
		host := ""
		if u, err := url.Parse(in.Endpoint); err == nil {
			host = u.Hostname()
		}
		slog.WarnContext(r.Context(), "push subscription refused: unknown push service", "tenant", t.ID, "host", host)
		writeErr(w, 400, "unsupported_push_service")
		return
	}
	if s.limit(r.Context(), "pushsub:"+p.UserID.String(), 30, time.Hour) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	var id uuid.UUID
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var e error
		if id, e = store.UpsertPushSubscription(r.Context(), tx, t.ID, p.UserID, in.Endpoint, in.Keys.P256dh, in.Keys.Auth,
			pushDeviceLabel(r.UserAgent()), s.Sessions.CurrentRef(r)); e != nil {
			return e
		}
		_, e = tx.Exec(r.Context(), `DELETE FROM push_subscriptions WHERE user_id=$1 AND id NOT IN
			(SELECT id FROM push_subscriptions WHERE user_id=$1 ORDER BY created_at DESC LIMIT $2)`, p.UserID, pushMaxDevices)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slog.InfoContext(r.Context(), "push subscription saved", "tenant", t.ID, "user", p.UserID)
	writeJSON(w, 200, map[string]any{"id": id})
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decode(r, &in); err != nil || in.Endpoint == "" {
		writeErr(w, 400, "bad_request")
		return
	}
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		_, e := store.DeletePushEndpoint(r.Context(), tx, p.UserID, in.Endpoint)
		return e
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) pushDelete(w http.ResponseWriter, r *http.Request) {
	p, t := principal(r), tenantFrom(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		return store.DeletePushSubscription(r.Context(), tx, p.UserID, id)
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// pushLogout: logging out of a session removes the push subscriptions that session registered (that device stops
// getting notifications for the account). Best effort – a failure is only logged.
func (s *Server) pushLogout(ctx context.Context, tenantID uuid.UUID, sessionRef string) {
	if sessionRef == "" {
		return
	}
	if err := s.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, e := store.DeletePushBySession(ctx, tx, sessionRef)
		return e
	}); err != nil {
		slog.WarnContext(ctx, "push logout cleanup", "tenant", tenantID, "err", err)
	}
}

// pushDeviceLabel: a short, non-identifying label of the device from the user agent ("Chrome · Android").
func pushDeviceLabel(ua string) string {
	browser := "Browser"
	switch {
	case strings.Contains(ua, "Edg/") || strings.Contains(ua, "EdgA/") || strings.Contains(ua, "EdgiOS/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/") || strings.Contains(ua, "Opera"):
		browser = "Opera"
	case strings.Contains(ua, "SamsungBrowser/"):
		browser = "Samsung Internet"
	case strings.Contains(ua, "Firefox/") || strings.Contains(ua, "FxiOS/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/") || strings.Contains(ua, "CriOS/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	os := ""
	switch {
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad") || strings.Contains(ua, "iPod"):
		os = "iOS"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Mac OS X") || strings.Contains(ua, "Macintosh"):
		os = "macOS"
	case strings.Contains(ua, "CrOS"):
		os = "ChromeOS"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	}
	if os == "" {
		return browser
	}
	return browser + " · " + os
}

// chatPushPayload: what the service worker gets (it builds the localized text itself). No message content.
type chatPushPayload struct {
	Type           string    `json:"type"` // "chat"
	ConversationID uuid.UUID `json:"conversationId"`
	Sender         string    `json:"sender"`
	Group          *string   `json:"group,omitempty"` // group chats: the group title
	Photo          bool      `json:"photo"`
	Lang           string    `json:"lang,omitempty"` // de | en | "" (= the browser's language)
	URL            string    `json:"url"`
}

// notifyChatPush sends a Web Push about a new chat message in conversationID to the recipients' subscribed devices
// (call it after the message is committed, with all conversation members except the sender – also for groups).
// photo = the message has a photo (body "Foto"/"Photo" instead of "Neue Nachricht"/"New message"). Recipients who
// switched chat pushes off, muted the conversation or are no active members are skipped; per conversation and
// recipient at most one push per pushCoalesce (later notifications replace the earlier one on the device anyway).
// Never called for impersonating or visiting sessions. Delivery runs in the background; it never blocks the request.
func (s *Server) notifyChatPush(ctx context.Context, t store.Tenant, conversationID, senderID uuid.UUID, recipients []uuid.UUID, photo bool) {
	if p, ok := auth.FromContext(ctx); ok && (p.Impersonation != nil || p.Visitor != nil) {
		return
	}
	if len(recipients) == 0 || t.Settings.Demo {
		return
	}
	bg := logs.Detach(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(bg, pushSendTimeout)
		defer cancel()
		if err := s.sendChatPush(ctx, t, conversationID, senderID, recipients, photo); err != nil {
			slog.WarnContext(ctx, "chat push failed", "tenant", t.ID, "err", err)
		}
	}()
}

// sendChatPush: the synchronous part of notifyChatPush (tests call it directly).
func (s *Server) sendChatPush(ctx context.Context, t store.Tenant, convID, senderID uuid.UUID, recipients []uuid.UUID, photo bool) error {
	var targets []store.PushTarget
	var senderName string
	var group *string
	err := s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		var e error
		if targets, e = store.ChatPushTargets(ctx, tx, convID, senderID, recipients); e != nil || len(targets) == 0 {
			return e
		}
		kind, title, e := store.ChatConvLabel(ctx, tx, convID)
		if e != nil {
			return e
		}
		if kind != store.ChatDirect && title != nil && *title != "" {
			group = title
		}
		return tx.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, senderID).Scan(&senderName)
	})
	if err != nil || len(targets) == 0 {
		return err
	}
	pub, priv, err := s.vapidKeys(ctx)
	if err != nil {
		return err
	}
	allowed := map[uuid.UUID]bool{} // recipient → passed the coalescing window
	var ok, gone []uuid.UUID
	for _, tg := range targets {
		pass, seen := allowed[tg.UserID]
		if !seen {
			pass = s.pushWindowFree(ctx, convID, tg.UserID)
			allowed[tg.UserID] = pass
		}
		if !pass {
			continue
		}
		lang := ""
		if tg.Locale == "de" || tg.Locale == "en" {
			lang = tg.Locale
		}
		payload, _ := json.Marshal(chatPushPayload{Type: "chat", ConversationID: convID, Sender: senderName, Group: group,
			Photo: photo, Lang: lang, URL: "/chat/" + convID.String()})
		status, err := s.deliverPush(ctx, tg.PushSubscription, payload, pub, priv, strings.ReplaceAll(convID.String(), "-", ""))
		switch {
		case err != nil:
			slog.WarnContext(ctx, "chat push delivery", "tenant", t.ID, "user", tg.UserID, "err", err)
		case status == http.StatusNotFound || status == http.StatusGone:
			gone = append(gone, tg.ID)
		case status >= 200 && status < 300:
			ok = append(ok, tg.ID)
		default:
			slog.WarnContext(ctx, "chat push rejected", "tenant", t.ID, "user", tg.UserID, "status", status, "label", tg.Label)
		}
	}
	if len(ok) == 0 && len(gone) == 0 {
		return nil
	}
	return s.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		for _, id := range gone {
			if err := store.DropPushSubscription(ctx, tx, id); err != nil {
				return err
			}
		}
		if len(gone) > 0 {
			slog.InfoContext(ctx, "push subscriptions expired", "tenant", t.ID, "count", len(gone))
		}
		return store.TouchPushSubscriptions(ctx, tx, ok)
	})
}

// pushWindowFree: claims the coalescing window of (conversation, recipient); false = a push went out recently.
func (s *Server) pushWindowFree(ctx context.Context, convID, userID uuid.UUID) bool {
	if s.RDB == nil {
		return true
	}
	ok, err := s.RDB.SetNX(ctx, "chatpush:"+convID.String()+":"+userID.String(), 1, pushCoalesce).Result()
	return err != nil || ok // Redis down: rather notify than stay silent
}

// deliverPush encrypts (RFC 8291) and posts one notification; returns the push service's HTTP status.
func (s *Server) deliverPush(ctx context.Context, sub store.PushSubscription, payload []byte, pub, priv, topic string) (int, error) {
	if !pushEndpointAllowed(sub.Endpoint) { // stored before an allowlist change: never post to it
		return http.StatusGone, nil
	}
	client := s.push.client
	if client == nil {
		client = &http.Client{Timeout: pushRequestTimeout}
	}
	subscriber := "mailto:webpush@teamguess.invalid" // VAPID contact; push services want https: or mailto:
	if strings.HasPrefix(s.Cfg.PublicURL, "https://") {
		subscriber = s.Cfg.PublicURL
	} else if s.subdomainMode() && s.publicScheme() == "https" {
		subscriber = s.hostURL("")
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{Endpoint: sub.Endpoint,
		Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth}}, &webpush.Options{
		HTTPClient: client, Subscriber: subscriber, TTL: pushTTL, Urgency: webpush.UrgencyHigh, Topic: topic,
		VAPIDPublicKey: pub, VAPIDPrivateKey: priv,
	})
	if err != nil {
		return 0, fmt.Errorf("push request: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}
