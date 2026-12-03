package mailer

import (
	"context"
	"sync"
	"time"

	"github.com/teamguess/backend/internal/config"
)

// LoadFunc returns the SMTP configuration stored in the DB (super admin setting, password
// already decrypted). ok=false: no (active) DB setting → environment variables apply.
type LoadFunc func(ctx context.Context) (cfg config.SMTP, ok bool, err error)

// Dynamic picks the mailer at send time: DB setting before SMTP_* environment variables, otherwise log (DEV_AUTH)
// or "not configured". The result is cached for 30 s; call Invalidate() after saving.
type Dynamic struct {
	env  config.SMTP
	dev  bool
	load LoadFunc

	mu     sync.Mutex
	cur    Mailer
	source string
	loaded time.Time
}

func NewDynamic(env config.SMTP, dev bool, load LoadFunc) *Dynamic {
	return &Dynamic{env: env, dev: dev, load: load}
}

// Invalidate discards the cache (after the settings change).
func (d *Dynamic) Invalidate() {
	d.mu.Lock()
	d.cur = nil
	d.mu.Unlock()
}

// Current returns the currently effective mailer and its source: "db" | "env" | "none".
func (d *Dynamic) Current(ctx context.Context) (Mailer, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil && time.Since(d.loaded) < 30*time.Second {
		return d.cur, d.source
	}
	d.cur, d.source = d.resolve(ctx)
	d.loaded = time.Now()
	return d.cur, d.source
}

func (d *Dynamic) resolve(ctx context.Context) (Mailer, string) {
	if d.load != nil {
		cfg, ok, err := d.load(ctx)
		if err == nil && ok && cfg.Host != "" {
			return &SMTPMailer{cfg: cfg}, "db"
		}
	}
	if d.env.Host != "" {
		return &SMTPMailer{cfg: d.env}, "env"
	}
	return New(config.SMTP{}, d.dev), "none"
}

func (d *Dynamic) Configured() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, _ := d.Current(ctx)
	return m.Configured()
}

func (d *Dynamic) Send(ctx context.Context, m Message) error {
	cur, _ := d.Current(ctx)
	return cur.Send(ctx, m)
}

// NewSMTP creates an SMTP mailer for a fixed configuration (e.g. test send).
func NewSMTP(cfg config.SMTP) Mailer { return &SMTPMailer{cfg: cfg} }
