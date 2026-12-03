package logs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// capture: a handler whose entries are collected instead of written (the writer queue is read directly).
func capture(t *testing.T) (*slog.Logger, *Writer, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	base := slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})
	h := NewHandler(base)
	w := NewWriter(nil, base) // not started: entries stay in the channel
	h.Attach(w)
	return slog.New(h), w, &out
}

func next(t *testing.T, w *Writer) Entry {
	t.Helper()
	select {
	case e := <-w.ch:
		return e
	default:
		t.Fatal("no entry queued")
		return Entry{}
	}
}

func attrs(t *testing.T, e Entry) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(e.Attrs, &m); err != nil {
		t.Fatalf("attrs %s: %v", e.Attrs, err)
	}
	return m
}

func TestHandlerMapping(t *testing.T) {
	log, w, out := capture(t)
	tenant, actor, subject := uuid.New(), uuid.New(), uuid.New()

	log.Info("audit: person deleted", "tenant", tenant, "by", actor, "user", subject, "critical", true, "err", errors.New("boom"),
		"dur", 1500*time.Millisecond)
	e := next(t, w)
	if e.Action != "person deleted" || e.Category != CategoryAudit || !e.Critical || e.Level != LevelInfo {
		t.Fatalf("mapping: %+v", e)
	}
	if e.TenantID != tenant || e.TenantSlug != "" || e.UserID != actor {
		t.Fatalf("columns: %+v", e)
	}
	a := attrs(t, e)
	if _, ok := a["critical"]; ok {
		t.Error("critical must not stay in attrs")
	}
	if _, ok := a["by"]; ok {
		t.Error("by must not stay in attrs")
	}
	if _, ok := a["tenant"]; ok {
		t.Error("tenant must not stay in attrs")
	}
	if a["user"] != subject.String() || a["err"] != "boom" || a["dur"] != "1.5s" {
		t.Errorf("attrs: %v", a)
	}
	if !strings.Contains(out.String(), "audit: person deleted") || !strings.Contains(out.String(), "critical=true") {
		t.Errorf("stdout output changed: %s", out.String())
	}

	// slug tenant, warn level, auth category, "user" as actor without principal
	log.Warn("login failed", "tenant", "acme", "user", subject, "reason", "invalid_code")
	e = next(t, w)
	if e.TenantSlug != "acme" || e.TenantID != uuid.Nil || e.Level != LevelWarn || e.Category != CategoryAuth || e.UserID != subject {
		t.Fatalf("slug/auth: %+v", e)
	}
	// request category, error level
	log.Error("request failed", "err", "x")
	if e = next(t, w); e.Category != CategoryRequest || e.Level != LevelError || e.Critical {
		t.Fatalf("request: %+v", e)
	}
	// debug is never persisted
	log.Debug("http", "path", "/x")
	select {
	case e := <-w.ch:
		t.Fatalf("debug persisted: %+v", e)
	default:
	}
	// "critical" with a non-bool value stays an attribute
	log.Info("something", "critical", "yes")
	if e = next(t, w); e.Critical || attrs(t, e)["critical"] != "yes" || e.Category != CategorySystem {
		t.Fatalf("non-bool critical: %+v", e)
	}
	// explicit empty tenant = platform-wide (no tenant even inside a tenant request)
	ri := &RequestInfo{}
	ri.SetTenant(tenant, "acme")
	log.InfoContext(WithRequest(context.Background(), ri), "audit: smtp settings saved", "tenant", "")
	if e = next(t, w); e.TenantID != uuid.Nil || e.TenantSlug != "" {
		t.Fatalf("platform-wide: %+v", e)
	}
}

