package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestChatMailDigest: the daily chat email – unread messages older than an hour, at most once per local day, never
// the same messages twice, no message text; respects the setting, read markers, muting and inactive accounts.
func TestChatMailDigest(t *testing.T) {
	de := newDuelEnv(t)
	e := de.manualEnv
	ctx := context.Background()
	a, b, c := de.ids[0], de.ids[1], de.ids[2]
	ca, cc := de.cookies[a], de.cookies[c]
	conv := func(x, y uuid.UUID, cx *http.Cookie) string {
		de.exec(`INSERT INTO duel_results (tenant_id, duel_id, player_a, player_b, winner, finished_at) VALUES ($1, $2, $3, $4, $3, now())`,
			de.tn.ID, uuid.New(), x, y)
		r := e.do("POST", "/api/chat/direct", map[string]any{"userId": y}, cx)
		if r.code != 200 {
			t.Fatalf("direct: %d %v", r.code, r.body)
		}
		// the test backdates messages: the members joined before them (a digest never counts a shared history)
		de.exec(`UPDATE chat_members SET joined_at = now() - interval '1 day' WHERE conversation_id=$1`, r.body["id"])
		return r.body["id"].(string)
	}
	send := func(id, text string, cx *http.Cookie, age time.Duration) {
		t.Helper()
		r := e.do("POST", "/api/chat/"+id+"/messages", map[string]any{"text": text}, cx)
		if r.code != 200 {
			t.Fatalf("send: %d %v", r.code, r.body)
		}
		de.exec(`UPDATE chat_messages SET created_at = now() - $2::interval WHERE id=$1`, r.body["id"], age.String())
	}
	ab := conv(a, b, ca)
	cbConv := conv(c, b, cc)
	send(ab, "geheimer Text eins", ca, 3*time.Hour)
	send(ab, "geheimer Text zwei", ca, 2*time.Hour)
	send(cbConv, "geheimer Text drei", cc, 90*time.Minute)
	send(cbConv, "ganz frisch", cc, time.Minute) // younger than an hour: not counted yet
	now := time.Now()
	if err := e.s.runChatMailDigest(ctx, de.tn, now); err != nil {
		t.Fatal(err)
	}
	if e.mail.count() != 1 {
		t.Fatalf("mails: %d, want 1 (only b)", e.mail.count())
	}
	m := e.mail.wait(t, 1)
	var bEmail string
	_ = e.s.DB.Sys.QueryRow(ctx, `SELECT email FROM users WHERE id=$1`, b).Scan(&bEmail)
	if m.To != bEmail || !strings.Contains(m.Text, "3 ungelesene") || !strings.Contains(m.Text, "Anna Albers") ||
		!strings.Contains(m.Text, "Carla Claasen") || !strings.Contains(m.Text, "/chat") {
		t.Errorf("digest: to %s, %q", m.To, m.Text)
	}
	if strings.Contains(m.Text+m.HTML, "geheim") || strings.Contains(m.Text+m.HTML, "frisch") {
		t.Error("message text in the digest")
	}
	// same day: no second mail, even with new old-enough messages
	send(ab, "geheimer Text vier", ca, 61*time.Minute)
	if err := e.s.runChatMailDigest(ctx, de.tn, now); err != nil {
		t.Fatal(err)
	}
	if e.mail.count() != 1 {
		t.Fatalf("second mail on the same day: %d", e.mail.count())
	}
	// next day: only what the first digest didn't cover (the fresh message and "vier")
	next := now.Add(24 * time.Hour)
	if err := e.s.runChatMailDigest(ctx, de.tn, next); err != nil {
		t.Fatal(err)
	}
	if e.mail.count() != 2 {
		t.Fatalf("next day: %d mails", e.mail.count())
	}
	if m := e.mail.wait(t, 2); !strings.Contains(m.Text, "2 ungelesene") {
		t.Errorf("next day's digest counts covered messages again: %q", m.Text)
	}
	// nothing new → nothing on the day after
	if err := e.s.runChatMailDigest(ctx, de.tn, next.Add(24*time.Hour)); err != nil || e.mail.count() != 2 {
		t.Fatalf("digest without new messages: %v %d", err, e.mail.count())
	}

	// read messages, muted conversations, the setting and disabled accounts
	d := de.ids[3]
	cd := de.cookies[d]
	ad := conv(a, d, ca)
	send(ad, "x", ca, 2*time.Hour)
	if r := e.do("POST", "/api/chat/"+ad+"/read", nil, cd); r.code != 200 {
		t.Fatalf("read: %d %v", r.code, r.body)
	}
	send(ad, "y", ca, 2*time.Hour) // created_at moved before the read marker → read as well
	later := next.Add(48 * time.Hour)
	if err := e.s.runChatMailDigest(ctx, de.tn, later); err != nil || e.mail.count() != 2 {
		t.Fatalf("read messages mailed: %v %d", err, e.mail.count())
	}
	send(ad, "z", ca, 0)
	de.exec(`UPDATE chat_messages SET created_at = now() + interval '1 hour' WHERE conversation_id=$1 AND created_at > now() - interval '1 minute'`, ad)
	de.exec(`UPDATE chat_members SET muted=true WHERE conversation_id=$1 AND user_id=$2`, ad, d)
	if err := e.s.runChatMailDigest(ctx, de.tn, later); err != nil || e.mail.count() != 2 {
		t.Fatalf("muted conversation mailed: %v %d", err, e.mail.count())
	}
	de.exec(`UPDATE chat_members SET muted=false WHERE conversation_id=$1 AND user_id=$2`, ad, d)
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "en", "theme": "system", "notifications": true, "audio": "all", "chatMail": false}, cd); r.code != 200 {
		t.Fatalf("settings: %d %v", r.code, r.body)
	}
	if err := e.s.runChatMailDigest(ctx, de.tn, later); err != nil || e.mail.count() != 2 {
		t.Fatalf("chat_mail off mailed: %v %d", err, e.mail.count())
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"locale": "en", "theme": "system", "notifications": true, "audio": "all", "chatMail": true}, cd); r.code != 200 {
		t.Fatalf("settings: %d %v", r.code, r.body)
	}
	de.exec(`UPDATE users SET account_enabled=false WHERE id=$1`, d)
	if err := e.s.runChatMailDigest(ctx, de.tn, later); err != nil || e.mail.count() != 2 {
		t.Fatalf("disabled account mailed: %v %d", err, e.mail.count())
	}
	de.exec(`UPDATE users SET account_enabled=true WHERE id=$1`, d)
	if err := e.s.runChatMailDigest(ctx, de.tn, later); err != nil || e.mail.count() != 3 {
		t.Fatalf("mail after re-enabling: %v %d", err, e.mail.count())
	}
	if m := e.mail.wait(t, 3); !strings.Contains(m.Subject, "unread message") || !strings.Contains(m.Text, "1 unread chat message") {
		t.Errorf("English digest: %q / %q", m.Subject, m.Text)
	}
}
