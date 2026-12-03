package realtime

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A connect/disconnect sends the tenant's live online count to its connections (debounced, local).
func TestPresenceBroadcast(t *testing.T) {
	presenceDebounce = 10 * time.Millisecond
	h := NewHub(nil, nil)
	ten := uuid.New()
	a := &client{userID: uuid.New(), tenantID: ten, send: make(chan []byte, 8), kick: make(chan struct{})}
	b := &client{userID: uuid.New(), tenantID: ten, send: make(chan []byte, 8), kick: make(chan struct{})}
	h.register(a)
	h.register(b)
	count := func(c *client) int {
		select {
		case raw := <-c.send:
			var ev struct {
				Type string         `json:"type"`
				Data map[string]int `json:"data"`
			}
			_ = json.Unmarshal(raw, &ev)
			if ev.Type != "online" {
				t.Fatalf("event %s", ev.Type)
			}
			return ev.Data["count"]
		case <-time.After(time.Second):
			t.Fatal("no online event")
		}
		return -1
	}
	if n := count(a); n != 2 {
		t.Fatalf("after two connects: %d", n)
	}
	h.unregister(b)
	if n := count(a); n != 1 {
		t.Fatalf("after disconnect: %d", n)
	}
}
