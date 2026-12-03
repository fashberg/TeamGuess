package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/store"
)

func (e *manualEnv) demoTenant(demo bool) store.Tenant {
	e.t.Helper()
	slug := "dt-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: "Demo " + slug, Slug: slug,
		Settings: store.TenantSettings{Demo: demo}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	return tn
}

// TestDemoEnter: only demo tenants, guest player without email, rate limit per IP, login page info.
func TestDemoEnter(t *testing.T) {
	e := newManualEnv(t)
	e.s.Entra = auth.NewEntra("", "", "", e.s.RDB)
	demo := e.demoTenant(true)
	normal := e.demoTenant(false)

	if r := e.do("GET", "/api/auth/tenant/"+demo.Slug, nil); r.code != 200 || r.body["demo"] != true || r.body["sso"] != false || r.body["manual"] != false {
		t.Errorf("tenant login info: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/auth/tenant/"+normal.Slug, nil); r.body["demo"] != false {
		t.Errorf("normal tenant login info: %v", r.body)
	}
	if r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": normal.Slug}); r.code != 404 || r.body["error"] != "not_demo_tenant" {
		t.Errorf("normal tenant: %d %v", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": "does-not-exist-" + uuid.NewString()[:6]}); r.code != 404 {
		t.Errorf("unknown tenant: %d", r.code)
	}

	r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": demo.Slug, "lang": "de"})
	if r.code != 200 {
		t.Fatalf("enter: %d %v", r.code, r.body)
	}
	sess := mtSession(t, r)
	me := e.do("GET", "/api/me", nil, sess)
	user, _ := me.body["user"].(map[string]any)
	if me.code != 200 || user["guest"] != true || user["email"] != "" || user["role"] != store.RolePlayer ||
		!strings.HasPrefix(user["displayName"].(string), "Gast ") || me.body["profileComplete"] != true || me.body["photoUpload"] != false {
		t.Fatalf("me: %d %v", me.code, me.body)
	}
	if tn, _ := me.body["tenant"].(map[string]any); tn["demo"] != true {
		t.Errorf("me.tenant.demo: %v", me.body["tenant"])
	}
	if ai, _ := me.body["ai"].(map[string]any); ai["pool"] != true || ai["limit"] != float64(25) {
		t.Errorf("me.ai: %v", me.body["ai"])
	}
	en := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": demo.Slug, "lang": "en"})
	if u, _ := e.do("GET", "/api/me", nil, mtSession(t, en)).body["user"].(map[string]any); !strings.HasPrefix(u["displayName"].(string), "Guest ") {
		t.Errorf("english guest name: %v", u)
	}
	// Guests can play right away (an empty demo directory reports too_few_people until demo data is generated)
	if r := e.do("GET", "/api/game/next", nil, sess); r.code != 200 && r.body["error"] != "no_question" && r.body["error"] != "too_few_people" {
		t.Errorf("guest next: %d %v", r.code, r.body)
	}

	// 10 per IP and hour: 2 used above, 8 more succeed, then 429
	for i := 0; i < 8; i++ {
		if r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": demo.Slug}); r.code != 200 {
			t.Fatalf("enter %d: %d %v", i, r.code, r.body)
		}
	}
	if r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": demo.Slug}); r.code != 429 || r.body["error"] != "rate_limited" {
		t.Errorf("rate limit: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND guest AND role='player'`, demo.ID); n != 10 {
		t.Errorf("guests: %d", n)
	}

	// Suspended demo tenant: no guests
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET status='inactive' WHERE id=$1`, demo.ID); err != nil {
		t.Fatal(err)
	}
	e.ip = "203.0.113.77:1234"
	if r := e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": demo.Slug}); r.code != 403 {
		t.Errorf("inactive demo tenant: %d %v", r.code, r.body)
	}
}

// TestDemoHintOnlyForDemoTenants: the question view carries the correct index only in demo tenants.
func TestDemoHintOnlyForDemoTenants(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	for _, demo := range []bool{true, false} {
		tn := e.demoTenant(demo)
		uid := e.user(tn, "p."+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			_, err := store.InsertInstance(ctx, tx, store.NewInstance{TenantID: tn.ID, UserID: uid, Kind: "personalized",
				Payload: store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "personalized", TextEn: "Who?",
					Options: []store.PayloadOption{{En: "A"}, {En: "B"}, {En: "C"}, {En: "D"}}}},
				CorrectIndex: 2, Difficulty: 1})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		r := e.do("GET", "/api/game/next", nil, mtSession(t, *e.sessionFor(tn, uid, store.RolePlayer)))
		if r.code != 200 {
			t.Fatalf("next: %d %v", r.code, r.body)
		}
		hint, has := r.body["hint"].(map[string]any)
		if demo && (!has || hint["index"] != float64(2) || hint["afterMs"] != float64(3000)) {
			t.Errorf("demo tenant hint: %v", r.body)
		}
		if !demo && has {
			t.Errorf("normal tenant must not get a hint: %v", r.body)
		}
	}
}

// TestDemoSettingSuperAdminOnly: tenant admins can't switch the demo flag; demo actions are super admin only
// and only for demo tenants.
func TestDemoSettingSuperAdminOnly(t *testing.T) {
	e := newManualEnv(t)
	tn := e.demoTenant(false)
	admin := e.user(tn, "admin."+uuid.NewString()[:6]+"@corp.test", store.RoleTenantAdmin)
	ac := mtSession(t, *e.sessionFor(tn, admin, store.RoleTenantAdmin))
	body := map[string]any{"name": tn.Name, "slug": tn.Slug, "emailDomains": []string{}, "status": tn.Status,
		"settings": map[string]any{"demo": true}}
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), body, ac); r.code != 200 {
		t.Fatalf("tenant admin update: %d %v", r.code, r.body)
	}
	if cur, _ := store.GetTenant(context.Background(), e.s.DB.Sys, tn.ID); cur.Settings.Demo {
		t.Fatal("tenant admin switched on demo mode")
	}
	if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-ai/reset", nil, ac); r.code != 403 {
		t.Errorf("tenant admin reset: %d", r.code)
	}

	home := e.demoTenant(false)
	super := e.user(home, "super."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	sc := mtSession(t, *e.sessionFor(home, super, store.RoleSuperAdmin))
	if r := e.do("PUT", "/api/admin/tenants/"+tn.ID.String(), body, sc); r.code != 200 {
		t.Fatalf("super admin update: %d %v", r.code, r.body)
	}
	if cur, _ := store.GetTenant(context.Background(), e.s.DB.Sys, tn.ID); !cur.Settings.Demo {
		t.Fatal("super admin could not switch on demo mode")
	}
	if r := e.do("POST", "/api/admin/tenants/"+home.ID.String()+"/demo-data", nil, sc); r.code != 400 || r.body["error"] != "not_demo_tenant" {
		t.Errorf("demo data for a normal tenant: %d %v", r.code, r.body)
	}
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET demo_ai_used=25 WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
	list := e.do("GET", "/api/admin/tenants", nil, sc)
	found := false
	for _, x := range list.body["tenants"].([]any) {
		row := x.(map[string]any)
		if row["id"] == tn.ID.String() {
			found = true
			if ai, _ := row["demoAi"].(map[string]any); ai["used"] != float64(25) {
				t.Errorf("tenant list demoAi: %v", row["demoAi"])
			}
		}
	}
	if !found {
		t.Error("demo tenant missing from list")
	}
	if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-ai/reset", nil, sc); r.code != 200 {
		t.Errorf("reset: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT demo_ai_used FROM tenants WHERE id=$1`, tn.ID); n != 0 {
		t.Errorf("pool after reset: %d", n)
	}
}

