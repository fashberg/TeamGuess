package logs

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB: the part of the owner pool (DB.Sys) the writer and the queries need.
type DB interface {
	CopyFrom(ctx context.Context, table pgx.Identifier, cols []string, src pgx.CopyFromSource) (int64, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const (
	queueSize     = 10000
	batchSize     = 500
	flushInterval = time.Second
	dropReport    = time.Minute
	tenantTTL     = 10 * time.Minute
)

var columns = []string{"ts", "level", "category", "critical", "action", "tenant_id", "tenant_slug", "user_id",
	"remote_ip", "method", "path", "request_id", "attrs"}

// Writer persists queued entries in batches. Its own problems (write errors, dropped entries) are reported via
// out (stdout only) – never through the persisting handler, so there is no recursion.
type Writer struct {
	db      DB
	out     *slog.Logger
	ch      chan Entry
	dropped atomic.Int64
	closed  atomic.Bool
	stop    chan struct{}
	done    chan struct{}
	tenants map[string]tenantRef // key: "id:<uuid>" or "slug:<slug>"; only used by the writer goroutine
}

type tenantRef struct {
	id     uuid.UUID
	slug   string
	loaded time.Time
}

// NewWriter creates a writer; out receives the writer's own diagnostics (pass the stdout handler).
func NewWriter(db DB, out slog.Handler) *Writer {
	return &Writer{db: db, out: slog.New(out), ch: make(chan Entry, queueSize), stop: make(chan struct{}),
		done: make(chan struct{}), tenants: map[string]tenantRef{}}
}

// Start runs the batching loop in the background.
func (w *Writer) Start() { go w.loop() }

// Close stops accepting entries and flushes the queue (bounded by ctx).
func (w *Writer) Close(ctx context.Context) {
	if w.closed.Swap(true) {
		return
	}
	close(w.stop)
	select {
	case <-w.done:
	case <-ctx.Done():
		w.out.Warn("system logs: flush on shutdown timed out")
	}
}

// Dropped returns the number of entries dropped since the last report (queue full).
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

func (w *Writer) enqueue(e Entry) {
	if w.closed.Load() {
		return
	}
	select {
	case w.ch <- e:
	default:
		w.dropped.Add(1)
	}
}

func (w *Writer) loop() {
	defer close(w.done)
	tick := time.NewTicker(flushInterval)
	defer tick.Stop()
	report := time.NewTicker(dropReport)
	defer report.Stop()
	buf := make([]Entry, 0, batchSize)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := w.write(ctx, buf); err != nil {
			w.out.Warn("system logs: write failed", "rows", len(buf), "err", err)
		}
		buf = buf[:0]
	}
	for {
		select {
		case e := <-w.ch:
			buf = append(buf, e)
			if len(buf) >= batchSize {
				flush()
			}
		case <-tick.C:
			flush()
		case <-report.C:
			w.reportDrops()
		case <-w.stop:
			for {
				select {
				case e := <-w.ch:
					buf = append(buf, e)
					if len(buf) >= batchSize {
						flush()
					}
					continue
				default:
				}
				break
			}
			flush()
			w.reportDrops()
			return
		}
	}
}

func (w *Writer) reportDrops() {
	if n := w.dropped.Swap(0); n > 0 {
		w.out.Warn("system logs: queue full, entries dropped", "dropped", n)
	}
}

func (w *Writer) write(ctx context.Context, entries []Entry) error {
	w.resolveTenants(ctx, entries)
	rows := make([][]any, len(entries))
	for i, e := range entries {
		rows[i] = []any{e.TS, e.Level, e.Category, e.Critical, e.Action, nilUUID(e.TenantID), nilStr(e.TenantSlug),
			nilUUID(e.UserID), nilStr(e.IP), nilStr(e.Method), nilStr(e.Path), nilStr(e.RequestID), string(e.Attrs)}
	}
	_, err := w.db.CopyFrom(ctx, pgx.Identifier{"system_logs"}, columns, pgx.CopyFromRows(rows))
	return err
}

// resolveTenants fills the missing side of tenant_id/tenant_slug from a small cache of the tenants table.
func (w *Writer) resolveTenants(ctx context.Context, entries []Entry) {
	var ids []uuid.UUID
	var slugs []string
	now := time.Now()
	fresh := func(key string) bool {
		r, ok := w.tenants[key]
		return ok && now.Sub(r.loaded) < tenantTTL
	}
	for _, e := range entries {
		switch {
		case e.TenantID != uuid.Nil && e.TenantSlug == "" && !fresh("id:"+e.TenantID.String()):
			ids = append(ids, e.TenantID)
		case e.TenantID == uuid.Nil && e.TenantSlug != "" && !fresh("slug:"+e.TenantSlug):
			slugs = append(slugs, e.TenantSlug)
		}
	}
	if len(ids)+len(slugs) > 0 {
		for _, id := range ids { // negative cache (deleted tenants); overwritten below when found
			w.tenants["id:"+id.String()] = tenantRef{id: id, loaded: now}
		}
		for _, s := range slugs {
			w.tenants["slug:"+s] = tenantRef{slug: s, loaded: now}
		}
		if ids == nil {
			ids = []uuid.UUID{}
		}
		if slugs == nil {
			slugs = []string{}
		}
		rows, err := w.db.Query(ctx, `SELECT id, slug FROM tenants WHERE id = ANY($1) OR slug = ANY($2)`, ids, slugs)
		if err == nil {
			for rows.Next() {
				var r tenantRef
				if rows.Scan(&r.id, &r.slug) == nil {
					r.loaded = now
					w.tenants["id:"+r.id.String()] = r
					w.tenants["slug:"+r.slug] = r
				}
			}
			rows.Close()
		}
		if len(w.tenants) > 10000 { // bound the cache
			clear(w.tenants)
		}
	}
	for i := range entries {
		e := &entries[i]
		if e.TenantID != uuid.Nil && e.TenantSlug == "" {
			if r, ok := w.tenants["id:"+e.TenantID.String()]; ok && r.slug != "" {
				e.TenantSlug = r.slug
			}
		} else if e.TenantID == uuid.Nil && e.TenantSlug != "" {
			if r, ok := w.tenants["slug:"+e.TenantSlug]; ok && r.id != uuid.Nil {
				e.TenantID = r.id
			}
		}
	}
}

func nilUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func nilStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
