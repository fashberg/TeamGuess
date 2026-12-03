package mailer

import (
	"strings"
	"testing"
)

func TestChatDigest(t *testing.T) {
	m := ChatDigest{Lang: "de", TenantName: "Familie <Brandt>", Count: 7, Senders: []string{"A", "B", "C", "D", "E", "F<script>", "G"},
		Link: "https://x.test/chat", SettingsLink: "https://x.test/settings"}.Message("b@x.test")
	if m.To != "b@x.test" || !strings.Contains(m.Subject, "7 ungelesene") || !strings.Contains(m.Text, "von A, B, C, D, E und 2 weiteren.") {
		t.Errorf("de: %q / %q", m.Subject, m.Text)
	}
	if strings.Contains(m.HTML, "<Brandt>") || !strings.Contains(m.HTML, "https://x.test/chat") {
		t.Error("html escaping / link")
	}
	en := ChatDigest{Lang: "en", TenantName: "T", Count: 2, Senders: []string{"Ann", "Bob"}, Link: "l", SettingsLink: "s"}.Message("x@y")
	if !strings.Contains(en.Text, "2 unread chat messages in TeamGuess (T) from Ann and Bob.") {
		t.Errorf("en: %q", en.Text)
	}
}
