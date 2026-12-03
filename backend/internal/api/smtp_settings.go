package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/mailer"
	"github.com/teamguess/backend/internal/store"
)

// SMTP as a global super admin setting (platform_settings "smtp"). Without an active DB setting the
// SMTP_* environment variables still apply. The password is stored encrypted with secret.Box
// and never returned.

const smtpSettingKey = "smtp"

type smtpSettings struct {
	Enabled     bool   `json:"enabled"` // false = ignore DB setting (environment variables apply)
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	PasswordEnc string `json:"passwordEnc,omitempty"`
	From        string `json:"from"`
	TLS         string `json:"tls"` // starttls | tls | none
}

type smtpView struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	From        string `json:"from"`
	TLS         string `json:"tls"`
	HasPassword bool   `json:"hasPassword"`
}

func (st smtpSettings) view() smtpView {
	return smtpView{Enabled: st.Enabled, Host: st.Host, Port: st.Port, User: st.User, From: st.From, TLS: st.TLS,
		HasPassword: st.PasswordEnc != ""}
}

// loadSMTPSettings: stored setting; ok=false if none exists.
func (s *Server) loadSMTPSettings(ctx context.Context) (smtpSettings, bool, error) {
	var st smtpSettings
	raw, err := store.GetPlatformSetting(ctx, s.DB.Sys, smtpSettingKey)
	if errors.Is(err, store.ErrNotFound) {
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, false, err
	}
	return st, true, nil
}

func (s *Server) smtpConfig(st smtpSettings) (config.SMTP, error) {
	cfg := config.SMTP{Host: st.Host, Port: st.Port, User: st.User, From: st.From, TLS: st.TLS}
	if st.PasswordEnc != "" {
		pw, err := s.Box.Decrypt(st.PasswordEnc)
		if err != nil {
			return cfg, errors.New("SMTP-Passwort nicht entschlüsselbar")
		}
		cfg.Password = pw
	}
	return cfg, nil
}

// LoadSMTP is the mailer.LoadFunc: active DB setting (password decrypted).
func (s *Server) LoadSMTP(ctx context.Context) (config.SMTP, bool, error) {
	st, ok, err := s.loadSMTPSettings(ctx)
	if err != nil || !ok || !st.Enabled {
		return config.SMTP{}, false, err
	}
	cfg, err := s.smtpConfig(st)
	return cfg, err == nil, err
}

// smtpSource: where does the currently effective configuration come from? db | env | none
func (s *Server) smtpSource(ctx context.Context) string {
	if d, ok := s.Mailer.(*mailer.Dynamic); ok {
		_, src := d.Current(ctx)
		return src
	}
	if _, ok, _ := s.LoadSMTP(ctx); ok {
		return "db"
	}
	if s.Cfg.SMTP.Host != "" {
		return "env"
	}
	return "none"
}

// adminGetSMTP: GET /api/admin/smtp (super admin). Without a DB setting the env values (without password)
// are returned as defaults.
func (s *Server) adminGetSMTP(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	st, ok, err := s.loadSMTPSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := st.view()
	if !ok {
		e := s.Cfg.SMTP
		view = smtpView{Host: e.Host, Port: e.Port, User: e.User, From: e.From, TLS: e.TLS}
		if view.Port == 0 {
			view.Port = 587
		}
		if view.TLS == "" {
			view.TLS = "starttls"
		}
	}
	writeJSON(w, 200, map[string]any{"settings": view, "source": s.smtpSource(r.Context())})
}

func invalidSMTP(w http.ResponseWriter, field string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_smtp", "field": field})
}

// validSMTPHost: hostname or IP without scheme/port/path.
func validSMTPHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == ':' || c == '[' || c == ']') {
			return false
		}
	}
	return true
}

