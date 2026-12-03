package auth

import (
	"testing"
	"time"
)

// TestDemoSessionAge: a demo guest session ends DemoSessionAge after the login – never extended, also not by an
// upgrade to LevelLong.
func TestDemoSessionAge(t *testing.T) {
	now := time.Now()
	p := Principal{Demo: true}
	p.prepare(now)
	if got := time.Unix(p.ExpiresAt, 0).Sub(now); got < DemoSessionAge-time.Second || got > DemoSessionAge+time.Second {
		t.Fatalf("expiresAt in %v, want %v", got, DemoSessionAge)
	}
	if left := p.ttl(now.Add(59 * time.Minute)); left <= 0 || left > time.Minute+time.Second {
		t.Errorf("ttl after 59 min: %v, want ≤ 1 min", left)
	}
	if left := p.ttl(now.Add(61 * time.Minute)); left > 0 {
		t.Errorf("ttl after 61 min: %v, want expired", left)
	}
	p.AuthLevel, p.ExpiresAt = LevelLong, 0
	p.prepare(now.Add(30 * time.Minute))
	if e := p.SessionExpiresAt(); e == nil || e.Sub(now) > DemoSessionAge+time.Second {
		t.Errorf("upgraded demo session end: %v", e)
	}
}
