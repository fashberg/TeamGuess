package logs

import (
	"context"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/store"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS set")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestWriterAndQueries writes through the real writer (CopyFrom, tenant resolution) and checks list filters,
// sorting, facets and groups. All rows carry a random tenant/marker so parallel data doesn't interfere.
func TestWriterAndQueries(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	slug := "logs-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Logs " + slug, Slug: slug}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ghost := uuid.New() // tenant that doesn't exist (e.g. deleted)
	t.Cleanup(func() {
		_, _ = d.Sys.Exec(ctx, `DELETE FROM system_logs WHERE tenant_id = ANY($1) OR tenant_slug = $2`, []uuid.UUID{tn.ID, ghost}, slug)
		_, _ = d.Sys.Exec(ctx, `DELETE FROM tenants WHERE id=$1`, tn.ID)
	})

	base := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	h := NewHandler(base)
	w := NewWriter(d.Sys, base)
	w.Start()
	h.Attach(w)
	log := slog.New(h)
	actor := uuid.New()
	ri := &RequestInfo{IP: "192.0.2.17", Method: "DELETE", Path: "/api/admin/users/x", RequestID: "r1"}
	ri.SetUser(actor)
	rctx := WithRequest(ctx, ri)

	log.InfoContext(rctx, "audit: person deleted", "tenant", slug, "critical", true, "note", "needle-"+slug) // slug → id resolved
	log.WarnContext(rctx, "login failed", "tenant", tn.ID, "reason", "invalid_code")                         // id → slug resolved
	log.Error("request failed", "tenant", tn.ID, "err", "boom")
	log.Info("audit: tenant deleted", "tenant", ghost, "critical", true)
	log.Info("audit: person deleted", "tenant", ghost)
	w.Close(ctx)

	tenantFilter := url.Values{"tenant": {tn.ID.String() + "," + ghost.String()}}
	f, err := ParseFilter(tenantFilter)
	if err != nil {
		t.Fatal(err)
	}
	items, total, err := List(ctx, d.Sys, f, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(items) != 5 {
		t.Fatalf("total %d items %d", total, len(items))
	}
	// default sort: ts desc → the last logged row first
	if items[0].Action != "person deleted" || items[0].TenantID == nil || *items[0].TenantID != ghost || items[0].TenantSlug != nil {
		t.Fatalf("first: %+v", items[0])
	}
	var resolved *Item
	for i := range items {
		if items[i].Category == CategoryAudit && items[i].TenantID != nil && *items[i].TenantID == tn.ID {
			resolved = &items[i]
		}
	}
	if resolved == nil || resolved.TenantSlug == nil || *resolved.TenantSlug != slug || resolved.TenantName == nil ||
		*resolved.TenantName != "Logs "+slug || !resolved.Critical || resolved.IP == nil || *resolved.IP != "192.0.2.17" ||
		resolved.UserID == nil || *resolved.UserID != actor || resolved.Method == nil || *resolved.Method != "DELETE" {
		t.Fatalf("resolved row: %+v", resolved)
	}

	check := func(name string, v url.Values, want int) {
		t.Helper()
		for k, vv := range tenantFilter {
			if _, ok := v[k]; !ok {
				v[k] = vv
			}
		}
		f, err := ParseFilter(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, total, err := List(ctx, d.Sys, f, ListOptions{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if total != want {
			t.Errorf("%s: total %d, want %d", name, total, want)
		}
	}
	check("critical", url.Values{"critical": {"true"}}, 2)
	check("level", url.Values{"level": {"warn,error"}}, 2)
	check("category", url.Values{"category": {"audit"}}, 3)
	check("action", url.Values{"action": {"person deleted"}}, 2)
	check("user", url.Values{"user": {actor.String()}}, 2)
	check("ip prefix", url.Values{"ip": {"192.0.2."}}, 2)
	check("ip no wildcard", url.Values{"ip": {"%"}}, 0)
	check("q attrs", url.Values{"q": {"NEEDLE-" + slug}}, 1)
	check("q slug", url.Values{"q": {slug}}, 3)
	check("only tenant", url.Values{"tenant": {tn.ID.String()}}, 3)
	check("to", url.Values{"to": {"2000-01-01T00:00:00Z"}}, 0)
	check("from", url.Values{"from": {time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}}, 5)

	// sort by level (severity, not alphabetical) asc: info < warn < error
	items, _, err = List(ctx, d.Sys, f, ListOptions{Sort: "level", Dir: "asc"})
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Level != LevelInfo || items[len(items)-1].Level != LevelError || items[len(items)-2].Level != LevelWarn {
		t.Fatalf("level sort: %v %v %v", items[0].Level, items[len(items)-2].Level, items[len(items)-1].Level)
	}
	for _, s := range []string{"tenant", "action", "user", "ip", "category", "bogus"} {
		if _, _, err := List(ctx, d.Sys, f, ListOptions{Sort: s, Dir: "asc", Limit: 2, Offset: 1}); err != nil {
			t.Fatalf("sort %s: %v", s, err)
		}
	}
	page, total, _ := List(ctx, d.Sys, f, ListOptions{Limit: 2, Offset: 4})
	if len(page) != 1 || total != 5 {
		t.Fatalf("paging: %d/%d", len(page), total)
	}

	// facets: the level facet ignores the level filter, others respect it
	ff, _ := ParseFilter(url.Values{"tenant": tenantFilter["tenant"], "level": {"error"}})
	facets, err := GetFacets(ctx, d.Sys, ff)
	if err != nil {
		t.Fatal(err)
	}
	levels := map[string]int{}
	for _, l := range facets.Levels {
		levels[l.Value] = l.Count
	}
	if levels["info"] != 3 || levels["warn"] != 1 || levels["error"] != 1 || facets.Levels[0].Value != "error" {
		t.Fatalf("level facet: %+v", facets.Levels)
	}
	if len(facets.Actions) != 1 || facets.Actions[0].Value != "request failed" || len(facets.Categories) != 1 {
		t.Fatalf("action/category facets: %+v %+v", facets.Actions, facets.Categories)
	}
	// tenant facet ignores the tenant filter but keeps level=error → only our tenant's error (other tenants may appear)
	found := false
	for _, tc := range facets.Tenants {
		if tc.ID != nil && *tc.ID == tn.ID {
			found = tc.Count == 1 && tc.Slug != nil && *tc.Slug == slug && tc.Name != nil
		}
	}
	if !found {
		t.Fatalf("tenant facet: %+v", facets.Tenants)
	}

	// groups
	dims, err := ParseDims("tenant,action")
	if err != nil {
		t.Fatal(err)
	}
	groups, err := Groups(ctx, d.Sys, f, dims)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 5 {
		t.Fatalf("groups: %v", groups)
	}
	for _, g := range groups {
		if _, ok := g["level"]; ok {
			t.Fatalf("unrequested dim set: %v", g)
		}
		if g["tenantId"] == nil || g["action"] == nil || g["count"] == nil || g["first"] == nil {
			t.Fatalf("group: %v", g)
		}
	}
	dims, _ = ParseDims("level")
	if groups, err = Groups(ctx, d.Sys, f, dims); err != nil || len(groups) != 3 || groups[0]["count"] != 3 {
		t.Fatalf("level groups: %v %v", groups, err)
	}
}

func TestCleanupRetention(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	marker := uuid.New() // tenant_id marker for this test's rows
	t.Cleanup(func() { _, _ = d.Sys.Exec(ctx, `DELETE FROM system_logs WHERE tenant_id=$1`, marker) })
	ins := func(action string, ts time.Time, critical bool) {
		if _, err := d.Sys.Exec(ctx, `INSERT INTO system_logs (ts, level, category, critical, action, tenant_id)
			VALUES ($1, 'info', 'audit', $2, $3, $4)`, ts, critical, action, marker); err != nil {
			t.Fatal(err)
		}
	}
	// dates far in the past: "now" for the cleanup is 2000-02-15, so no real rows are affected
	now := time.Date(2000, 2, 15, 0, 0, 0, 0, time.UTC)
	ins("old normal", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), false)      // > 30 days → deleted
	ins("recent normal", time.Date(2000, 2, 10, 0, 0, 0, 0, time.UTC), false)  // kept
	ins("old critical", time.Date(1999, 6, 1, 0, 0, 0, 0, time.UTC), true)     // < 365 days → kept
	ins("ancient critical", time.Date(1998, 1, 1, 0, 0, 0, 0, time.UTC), true) // > 365 days → deleted
	n, c, err := Cleanup(ctx, d.Sys, now, 30, 365)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 || c < 1 {
		t.Fatalf("deleted %d/%d", n, c)
	}
	rows, err := d.Sys.Query(ctx, `SELECT action FROM system_logs WHERE tenant_id=$1 ORDER BY action`, marker)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		left = append(left, a)
	}
	rows.Close()
	if len(left) != 2 || left[0] != "old critical" || left[1] != "recent normal" {
		t.Fatalf("left: %v", left)
	}
}
