// Package realtime distributes events via WebSocket. Redis Pub/Sub makes sure events
// reach all connected clients across multiple API instances.
package realtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type Event struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

type client struct {
	userID   uuid.UUID
	tenantID uuid.UUID
	session  string // session reference (hash, never the token itself) – for "all except the current one"
	audience Audience
	send     chan []byte
	kick     chan struct{} // closed = disconnect server-side
	kickOnce sync.Once
}

func (c *client) close() { c.kickOnce.Do(func() { close(c.kick) }) }

// disconnectMsg: control event on "rt:x:<userID>" – each instance closes its local connections.
type disconnectMsg struct {
	Except string `json:"except,omitempty"` // this session reference stays connected
}

// Audience: which staff-only events a connection receives (role at connect time).
type Audience int

const (
	AudiencePlayer   Audience = iota // no staff events
	AudienceStaff                    // moderators / tenant admins: own tenant
	AudiencePlatform                 // super admins: all tenants (tenant switcher in the admin area)
)

type Hub struct {
	rdb     *redis.Client
	origins []string
	mu      sync.RWMutex
	byUser  map[uuid.UUID]map[*client]struct{}
	byTen   map[uuid.UUID]map[*client]struct{}

	presMu      sync.Mutex
	presPending map[uuid.UUID]bool // tenants with a scheduled "online" broadcast (debounce)

	// Private (optional): tenant broadcasts carry no data (ids, points) for this tenant – set by the server for
	// family tenants with the visibility filter on. Cached for privateTTL.
	Private   func(ctx context.Context, tenantID uuid.UUID) (bool, error)
	privMu    sync.Mutex
	privCache map[uuid.UUID]privateEntry
}

func NewHub(rdb *redis.Client, origins []string) *Hub {
	return &Hub{rdb: rdb, origins: origins,
		byUser: map[uuid.UUID]map[*client]struct{}{}, byTen: map[uuid.UUID]map[*client]struct{}{}, presPending: map[uuid.UUID]bool{}}
}

func (h *Hub) ToUser(ctx context.Context, userID uuid.UUID, ev Event) {
	h.publish(ctx, "rt:u:"+userID.String(), ev)
}

// ToTenant broadcasts to every connection of the tenant. For tenants where Private reports true (family visibility
// filter: players must not learn about people outside their view) only the event type goes out – tenant events are
// refresh hints ("leaderboard" → refetch), the refetch itself is filtered per viewer.
func (h *Hub) ToTenant(ctx context.Context, tenantID uuid.UUID, ev Event) {
	if h.private(ctx, tenantID) {
		ev = Event{Type: ev.Type}
	}
	h.publish(ctx, "rt:t:"+tenantID.String(), ev)
}

// privateTTL: how long a Private answer is cached per tenant.
const privateTTL = 30 * time.Second

type privateEntry struct {
	on bool
	at time.Time
}

// private: cached Private(tenantID); errors count as private (fail closed).
func (h *Hub) private(ctx context.Context, tenantID uuid.UUID) bool {
	if h.Private == nil {
		return false
	}
	h.privMu.Lock()
	e, ok := h.privCache[tenantID]
	h.privMu.Unlock()
	if ok && time.Since(e.at) < privateTTL {
		return e.on
	}
	on, err := h.Private(ctx, tenantID)
	if err != nil {
		on = true
	}
	h.privMu.Lock()
	if h.privCache == nil || len(h.privCache) > 10000 {
		h.privCache = map[uuid.UUID]privateEntry{}
	}
	h.privCache[tenantID] = privateEntry{on: on, at: time.Now()}
	h.privMu.Unlock()
	return on
}

// DisconnectUser closes all WebSocket connections of a person on all instances (disabled,
// password reset, sessions ended). exceptSession (session reference) stays connected, "" = all.
func (h *Hub) DisconnectUser(ctx context.Context, userID uuid.UUID, exceptSession string) {
	b, _ := json.Marshal(disconnectMsg{Except: exceptSession})
	if err := h.rdb.Publish(ctx, "rt:x:"+userID.String(), b).Err(); err != nil {
		slog.Warn("realtime disconnect publish", "err", err)
		h.disconnectLocal(userID, exceptSession) // at least disconnect locally
	}
}

func (h *Hub) disconnectLocal(userID uuid.UUID, except string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.byUser[userID] {
		if except == "" || c.session != except {
			c.close()
		}
	}
}

func (h *Hub) publish(ctx context.Context, channel string, ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if err := h.rdb.Publish(ctx, channel, b).Err(); err != nil {
		slog.Warn("realtime publish", "err", err)
	}
}

