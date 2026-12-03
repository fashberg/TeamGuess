package api

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/store"
)

func TestErrorLogging(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newManualEnv(t)
	tn := e.tenant(store.TenantActive, false)
	id := e.user(tn, "errlog@x.test", store.RolePlayer)
	c := e.sessionFor(tn, id, store.RolePlayer).cookies
	// unexpected rejection (a player on an admin route) → error with code
	e.do("GET", "/api/admin/users", nil, c...)
	if !strings.Contains(buf.String(), `level=ERROR msg="request error"`) || !strings.Contains(buf.String(), "code=forbidden") {
		t.Errorf("403 not logged as error: %s", buf.String())
	}
	// client report
	buf.Reset()
	r := e.do("POST", "/api/client-errors", map[string]any{"kind": "js", "message": "x is undefined", "page": "/family?token=secret",
		"stack": "at foo"}, c...)
	if r.code != 204 || !strings.Contains(buf.String(), `msg="client error"`) || !strings.Contains(buf.String(), "x is undefined") ||
		strings.Contains(buf.String(), "secret") {
		t.Errorf("client error: %d %s", r.code, buf.String())
	}
	if r := e.do("POST", "/api/client-errors", map[string]any{"kind": "js"}); r.code != 401 {
		t.Errorf("anonymous report: %d", r.code)
	}
}

func TestErrorCodeCapped(t *testing.T) {
	var c capped
	_, _ = c.Write([]byte(`{"error":"forbidden"}`))
	_, _ = c.Write(bytes.Repeat([]byte("x"), 5000))
	if c.Len() != errBodyMax || errorCode([]byte(`{"error":"forbidden"}`)) != "forbidden" || errorCode([]byte("nope")) != "" {
		t.Errorf("capped %d", c.Len())
	}
}
