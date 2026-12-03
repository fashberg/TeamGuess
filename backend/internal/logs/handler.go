package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Levels and categories as stored in system_logs.
const (
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"

	CategorySystem  = "system"
	CategoryRequest = "request"
	CategoryAuth    = "auth"
	CategoryAudit   = "audit"
)

// AuditPrefix marks audit events ("audit: person deleted"); stripped from the stored action.
const AuditPrefix = "audit: "

// Entry is one persisted log row.
type Entry struct {
	TS         time.Time
	Level      string
	Category   string
	Critical   bool
	Action     string
	TenantID   uuid.UUID // uuid.Nil = none
	TenantSlug string
	UserID     uuid.UUID // uuid.Nil = none
	IP         string
	Method     string
	Path       string
	RequestID  string
	Attrs      []byte // JSON object
}

// sink is shared by a handler and all handlers derived from it (WithAttrs/WithGroup), so attaching the
// writer later (after the DB is open) reaches every logger.
type sink struct {
	w atomic.Pointer[Writer]
}

// Handler is a slog.Handler: it passes every record to the wrapped handler (stdout) and – once a Writer is
// attached – queues records >= info for persistence. Without a writer it behaves exactly like the wrapped one.
type Handler struct {
	next   slog.Handler
	sink   *sink
	pre    []groupedAttr // attributes from WithAttrs with the groups open at that time
	groups []string      // groups opened via WithGroup
}

type groupedAttr struct {
	groups []string
	attr   slog.Attr
}

// NewHandler wraps next (e.g. the stdout text handler).
func NewHandler(next slog.Handler) *Handler {
	return &Handler{next: next, sink: &sink{}}
}

// Attach starts persisting through w (nil detaches).
func (h *Handler) Attach(w *Writer) { h.sink.w.Store(w) }

func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	pre := make([]groupedAttr, len(h.pre), len(h.pre)+len(attrs))
	copy(pre, h.pre)
	for _, a := range attrs {
		pre = append(pre, groupedAttr{groups: h.groups, attr: a})
	}
	return &Handler{next: h.next.WithAttrs(attrs), sink: h.sink, pre: pre, groups: h.groups}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, len(h.groups), len(h.groups)+1)
	copy(groups, h.groups)
	return &Handler{next: h.next.WithGroup(name), sink: h.sink, pre: h.pre, groups: append(groups, name)}
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.next.Handle(ctx, r)
	ri := FromContext(ctx)
	if ri != nil && r.Level >= slog.LevelError {
		ri.markError()
	}
	if w := h.sink.w.Load(); w != nil && r.Level >= slog.LevelInfo {
		w.enqueue(h.entry(r, ri))
	}
	return err
}

