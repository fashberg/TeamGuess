package auth

import (
	"testing"
	"time"
)

// TestSSOSessionAge: an SSO session ends SSOSessionAge after the login – also after an upgrade to LevelLong.
func TestSSOSessionAge(t *testing.T) {
	now := time.Now()
	p := Principal{SSO: true}
	p.prepare(now)
	if got := time.Unix(p.ExpiresAt, 0).Sub(now); got < SSOSessionAge-time.Second || got > SSOSessionAge+time.Second {
		t.Fatalf("expiresAt in %v, want %v", got, SSOSessionAge)
	}
	if left := p.ttl(now.Add(19 * time.Hour)); left <= 0 || left > time.Hour+time.Second {
		t.Errorf("ttl after 19 h: %v, want ≤ 1 h", left)
	}
	if left := p.ttl(now.Add(21 * time.Hour)); left > 0 {
		t.Errorf("ttl after 21 h: %v, want expired", left)
	}
	// upgrade to a long session (password/passkey set) keeps the SSO end
	p.AuthLevel, p.ExpiresAt = LevelLong, 0
	p.prepare(now.Add(time.Hour))
	if e := p.SessionExpiresAt(); e == nil || e.Sub(now) > SSOSessionAge+time.Second {
		t.Errorf("upgraded SSO session end: %v", e)
	}
	// non-SSO standard sessions keep MaxSessionAge
	q := Principal{}
	q.prepare(now)
	if q.ExpiresAt != 0 || q.ttl(now.Add(21*time.Hour)) <= 0 {
		t.Error("standard session affected")
	}
}
