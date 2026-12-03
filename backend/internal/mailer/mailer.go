// Package mailer sends emails (login codes, password reset) via SMTP.
// Without SMTP configuration there is a log mailer in development mode, otherwise a mailer
// that fails with ErrNotConfigured (the content – incl. PIN – is then never logged).
package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/teamguess/backend/internal/config"
)

// ErrNotConfigured: no SMTP server configured.
var ErrNotConfigured = errors.New("E-Mail-Versand nicht konfiguriert")

type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

type Mailer interface {
	Send(ctx context.Context, m Message) error
	Configured() bool
}

// New picks based on the configuration: SMTP, log (DEV_AUTH only) or "not configured".
func New(cfg config.SMTP, dev bool) Mailer {
	switch {
	case cfg.Host != "":
		return &SMTPMailer{cfg: cfg}
	case dev:
		return LogMailer{}
	default:
		return disabled{}
	}
}

// ---- Log mailer (development only) ----

type LogMailer struct{}

func (LogMailer) Configured() bool { return true }

func (LogMailer) Send(_ context.Context, m Message) error {
	slog.Info("mail (dev, nicht versendet)", "to", m.To, "subject", m.Subject, "text", m.Text)
	return nil
}

type disabled struct{}

func (disabled) Configured() bool { return false }

func (disabled) Send(_ context.Context, m Message) error {
	slog.Warn("mail nicht versendet: SMTP nicht konfiguriert", "subject", m.Subject)
	return ErrNotConfigured
}

// ---- SMTP ----

type SMTPMailer struct{ cfg config.SMTP }

func (s *SMTPMailer) Configured() bool { return true }

func (s *SMTPMailer) Send(ctx context.Context, m Message) error {
	from, err := mail.ParseAddress(s.cfg.From)
	if err != nil {
		return fmt.Errorf("SMTP_FROM ungültig: %w", err)
	}
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return fmt.Errorf("empfänger ungültig: %w", err)
	}
	raw, err := Build(from, to, m, time.Now())
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	if s.cfg.TLS == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp verbinden: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if s.cfg.TLS == "starttls" || s.cfg.TLS == "" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("smtp: Server bietet kein STARTTLS (SMTP_TLS=none nur für lokale Tests)")
		}
		if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if s.cfg.User != "" {
		if err := c.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, s.cfg.Host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to.Address); err != nil {
		return err
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(raw); err != nil {
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// Build creates a multipart/alternative message (text + HTML, quoted-printable).
func Build(from, to *mail.Address, m Message, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	boundary := randomHex(12)
	domain := from.Address[strings.LastIndex(from.Address, "@")+1:]
	hdr := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	hdr("From", from.String())
	hdr("To", to.String())
	hdr("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("Message-ID", "<"+randomHex(16)+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	hdr("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	part := func(ct, body string) error {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", boundary, ct)
		w := quotedprintable.NewWriter(&b)
		if _, err := w.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n"))); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		b.WriteString("\r\n")
		return nil
	}
	if err := part("text/plain", m.Text); err != nil {
		return nil, err
	}
	if m.HTML != "" {
		if err := part("text/html", m.HTML); err != nil {
			return nil, err
		}
	}
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return b.Bytes(), nil
}

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
