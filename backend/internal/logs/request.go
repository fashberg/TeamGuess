// Package logs persists server logs (slog records >= info) into the platform table system_logs and serves
// them to the super admin log viewer.
//
//   - Handler wraps the stdout handler: output on stdout is unchanged, records are additionally queued for the Writer.
//   - Writer batches the queued entries asynchronously into Postgres (DB.Sys); errors/drops go to stdout only.
//   - RequestInfo carries request-level data (IP, method, path, request ID, tenant, user) through the context;
//     the *Context slog variants (slog.InfoContext(r.Context(), …)) attach it to the record.
//
// Conventions: audit messages start with "audit: " (category audit, the prefix is stripped from the action);
// events that must be kept long (AUDIT_RETENTION_DAYS) carry the attribute "critical", true.
package logs

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// RequestInfo: request-level log data. Created early in the middleware chain, tenant/user are filled in once
// known (auth middleware, logins). Safe for concurrent use (goroutines spawned by a handler may log with its ctx).
type RequestInfo struct {
	IP        string
	Method    string
	Path      string
	RequestID string

	mu         sync.Mutex
	tenantID   uuid.UUID
	tenantSlug string
	userID     uuid.UUID
	errLogged  bool
}

// SetTenant records the request's tenant (zero ID / empty slug leave the respective value unchanged).
func (ri *RequestInfo) SetTenant(id uuid.UUID, slug string) {
	if ri == nil {
		return
	}
	ri.mu.Lock()
	defer ri.mu.Unlock()
	if id != uuid.Nil {
		ri.tenantID = id
	}
	if slug != "" {
		ri.tenantSlug = slug
	}
}

// SetUser records the acting user of the request.
func (ri *RequestInfo) SetUser(id uuid.UUID) {
	if ri == nil {
		return
	}
	ri.mu.Lock()
	ri.userID = id
	ri.mu.Unlock()
}

// ErrorLogged reports whether an error-level record was already logged with this request's context
// (the request logger then doesn't add a generic "server error" entry for a 5xx response).
func (ri *RequestInfo) ErrorLogged() bool {
	if ri == nil {
		return false
	}
	ri.mu.Lock()
	defer ri.mu.Unlock()
	return ri.errLogged
}

func (ri *RequestInfo) markError() {
	ri.mu.Lock()
	ri.errLogged = true
	ri.mu.Unlock()
}

func (ri *RequestInfo) snapshot() (tenantID uuid.UUID, tenantSlug string, userID uuid.UUID) {
	ri.mu.Lock()
	defer ri.mu.Unlock()
	return ri.tenantID, ri.tenantSlug, ri.userID
}

type ctxKey struct{}

// WithRequest stores the request info in the context.
func WithRequest(ctx context.Context, ri *RequestInfo) context.Context {
	return context.WithValue(ctx, ctxKey{}, ri)
}

// FromContext returns the request info of the context (nil outside of requests).
func FromContext(ctx context.Context) *RequestInfo {
	if ctx == nil {
		return nil
	}
	ri, _ := ctx.Value(ctxKey{}).(*RequestInfo)
	return ri
}

// Detach returns a background context that keeps only the request info – for goroutines that outlive the
// request (e.g. sending mail) but should still log with the request's IP/tenant/user.
func Detach(ctx context.Context) context.Context {
	if ri := FromContext(ctx); ri != nil {
		return WithRequest(context.Background(), ri)
	}
	return context.Background()
}