// adminPutSMTP: PUT /api/admin/smtp {enabled, host, port, user, password?, from, tls}
// password: missing = unchanged, "" = delete.
func (s *Server) adminPutSMTP(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var in struct {
		Enabled  bool    `json:"enabled"`
		Host     string  `json:"host"`
		Port     int     `json:"port"`
		User     string  `json:"user"`
		Password *string `json:"password"`
		From     string  `json:"from"`
		TLS      string  `json:"tls"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	st := smtpSettings{Enabled: in.Enabled, Host: strings.TrimSpace(in.Host), Port: in.Port, User: strings.TrimSpace(in.User),
		From: strings.TrimSpace(in.From), TLS: strings.ToLower(strings.TrimSpace(in.TLS))}
	if st.TLS == "" {
		st.TLS = "starttls"
	}
	if st.Port == 0 {
		st.Port = map[string]int{"tls": 465, "none": 25}[st.TLS]
		if st.Port == 0 {
			st.Port = 587
		}
	}
	switch {
	case (st.Enabled || st.Host != "") && !validSMTPHost(st.Host):
		invalidSMTP(w, "host")
		return
	case st.Port < 1 || st.Port > 65535:
		invalidSMTP(w, "port")
		return
	case !oneOf(st.TLS, "starttls", "tls", "none"):
		invalidSMTP(w, "tls")
		return
	case len(st.User) > 256:
		invalidSMTP(w, "user")
		return
	case in.Password != nil && len(*in.Password) > 1024:
		invalidSMTP(w, "password")
		return
	}
	if st.Enabled || st.From != "" {
		if a, err := mail.ParseAddress(st.From); err != nil || !strings.Contains(a.Address, "@") || len(st.From) > 320 {
			invalidSMTP(w, "from")
			return
		}
	}
	cur, _, err := s.loadSMTPSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st.PasswordEnc = cur.PasswordEnc
	// No user name = no SMTP login (a stored password is dropped); with a user name the password is required
	if st.User == "" {
		in.Password = new(string)
	} else if (in.Password == nil && cur.PasswordEnc == "") || (in.Password != nil && *in.Password == "") {
		invalidSMTP(w, "password")
		return
	}
	if in.Password != nil {
		st.PasswordEnc = ""
		if *in.Password != "" {
			if st.PasswordEnc, err = s.Box.Encrypt(*in.Password); err != nil {
				s.fail(w, r, err)
				return
			}
		}
	}
	raw, _ := json.Marshal(st)
	if err := store.SetPlatformSetting(r.Context(), s.DB.Sys, smtpSettingKey, raw); err != nil {
		s.fail(w, r, err)
		return
	}
	if d, ok := s.Mailer.(*mailer.Dynamic); ok {
		d.Invalidate()
	}
	slog.InfoContext(r.Context(), "audit: smtp settings saved", "tenant", "", "by", principal(r).UserID, "enabled", st.Enabled, "host", st.Host,
		"critical", true)
	writeJSON(w, 200, map[string]any{"settings": st.view(), "source": s.smtpSource(r.Context())})
}

// adminTestSMTP: POST /api/admin/smtp/test {to?} – test mail with the currently effective configuration
// (DB before env) to "to" or the caller's own address. Error texts contain no credentials.
func (s *Server) adminTestSMTP(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var in struct {
		To string `json:"to"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeErr(w, 400, "bad_request")
			return
		}
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		to = principal(r).Email
	}
	if a, err := mail.ParseAddress(to); err != nil || !strings.Contains(a.Address, "@") {
		invalidSMTP(w, "to")
		return
	}
	if s.limit(r.Context(), "smtptest:"+principal(r).UserID.String(), 10, 10*time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	m, src := s.Mailer, s.smtpSource(r.Context())
	if d, ok := s.Mailer.(*mailer.Dynamic); ok {
		d.Invalidate() // test a freshly saved setting immediately
		m, src = d.Current(r.Context())
	}
	if src == "none" || m == nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": mailer.ErrNotConfigured.Error(), "source": src})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err := m.Send(ctx, mailer.Message{To: to, Subject: "TeamGuess – SMTP-Test",
		Text: "Diese Testnachricht bestätigt, dass der E-Mail-Versand von TeamGuess funktioniert.\n\n" +
			"This test message confirms that TeamGuess can send e-mail."})
	if err != nil {
		slog.WarnContext(r.Context(), "smtp test failed", "by", principal(r).UserID, "err", err)
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "source": src})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "source": src})
}
