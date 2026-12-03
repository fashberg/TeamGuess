package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// pushSink: an httptest push service – records requests per path, answers 410 for paths starting with /gone.
type pushSink struct {
	mu   sync.Mutex
	hits map[string]int
	srv  *httptest.Server
}

func newPushSink(t *testing.T) *pushSink {
	ps := &pushSink{hits: map[string]int{}}
	ps.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ps.mu.Lock()
		ps.hits[r.URL.Path]++
		ps.mu.Unlock()
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/gone") {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(ps.srv.Close)
	// accept the sink's http://127.0.0.1 endpoints besides the real push services
	orig := pushEndpointAllowed
	pushEndpointAllowed = func(raw string) bool { return strings.HasPrefix(raw, ps.srv.URL+"/") || orig(raw) }
	t.Cleanup(func() { pushEndpointAllowed = orig })
	return ps
}

func (ps *pushSink) count(path string) int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.hits[path]
}

// waitHits waits until path got at least n requests.
func (ps *pushSink) waitHits(t *testing.T, path string, n int) {
	t.Helper()
	for i := 0; i < 150; i++ {
		if ps.count(path) >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("push %s: %d requests, want %d", path, ps.count(path), n)
}

// testPushKeys: a browser-like subscription key pair (P-256 public key + 16-byte auth secret).
func testPushKeys(t *testing.T) map[string]string {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return map[string]string{"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		"auth": base64.RawURLEncoding.EncodeToString(auth)}
}

// presetVAPID keeps tests away from the shared platform setting (the dev API uses another ENCRYPTION_KEY).
func presetVAPID(t *testing.T, s *Server) {
	t.Helper()
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	s.push.public, s.push.private = pub, priv
}

// TestPushSubscriptions: subscribe/list/unsubscribe, endpoint validation (no arbitrary URLs), delivery on a chat
// message, cleanup on 410, coalescing per conversation, the chat_push setting, muted conversations, logout and purge.
func TestPushSubscriptions(t *testing.T) {
	de := newDuelEnv(t)
	e := de.manualEnv
	ctx := context.Background()
	presetVAPID(t, e.s)
	sink := newPushSink(t)
	e.s.push.client = sink.srv.Client()
	a, b := de.ids[0], de.ids[1]
	ca, cb := de.cookies[a], de.cookies[b]

	if r := e.do("GET", "/api/push/key", nil, cb); r.code != 200 || r.body["publicKey"] != e.s.push.public {
		t.Fatalf("key: %d %v", r.code, r.body)
	}
	keys := testPushKeys(t)
	for _, bad := range []map[string]any{
		{"endpoint": "https://evil.example/push", "keys": keys},            // not a push service
		{"endpoint": "http://fcm.googleapis.com/fcm/send/x", "keys": keys}, // not https
		{"endpoint": "https://169.254.169.254/latest", "keys": keys},
		{"endpoint": sink.srv.URL + "/b1", "keys": map[string]string{"p256dh": "abc", "auth": keys["auth"]}}, // bad key
	} {
		if r := e.do("POST", "/api/push/subscriptions", bad, cb); r.code != 400 {
			t.Errorf("invalid subscription %v accepted: %d %v", bad["endpoint"], r.code, r.body)
		}
	}
	if !pushEndpointAllowed("https://fcm.googleapis.com/fcm/send/abc") || !pushEndpointAllowed("https://web.push.apple.com/QF") ||
		!pushEndpointAllowed("https://updates.push.services.mozilla.com/wpush/v2/x") || pushEndpointAllowed("https://fcm.googleapis.com.evil.io/x") {
		t.Error("push service allowlist")
	}
	r := e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/b1", "keys": keys}, cb)
	if r.code != 200 || r.body["id"] == nil {
		t.Fatalf("subscribe: %d %v", r.code, r.body)
	}
	firstID := r.body["id"]
	if r := e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/b1", "keys": keys}, cb); r.code != 200 || r.body["id"] != firstID {
		t.Errorf("re-subscribing the same device: %d %v (want id %v)", r.code, r.body, firstID)
	}
	if r := e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/gone", "keys": testPushKeys(t)}, cb); r.code != 200 {
		t.Fatalf("subscribe 2: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/push/subscriptions", nil, cb); r.code != 200 || len(r.body["devices"].([]any)) != 2 {
		t.Fatalf("list: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/push/subscriptions", nil, ca); r.code != 200 || len(r.body["devices"].([]any)) != 0 {
		t.Errorf("other user's list: %d %v", r.code, r.body)
	}

	// a chat message from a → b's devices get a push; the 410 device is dropped
	de.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now())`,
		de.tn.ID, uuid.New(), a, b)
	r = e.do("POST", "/api/chat/direct", map[string]any{"userId": b}, ca)
	if r.code != 200 {
		t.Fatalf("direct: %d %v", r.code, r.body)
	}
	conv := uuid.MustParse(r.body["id"].(string))
	if r := e.do("POST", "/api/chat/"+conv.String()+"/messages", map[string]any{"text": "streng geheim"}, ca); r.code != 200 {
		t.Fatalf("send: %d %v", r.code, r.body)
	}
	sink.waitHits(t, "/b1", 1)
	sink.waitHits(t, "/gone", 1)
	for i := 0; i < 100 && de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1`, b) != 1; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND endpoint LIKE '%/gone'`, b); n != 0 {
		t.Errorf("410 subscription kept: %d", n)
	}
	for i := 0; i < 100 && de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND last_used_at IS NOT NULL`, b) != 1; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND last_used_at IS NOT NULL`, b); n != 1 {
		t.Errorf("last_used_at not recorded")
	}
	if sink.count("/b1") != 1 {
		t.Errorf("sender got a push? b1 hits %d", sink.count("/b1"))
	}

	// coalescing: a second message right away doesn't push again
	if err := e.s.sendChatPush(ctx, de.tn, conv, a, []uuid.UUID{b}, false); err != nil {
		t.Fatal(err)
	}
	if sink.count("/b1") != 1 {
		t.Errorf("burst not coalesced: %d", sink.count("/b1"))
	}
	clearWindow := func() { e.s.RDB.Del(ctx, "chatpush:"+conv.String()+":"+b.String()) }
	clearWindow()
	if err := e.s.sendChatPush(ctx, de.tn, conv, a, []uuid.UUID{b}, true); err != nil {
		t.Fatal(err)
	}
	if sink.count("/b1") != 2 {
		t.Errorf("push after the window: %d", sink.count("/b1"))
	}
	// the sender itself is never a target, also when listed
	clearWindow()
	if err := e.s.sendChatPush(ctx, de.tn, conv, b, []uuid.UUID{b}, false); err != nil || sink.count("/b1") != 2 {
		t.Errorf("sender notified: %v %d", err, sink.count("/b1"))
	}
	// chat_push off → nothing
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "notifications": true, "audio": "all", "chatPush": false}, cb); r.code != 200 {
		t.Fatalf("settings: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/settings", nil, cb); r.body["chatPush"] != false || r.body["chatMail"] != true {
		t.Errorf("settings keys: %v", r.body)
	}
	clearWindow()
	if err := e.s.sendChatPush(ctx, de.tn, conv, a, []uuid.UUID{b}, false); err != nil || sink.count("/b1") != 2 {
		t.Errorf("chat_push off still pushes: %v %d", err, sink.count("/b1"))
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "auto", "theme": "system", "notifications": true, "audio": "all", "chatPush": true}, cb); r.code != 200 {
		t.Fatalf("settings: %d %v", r.code, r.body)
	}
	// muted conversation → nothing
	de.exec(`UPDATE chat_members SET muted=true WHERE conversation_id=$1 AND user_id=$2`, conv, b)
	clearWindow()
	if err := e.s.sendChatPush(ctx, de.tn, conv, a, []uuid.UUID{b}, false); err != nil || sink.count("/b1") != 2 {
		t.Errorf("muted conversation pushes: %v %d", err, sink.count("/b1"))
	}
	de.exec(`UPDATE chat_members SET muted=false WHERE conversation_id=$1 AND user_id=$2`, conv, b)
	// disabled account → nothing
	de.exec(`UPDATE users SET account_enabled=false WHERE id=$1`, b)
	clearWindow()
	if err := e.s.sendChatPush(ctx, de.tn, conv, a, []uuid.UUID{b}, false); err != nil || sink.count("/b1") != 2 {
		t.Errorf("disabled account pushes: %v %d", err, sink.count("/b1"))
	}
	de.exec(`UPDATE users SET account_enabled=true WHERE id=$1`, b)

	// unsubscribe this device / delete by id (own devices only)
	if r := e.do("POST", "/api/push/unsubscribe", map[string]any{"endpoint": sink.srv.URL + "/b1"}, cb); r.code != 200 {
		t.Fatalf("unsubscribe: %d %v", r.code, r.body)
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1`, b); n != 0 {
		t.Errorf("after unsubscribe: %d", n)
	}
	r = e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/b2", "keys": testPushKeys(t)}, cb)
	id := r.body["id"].(string)
	if r := e.do("DELETE", "/api/push/subscriptions/"+id, nil, ca); r.code != 404 {
		t.Errorf("deleting another user's device: %d", r.code)
	}
	if r := e.do("DELETE", "/api/push/subscriptions/"+id, nil, cb); r.code != 200 {
		t.Errorf("delete own device: %d %v", r.code, r.body)
	}

	// logout of the subscribing session removes its subscriptions (other sessions' devices stay)
	if r := e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/b3", "keys": testPushKeys(t)}, cb); r.code != 200 {
		t.Fatal(r.body)
	}
	other := e.sessionFor(de.tn, b, store.RolePlayer).cookies[0]
	if r := e.do("POST", "/api/push/subscriptions", map[string]any{"endpoint": sink.srv.URL + "/b4", "keys": testPushKeys(t)}, other); r.code != 200 {
		t.Fatal(r.body)
	}
	if r := e.do("POST", "/api/auth/logout", nil, cb); r.code != 200 {
		t.Fatalf("logout: %d", r.code)
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND endpoint LIKE '%/b3'`, b); n != 0 {
		t.Errorf("logout kept the device's subscription")
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND endpoint LIKE '%/b4'`, b); n != 1 {
		t.Errorf("logout removed another session's device")
	}
	// purge with the game data (opt-out, inactive cleanup)
	if err := e.s.DB.InTenant(ctx, de.tn.ID, func(tx pgx.Tx) error {
		_, err := store.PurgeGameData(ctx, tx, b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := de.count(`SELECT count(*) FROM push_subscriptions WHERE user_id=$1`, b); n != 0 {
		t.Errorf("purge kept subscriptions: %d", n)
	}
}

func TestPushDeviceLabel(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0 Mobile Safari/537.36":                       "Chrome · Android",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1": "Safari · iOS",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0 Safari/537.36 Edg/129.0":                   "Edge · Windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:131.0) Gecko/20100101 Firefox/131.0":                                                                  "Firefox · Linux",
		"": "Browser",
	} {
		if got := pushDeviceLabel(ua); got != want {
			t.Errorf("%q → %q, want %q", ua, got, want)
		}
	}
}
