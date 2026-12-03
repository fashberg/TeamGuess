package mailer

import (
	"context"
	"mime"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/teamguess/backend/internal/config"
)

func TestBuildMultipart(t *testing.T) {
	m := LoginCode{Lang: "de", TenantName: "Müller & Söhne", PIN: "123456", Link: "https://x.test/login/verify?token=abc", Minutes: 15}.Message("a@b.de")
	raw, err := Build(&mail.Address{Name: "TeamGuess", Address: "noreply@x.test"}, &mail.Address{Address: "a@b.de"}, m, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || !strings.Contains(subj, "123456") {
		t.Errorf("subject %q (%v)", subj, err)
	}
	if !strings.HasPrefix(msg.Header.Get("Content-Type"), "multipart/alternative") {
		t.Error("kein multipart")
	}
	if !strings.Contains(m.HTML, "Müller &amp; Söhne") {
		t.Error("HTML nicht escaped")
	}
}

func TestNewSelectsMailer(t *testing.T) {
	if New(config.SMTP{}, false).Configured() {
		t.Error("ohne SMTP und ohne Dev darf nichts konfiguriert sein")
	}
	if err := New(config.SMTP{}, false).Send(context.Background(), Message{}); err != ErrNotConfigured {
		t.Errorf("err = %v", err)
	}
	if _, ok := New(config.SMTP{}, true).(LogMailer); !ok {
		t.Error("Dev ohne SMTP → LogMailer")
	}
	if _, ok := New(config.SMTP{Host: "localhost"}, true).(*SMTPMailer); !ok {
		t.Error("SMTP konfiguriert → SMTPMailer")
	}
}
