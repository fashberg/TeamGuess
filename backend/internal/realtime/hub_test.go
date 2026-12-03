package realtime

import (
	"testing"

	"github.com/google/uuid"
)

func kicked(c *client) bool {
	select {
	case <-c.kick:
		return true
	default:
		return false
	}
}

func newClient(u, t uuid.UUID, sess string) *client {
	return &client{userID: u, tenantID: t, session: sess, send: make(chan []byte, 4), kick: make(chan struct{})}
}

// Control event "rt:x:<user>" closes only this person's connections (optionally except one session).
func TestDisconnectDispatch(t *testing.T) {
	h := NewHub(nil, nil)
	ten := uuid.New()
	alice, bob := uuid.New(), uuid.New()
	a1, a2, b1 := newClient(alice, ten, "s1"), newClient(alice, ten, "s2"), newClient(bob, ten, "s3")
	for _, c := range []*client{a1, a2, b1} {
		h.register(c)
	}

	h.dispatch("rt:x:"+alice.String(), []byte(`{"except":"s2"}`))
	if !kicked(a1) || kicked(a2) || kicked(b1) {
		t.Fatalf("except: a1=%v a2=%v b1=%v", kicked(a1), kicked(a2), kicked(b1))
	}

	h.dispatch("rt:x:"+alice.String(), []byte(`{}`))
	if !kicked(a2) || kicked(b1) {
		t.Fatalf("all: a2=%v b1=%v", kicked(a2), kicked(b1))
	}
	// disconnecting multiple times must not panic (close only once)
	h.disconnectLocal(alice, "")

	// normal events still reach only the recipients
	h.dispatch("rt:u:"+bob.String(), []byte(`{"type":"x"}`))
	if len(b1.send) != 1 || len(a1.send) != 0 {
		t.Fatalf("event fan-out: b1=%d a1=%d", len(b1.send), len(a1.send))
	}
	// ignore broken payload / unknown ID
	h.dispatch("rt:x:"+bob.String(), []byte(`not json`))
	h.dispatch("rt:x:nope", []byte(`{}`))
	if kicked(b1) {
		t.Fatal("b1 getrennt")
	}
	h.unregister(a1)
	h.unregister(a2)
	if _, ok := h.byUser[alice]; ok {
		t.Fatal("alice nicht entfernt")
	}
}