// TestDemoDataGeneration: generates the fictional directory, re-running replaces it (guests untouched).
func TestDemoDataGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads portraits")
	}
	e := newManualEnv(t)
	tn := e.demoTenant(true)
	home := e.demoTenant(false)
	super := e.user(home, "super."+uuid.NewString()[:6]+"@corp.test", store.RoleSuperAdmin)
	sc := mtSession(t, *e.sessionFor(home, super, store.RoleSuperAdmin))
	guest := mtSession(t, e.do("POST", "/api/auth/demo/enter", map[string]string{"tenant": tn.Slug}))

	first := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-data", nil, sc)
	if first.code != 200 || first.body["people"].(float64) < 100 {
		t.Fatalf("generate: %d %v", first.code, first.body)
	}
	firstIDs := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND entra_oid LIKE 'demo-%'`, tn.ID)
	if firstIDs != int(first.body["people"].(float64)) {
		t.Errorf("people: %d vs %v", firstIDs, first.body["people"])
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND entra_oid LIKE 'demo-%' AND manager_id IS NOT NULL
		AND department_id IS NOT NULL AND hire_date IS NOT NULL AND coalesce(job_title,'') <> '' AND coalesce(location,'') <> ''`, tn.ID); n < firstIDs-12 {
		t.Errorf("incomplete demo profiles: %d of %d", n, firstIDs)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND entra_oid LIKE 'demo-%' AND role <> 'employee'`, tn.ID); n != 0 {
		t.Errorf("demo people with roles: %d", n)
	}
	var oldID uuid.UUID
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT id FROM users WHERE tenant_id=$1 AND entra_oid LIKE 'demo-%' LIMIT 1`, tn.ID).Scan(&oldID)

	second := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/demo-data", nil, sc)
	if second.code != 200 {
		t.Fatalf("regenerate: %d %v", second.code, second.body)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND entra_oid LIKE 'demo-%'`, tn.ID); n != int(second.body["people"].(float64)) {
		t.Errorf("after re-run: %d people (expected %v – old ones replaced)", n, second.body["people"])
	}
	if n := e.count(`SELECT count(*) FROM users WHERE id=$1`, oldID); n != 0 {
		t.Error("old demo person still there")
	}
	if r := e.do("GET", "/api/me", nil, guest); r.code != 200 {
		t.Errorf("guest gone after re-run: %d", r.code)
	}
}