// Entry converts a record into a log row (exported for tests; ri may be nil).
func (h *Handler) entry(r slog.Record, ri *RequestInfo) Entry {
	e := Entry{TS: r.Time, Level: LevelName(r.Level)}
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	e.Action, e.Category = Classify(r.Message)
	attrs := map[string]any{}
	var tenantID, by, user uuid.UUID
	var tenantSlug string
	tenantGiven := false
	var apply func(groups []string, a slog.Attr)
	apply = func(groups []string, a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		if a.Value.Kind() == slog.KindGroup {
			sub := groups
			if a.Key != "" {
				sub = append(append([]string{}, groups...), a.Key)
			}
			for _, ga := range a.Value.Group() {
				apply(sub, ga)
			}
			return
		}
		if len(groups) == 0 { // known top-level attributes → columns
			switch a.Key {
			case "critical":
				if a.Value.Kind() == slog.KindBool {
					e.Critical = a.Value.Bool()
					return
				}
			case "tenant":
				tenantGiven = true
				s := valueString(a.Value)
				if id, err := uuid.Parse(s); err == nil {
					if id != uuid.Nil {
						tenantID = id
					}
				} else if s != "" {
					tenantSlug = s
				}
				return
			case "by":
				if id, ok := valueUUID(a.Value); ok {
					by = id
					return
				}
			case "user":
				if id, ok := valueUUID(a.Value); ok {
					user = id // subject; stays in attrs as well
				}
			}
		}
		m := attrs
		for _, g := range groups {
			sub, ok := m[g].(map[string]any)
			if !ok {
				sub = map[string]any{}
				m[g] = sub
			}
			m = sub
		}
		m[a.Key] = convert(a.Value)
	}
	for _, pa := range h.pre {
		apply(pa.groups, pa.attr)
	}
	r.Attrs(func(a slog.Attr) bool {
		apply(h.groups, a)
		return true
	})

	var reqTenant, reqUser uuid.UUID
	var reqSlug string
	if ri != nil {
		e.IP, e.Method, e.Path, e.RequestID = ri.IP, ri.Method, ri.Path, ri.RequestID
		reqTenant, reqSlug, reqUser = ri.snapshot()
	}
	// Tenant: explicit attribute wins (e.g. a super admin acting on another tenant; "" = platform-wide, no tenant),
	// else the request's tenant.
	switch {
	case tenantGiven:
		e.TenantID, e.TenantSlug = tenantID, tenantSlug
		if tenantID != uuid.Nil && tenantID == reqTenant && tenantSlug == "" {
			e.TenantSlug = reqSlug
		}
		if tenantSlug != "" && tenantSlug == reqSlug && tenantID == uuid.Nil {
			e.TenantID = reqTenant
		}
	default:
		e.TenantID, e.TenantSlug = reqTenant, reqSlug
	}
	// Acting user: "by", else the request principal, else "user" (e.g. logins before a session exists).
	switch {
	case by != uuid.Nil:
		e.UserID = by
	case reqUser != uuid.Nil:
		e.UserID = reqUser
	default:
		e.UserID = user
	}
	b, err := json.Marshal(attrs)
	if err != nil {
		b = []byte(`{}`)
	}
	e.Attrs = b
	return e
}

// LevelName maps a slog level to the stored level.
func LevelName(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return LevelDebug
	case l < slog.LevelWarn:
		return LevelInfo
	case l < slog.LevelError:
		return LevelWarn
	}
	return LevelError
}

// Classify derives action and category from the log message.
func Classify(msg string) (action, category string) {
	if a, ok := strings.CutPrefix(msg, AuditPrefix); ok {
		return strings.TrimSpace(a), CategoryAudit
	}
	switch {
	case msg == "slow request", msg == "request failed", msg == "server error", msg == "request error", msg == "request rejected",
		msg == "client error":
		return msg, CategoryRequest
	case strings.HasPrefix(msg, "login"), strings.HasPrefix(msg, "logout"), strings.Contains(msg, "signup"),
		strings.HasPrefix(msg, "entra"), strings.HasPrefix(msg, "password"), strings.HasPrefix(msg, "totp"),
		strings.HasPrefix(msg, "account switch"):
		return msg, CategoryAuth
	}
	return msg, CategorySystem
}

func valueString(v slog.Value) string {
	if v.Kind() == slog.KindString {
		return v.String()
	}
	if v.Kind() == slog.KindAny {
		switch x := v.Any().(type) {
		case uuid.UUID:
			return x.String()
		case *uuid.UUID:
			if x != nil {
				return x.String()
			}
			return ""
		case *string:
			if x != nil {
				return *x
			}
			return ""
		}
	}
	return v.String()
}

func valueUUID(v slog.Value) (uuid.UUID, bool) {
	if v.Kind() != slog.KindString && v.Kind() != slog.KindAny {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(valueString(v))
	return id, err == nil && id != uuid.Nil
}

func convert(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		f := v.Float64()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Sprint(f)
		}
		return f
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().Format(time.RFC3339Nano)
	case slog.KindGroup:
		m := map[string]any{}
		for _, a := range v.Group() {
			m[a.Key] = convert(a.Value.Resolve())
		}
		return m
	}
	x := v.Any()
	if rv := reflect.ValueOf(x); !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return nil // also typed nil pointers (a nil *T's String/Error method may panic)
	}
	switch x := x.(type) {
	case error:
		return x.Error()
	case uuid.UUID:
		return x.String()
	case fmt.Stringer:
		return x.String()
	case []byte:
		return string(x)
	default:
		if b, err := json.Marshal(x); err == nil {
			return json.RawMessage(b)
		}
		return fmt.Sprint(x)
	}
}