// Run subscribes to all realtime channels and distributes to local connections.
func (h *Hub) Run(ctx context.Context) {
	sub := h.rdb.PSubscribe(ctx, "rt:*")
	defer sub.Close()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			h.dispatch(msg.Channel, []byte(msg.Payload))
		}
	}
}

func (h *Hub) dispatch(channel string, payload []byte) {
	parts := strings.SplitN(channel, ":", 3)
	if len(parts) != 3 {
		return
	}
	id, err := uuid.Parse(parts[2])
	if err != nil {
		return
	}
	if parts[1] == "x" { // control event: close connections
		var m disconnectMsg
		if json.Unmarshal(payload, &m) == nil {
			h.disconnectLocal(id, m.Except)
		}
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	var set map[*client]struct{}
	switch parts[1] {
	case "u":
		set = h.byUser[id]
	case "t":
		set = h.byTen[id]
	}
	for c := range set {
		select {
		case c.send <- payload:
		default: // slow client: drop the event instead of blocking
		}
	}
}

// ToStaffLocal delivers ev to the staff connections of a tenant on this instance only (staff of the
// tenant and all super admins). Used for events every instance learns about by itself (Postgres
// LISTEN/NOTIFY), so there is no Redis round trip and no duplicate delivery.
func (h *Hub) ToStaffLocal(tenantID uuid.UUID, ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, set := range h.byTen {
		for c := range set {
			if c.audience == AudiencePlatform || (c.audience == AudienceStaff && c.tenantID == tenantID) {
				select {
				case c.send <- b:
				default: // slow client: drop
				}
			}
		}
	}
}

func (h *Hub) register(c *client) {
	defer h.presenceChanged(c.tenantID)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byUser[c.userID] == nil {
		h.byUser[c.userID] = map[*client]struct{}{}
	}
	if h.byTen[c.tenantID] == nil {
		h.byTen[c.tenantID] = map[*client]struct{}{}
	}
	h.byUser[c.userID][c] = struct{}{}
	h.byTen[c.tenantID][c] = struct{}{}
}

func (h *Hub) unregister(c *client) {
	defer h.presenceChanged(c.tenantID)
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.byUser[c.userID], c)
	delete(h.byTen[c.tenantID], c)
	if len(h.byUser[c.userID]) == 0 {
		delete(h.byUser, c.userID)
	}
	if len(h.byTen[c.tenantID]) == 0 {
		delete(h.byTen, c.tenantID)
	}
}

// presenceDebounce: connects/disconnects within this window cause one "online" event per tenant.
var presenceDebounce = 2 * time.Second

// presenceChanged schedules {type:"online", data:{count}} to the tenant's local connections (the start page's
// "x online" chip updates live). Local like Online: with several API instances each counts its own connections.
func (h *Hub) presenceChanged(tenantID uuid.UUID) {
	h.presMu.Lock()
	defer h.presMu.Unlock()
	if h.presPending[tenantID] {
		return
	}
	h.presPending[tenantID] = true
	time.AfterFunc(presenceDebounce, func() {
		h.presMu.Lock()
		delete(h.presPending, tenantID)
		h.presMu.Unlock()
		b, err := json.Marshal(Event{Type: "online", Data: map[string]int{"count": h.Online(tenantID)}})
		if err != nil {
			return
		}
		h.mu.RLock()
		defer h.mu.RUnlock()
		for c := range h.byTen[tenantID] {
			select {
			case c.send <- b:
			default: // slow client: drop
			}
		}
	})
}

// Online returns the number of locally connected players of a tenant.
func (h *Hub) Online(tenantID uuid.UUID) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	users := map[uuid.UUID]bool{}
	for c := range h.byTen[tenantID] {
		users[c.userID] = true
	}
	return len(users)
}

// Serve takes over an already authenticated WebSocket connection. session is the session reference
// (for DisconnectUser with exception); audience selects staff-only events; valid is rechecked on every ping (session still present,
// account active) – so connections also end after deactivation without an explicit disconnect event.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, userID, tenantID uuid.UUID, session string, audience Audience, valid func(context.Context) bool) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.origins})
	if err != nil {
		return
	}
	c := &client{userID: userID, tenantID: tenantID, session: session, audience: audience, send: make(chan []byte, 32), kick: make(chan struct{})}
	h.register(c)
	defer h.unregister(c)

	ctx := conn.CloseRead(r.Context()) // client sends nothing; detects end of connection
	hello, _ := json.Marshal(Event{Type: "hello"})
	c.send <- hello
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return
		case <-c.kick:
			conn.Close(websocket.StatusPolicyViolation, "session_ended")
			return
		case msg := <-c.send:
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				return
			}
		case <-ping.C:
			if valid != nil && !valid(ctx) {
				conn.Close(websocket.StatusPolicyViolation, "session_ended")
				return
			}
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
