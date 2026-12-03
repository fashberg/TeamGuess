package api

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/logs"
	"github.com/teamguess/backend/internal/store"
)

// persistLogs routes slog through a persisting logs.Handler for the duration of fn (flushed afterwards).
func (e *manualEnv) persistLogs(fn func()) {
	e.t.Helper()
	old := slog.Default()
	base := slog.NewTextHandler(io.Discard, nil)
	h := logs.NewHandler(base)
	w := logs.NewWriter(e.s.DB.Sys, base)
	w.Start()
	h.Attach(w)
	slog.SetDefault(slog.New(h))
	defer func() {
		slog.SetDefault(old)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		w.Close(ctx)
	}()
	fn()
}

func TestAdminLogs(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(ctx, `DELETE FROM system_logs WHERE tenant_id=$1`, tn.ID) })
	adminEmail := "adm-" + uuid.NewString()[:6] + "@x.test"
	admin := e.user(tn, adminEmail, store.RoleTenantAdmin)
	adminSess := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	superSess := e.superSession()

	e.persistLogs(func() {
		if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/invite-link", nil, adminSess...); r.code != 200 {
			t.Fatalf("invite link: %d %v", r.code, r.body)
		}
		if r := e.do("POST", "/api/auth/logout", nil, adminSess...); r.code != 200 {
			t.Fatalf("logout: %d", r.code)
		}
	})

	// non-super admins: 403 on all endpoints
	adminSess = e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies
	for _, p := range []string{"/api/admin/logs", "/api/admin/logs/facets", "/api/admin/logs/groups?by=tenant"} {
		if r := e.do("GET", p, nil, adminSess...); r.code != 403 {
			t.Errorf("%s as tenant admin: %d", p, r.code)
		}
	}

	q := url.Values{"tenant": {tn.ID.String()}}
	qc := url.Values{"tenant": {tn.ID.String()}, "category": {"audit,auth"}} // robust against a "slow request" row
	r := e.do("GET", "/api/admin/logs?"+qc.Encode(), nil, superSess...)
	if r.code != 200 {
		t.Fatalf("list: %d %v", r.code, r.body)
	}
	if r.body["total"] != float64(2) {
		t.Fatalf("total: %v", r.body)
	}
	items := r.body["items"].([]any)
	byAction := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		byAction[m["action"].(string)] = m
	}
	inv := byAction["tenant invite link generated"]
	if inv == nil || inv["critical"] != true || inv["category"] != "audit" || inv["userId"] != admin.String() ||
		inv["userEmail"] != adminEmail || inv["tenantSlug"] != tn.Slug || inv["tenantName"] != tn.Name ||
		inv["method"] != "POST" || inv["path"] != "/api/admin/tenants/"+tn.ID.String()+"/invite-link" || inv["ip"] == nil || inv["requestId"] == nil {
		t.Fatalf("invite link entry: %v", inv)
	}
	if out := byAction["logout"]; out == nil || out["category"] != "auth" || out["userId"] != admin.String() || out["critical"] != false {
		t.Fatalf("logout entry: %v", out)
	}

	// filters + bad params
	if r := e.do("GET", "/api/admin/logs?"+q.Encode()+"&critical=true&sort=level&dir=asc", nil, superSess...); r.body["total"] != float64(1) {
		t.Fatalf("critical filter: %v", r.body)
	}
	if r := e.do("GET", "/api/admin/logs?tenant=nope", nil, superSess...); r.code != 400 || r.body["error"] != "bad_tenant" {
		t.Fatalf("bad tenant: %d %v", r.code, r.body)
	}

	r = e.do("GET", "/api/admin/logs/facets?"+q.Encode()+"&category=auth", nil, superSess...)
	if r.code != 200 {
		t.Fatalf("facets: %d %v", r.code, r.body)
	}
	cats := map[string]float64{}
	for _, c := range r.body["categories"].([]any) {
		m := c.(map[string]any)
		cats[m["value"].(string)] = m["count"].(float64)
	}
	if cats["audit"] != 1 || cats["auth"] != 1 || len(r.body["actions"].([]any)) != 1 || r.body["tenants"] == nil || r.body["levels"] == nil {
		t.Fatalf("facets: %v", r.body)
	}

	r = e.do("GET", "/api/admin/logs/groups?by=category,action&"+qc.Encode(), nil, superSess...)
	if r.code != 200 || len(r.body["groups"].([]any)) != 2 {
		t.Fatalf("groups: %d %v", r.code, r.body)
	}
	g := r.body["groups"].([]any)[0].(map[string]any)
	if _, ok := g["tenantId"]; ok || g["category"] == nil || g["action"] == nil || g["count"] != float64(1) || g["first"] == nil || g["last"] == nil {
		t.Fatalf("group: %v", g)
	}
	if r := e.do("GET", "/api/admin/logs/groups?by=nope", nil, superSess...); r.code != 400 {
		t.Fatalf("bad by: %d", r.code)
	}
}