func TestHandlerRequestContext(t *testing.T) {
	log, w, _ := capture(t)
	tenant, user, other := uuid.New(), uuid.New(), uuid.New()
	ri := &RequestInfo{IP: "10.1.2.3", Method: "POST", Path: "/api/x", RequestID: "req-1"}
	ri.SetTenant(tenant, "acme")
	ri.SetUser(user)
	ctx := WithRequest(context.Background(), ri)

	log.InfoContext(ctx, "audit: thing", "user", other)
	e := next(t, w)
	if e.IP != "10.1.2.3" || e.Method != "POST" || e.Path != "/api/x" || e.RequestID != "req-1" {
		t.Fatalf("request info: %+v", e)
	}
	if e.TenantID != tenant || e.TenantSlug != "acme" || e.UserID != user {
		t.Fatalf("principal wins over subject: %+v", e)
	}
	// explicit tenant attribute wins over the request's tenant
	foreign := uuid.New()
	log.InfoContext(ctx, "audit: thing", "tenant", foreign.String())
	if e = next(t, w); e.TenantID != foreign || e.TenantSlug != "" {
		t.Fatalf("attr tenant: %+v", e)
	}
	// same tenant by id → slug filled from the request
	log.InfoContext(ctx, "audit: thing", "tenant", tenant)
	if e = next(t, w); e.TenantID != tenant || e.TenantSlug != "acme" {
		t.Fatalf("same tenant: %+v", e)
	}
	// without *Context variant no request data
	log.Info("plain")
	if e = next(t, w); e.IP != "" || e.TenantID != uuid.Nil {
		t.Fatalf("no ctx: %+v", e)
	}
	// errors mark the request (request logger skips its generic 5xx entry)
	if ri.ErrorLogged() {
		t.Fatal("not yet")
	}
	log.ErrorContext(ctx, "request failed")
	_ = next(t, w)
	if !ri.ErrorLogged() {
		t.Fatal("error not marked")
	}
	if FromContext(Detach(ctx)) != ri {
		t.Fatal("Detach must keep the request info")
	}
}

func TestHandlerAttrsAndGroups(t *testing.T) {
	log, w, _ := capture(t)
	tenant := uuid.New()
	l := log.With("tenant", tenant, "component", "x").WithGroup("g").With("a", 1)
	l.Info("audit: grouped", "b", 2, slog.Group("sub", "c", 3), "critical", true)
	e := next(t, w)
	if e.TenantID != tenant {
		t.Fatalf("WithAttrs tenant: %+v", e)
	}
	if e.Critical {
		t.Fatal("critical inside a group must not be treated as the flag")
	}
	a := attrs(t, e)
	g, _ := a["g"].(map[string]any)
	sub, _ := g["sub"].(map[string]any)
	if a["component"] != "x" || g["a"] != float64(1) || g["b"] != float64(2) || sub["c"] != float64(3) || g["critical"] != true {
		t.Fatalf("groups: %s", e.Attrs)
	}
	// derived loggers share the sink: detaching stops persisting everywhere
	log.Handler().(*Handler).Attach(nil)
	l.Info("audit: not persisted")
	select {
	case e := <-w.ch:
		t.Fatalf("persisted after detach: %+v", e)
	default:
	}
}

func TestQueueFullDrops(t *testing.T) {
	log, w, _ := capture(t)
	for i := 0; i < queueSize+5; i++ {
		log.Info("x")
	}
	if w.Dropped() != 5 {
		t.Fatalf("dropped %d", w.Dropped())
	}
}

func TestClassify(t *testing.T) {
	for msg, want := range map[string][2]string{
		"audit: tenant created": {"tenant created", CategoryAudit},
		"login":                 {"login", CategoryAuth},
		"logout":                {"logout", CategoryAuth},
		"login code not sent":   {"login code not sent", CategoryAuth},
		"self signup":           {"self signup", CategoryAuth},
		"slow request":          {"slow request", CategoryRequest},
		"server error":          {"server error", CategoryRequest},
		"job failed":            {"job failed", CategorySystem},
	} {
		if a, c := Classify(msg); a != want[0] || c != want[1] {
			t.Errorf("%q → %q/%q, want %v", msg, a, c, want)
		}
	}
}

func TestParseFilter(t *testing.T) {
	q := map[string][]string{"tenant": {uuid.Nil.String() + ",none"}, "level": {"warn,error"}, "critical": {"true"},
		"from": {"2026-01-01T00:00:00Z"}, "action": {"a,b"}}
	f, err := ParseFilter(q)
	if err != nil || !f.NoTenant || len(f.TenantIDs) != 1 || len(f.Levels) != 2 || !f.Critical || f.From == nil || len(f.Actions) != 2 {
		t.Fatalf("%+v %v", f, err)
	}
	for k, v := range map[string]string{"tenant": "nope", "level": "fatal", "category": "x", "from": "yesterday", "user": "x"} {
		if _, err := ParseFilter(map[string][]string{k: {v}}); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
	if _, err := ParseDims("tenant,tenant"); err == nil {
		t.Error("duplicate dims accepted")
	}
	if _, err := ParseDims("tenant,level,action,category"); err == nil {
		t.Error("4 dims accepted")
	}
}
