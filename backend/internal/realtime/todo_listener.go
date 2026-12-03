package realtime

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TodoChannel: Postgres NOTIFY channel of the admin to-do counters (triggers from migration 00038,
// payload = tenant id).
const TodoChannel = "admin_todo"

// TodoEvent: pushed to staff when the to-do counters of a tenant changed → refetch /api/admin/overview.
const TodoEvent = "admin_todo"

// todoDebounce: notifications of a tenant within this window are merged into one event (bulk jobs).
const todoDebounce = 500 * time.Millisecond

// ListenTodos LISTENs on TodoChannel over a dedicated connection (connect = new connection, so the pools
// stay untouched) and forwards changes to the local staff connections, debounced per tenant. Every API
// instance runs its own listener, hence ToStaffLocal. Reconnects with backoff until ctx ends.
func (h *Hub) ListenTodos(ctx context.Context, connect func(context.Context) (*pgx.Conn, error)) {
	d := newTodoDebouncer(todoDebounce, func(id uuid.UUID) {
		h.ToStaffLocal(id, Event{Type: TodoEvent, Data: map[string]any{"tenantId": id}})
	})
	retry := time.Second
	for ctx.Err() == nil {
		err := h.listenOnce(ctx, connect, d, func() { retry = time.Second })
		if ctx.Err() != nil {
			return
		}
		slog.Warn("admin todo listener", "err", err, "retry", retry)
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		retry = min(retry*2, 30*time.Second)
	}
}

func (h *Hub) listenOnce(ctx context.Context, connect func(context.Context) (*pgx.Conn, error), d *todoDebouncer, ok func()) error {
	conn, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = conn.Close(cctx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+TodoChannel); err != nil {
		return err
	}
	ok()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if id, err := uuid.Parse(n.Payload); err == nil {
			d.add(id)
		}
	}
}

// todoDebouncer merges calls per tenant: the first add starts a timer, later adds within the window
// are absorbed; fire runs once per window.
type todoDebouncer struct {
	mu      sync.Mutex
	wait    time.Duration
	pending map[uuid.UUID]bool
	fire    func(uuid.UUID)
}

func newTodoDebouncer(wait time.Duration, fire func(uuid.UUID)) *todoDebouncer {
	return &todoDebouncer{wait: wait, pending: map[uuid.UUID]bool{}, fire: fire}
}

func (d *todoDebouncer) add(id uuid.UUID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending[id] {
		return
	}
	d.pending[id] = true
	time.AfterFunc(d.wait, func() {
		d.mu.Lock()
		delete(d.pending, id)
		d.mu.Unlock()
		d.fire(id)
	})
}
