package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/store"
)

// planTenant: tenant with plan (manual sign-in, active) plus a super admin session in it.
func (e *manualEnv) planTenant(plan string) (store.Tenant, *mtResp) {
	e.t.Helper()
	tn := e.tenant(store.TenantActive, false)
	e.setPlan(tn, plan)
	tn.Plan = plan
	sa := e.user(tn, "sa-"+uuid.NewString()[:6]+"@x.test", store.RoleSuperAdmin)
	return tn, e.sessionFor(tn, sa, store.RoleSuperAdmin)
}

func (e *manualEnv) setPlan(tn store.Tenant, plan string) {
	e.t.Helper()
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET plan=$2 WHERE id=$1`, tn.ID, plan); err != nil {
		e.t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)
}

func (e *manualEnv) users(tn store.Tenant, role string, n int) []uuid.UUID {
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = e.user(tn, fmt.Sprintf("%s%d-%s@x.test", role, i, uuid.NewString()[:6]), role)
	}
	return ids
}

func (e *manualEnv) patchRole(tn store.Tenant, sess *mtResp, id uuid.UUID, role string) mtResp {
	e.t.Helper()
	return e.do("PATCH", "/api/admin/users/"+id.String()+"?tenant="+tn.ID.String(), map[string]any{"role": role}, sess.cookies...)
}

func wantPlanLimit(t *testing.T, r mtResp, limit string, max int) {
	t.Helper()
	if r.code != 403 || r.body["error"] != "plan_limit" || r.body["limit"] != limit || r.body["max"] != float64(max) {
		t.Fatalf("want plan_limit %s/%d, got %d %v", limit, max, r.code, r.body)
	}
}

// TestPlanTenantDefaults: tenants created via the admin API start on "free" (manual sign-in), migrated/other
// tenants keep the column default "unlimited"; only super admins change plan and AI override.
func TestPlanTenantDefaults(t *testing.T) {
	e := newManualEnv(t)
	old := e.tenant(store.TenantActive, false) // like a migrated tenant (no plan given)
	if old.Plan != "unlimited" {
		t.Fatalf("migrated/default plan: %q", old.Plan)
	}
	sa := e.user(old, "sa@x.test", store.RoleSuperAdmin)
	sess := e.sessionFor(old, sa, store.RoleSuperAdmin)
	slug := "pl-" + uuid.NewString()[:8]
	r := e.do("POST", "/api/admin/tenants", map[string]any{"name": slug, "slug": slug, "edition": "company"}, sess.cookies...)
	if r.code != 201 || r.body["plan"] != "free" {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, id) })
	if st, _ := r.body["settings"].(map[string]any); st["authMode"] != "manual" {
		t.Errorf("free without SSO → manual sign-in: %v", st)
	}
	r = e.do("POST", "/api/admin/tenants", map[string]any{"name": slug + "x", "slug": slug + "x", "plan": "gold", "edition": "company"}, sess.cookies...)
	if r.code != 400 || r.body["error"] != "invalid_plan" {
		t.Errorf("invalid plan: %d %v", r.code, r.body)
	}
	// super admin: plan + override
	r = e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug, "plan": "pro", "aiMonthlyOverride": 123}, sess.cookies...)
	if r.code != 200 || r.body["plan"] != "pro" || r.body["aiMonthlyOverride"] != float64(123) {
		t.Fatalf("update: %d %v", r.code, r.body)
	}
	// older client without plan fields keeps plan and override
	r = e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug}, sess.cookies...)
	if r.body["plan"] != "pro" || r.body["aiMonthlyOverride"] != float64(123) {
		t.Errorf("keep: %v", r.body)
	}
	// tenant admin can't change it
	tid, _ := uuid.Parse(id)
	tn, _ := store.GetTenant(context.Background(), e.s.DB.Sys, tid)
	ta := e.user(tn, "ta@x.test", store.RoleTenantAdmin)
	r = e.do("PUT", "/api/admin/tenants/"+id, map[string]any{"name": slug, "plan": "unlimited", "aiMonthlyOverride": 99999},
		e.sessionFor(tn, ta, store.RoleTenantAdmin).cookies...)
	if r.code != 200 || r.body["plan"] != "pro" || r.body["aiMonthlyOverride"] != float64(123) {
		t.Errorf("tenant admin changed plan: %d %v", r.code, r.body)
	}
	// list: plans, limits and usage
	r = e.do("GET", "/api/admin/tenants", nil, e.sessionFor(tn, ta, store.RoleTenantAdmin).cookies...)
	plansList, _ := r.body["plans"].([]any)
	list, _ := r.body["tenants"].([]any)
	if len(plansList) != 4 || len(list) != 1 {
		t.Fatalf("list: %v", r.body)
	}
	row := list[0].(map[string]any)
	lim, usage := row["limits"].(map[string]any), row["usage"].(map[string]any)
	if lim["players"] != float64(500) || lim["aiMonthly"] != float64(123) || lim["questionsPerDay"] != nil || lim["sso"] != true ||
		usage["admins"] != float64(1) || usage["players"] != float64(1) || usage["objects"] != float64(1) {
		t.Errorf("limits/usage: %v %v", lim, usage)
	}
}

// TestPlanRoleLimits: players/moderators/admins block exactly at the limit, allow below it, unlimited never
// blocks, a downgrade keeps existing roles (over limit) but blocks new ones.
func TestPlanRoleLimits(t *testing.T) {
	e := newManualEnv(t)
	tn, sess := e.planTenant("free")
	players := e.users(tn, store.RolePlayer, 4)
	emps := e.users(tn, store.RoleEmployee, 2)
	e.users(tn, store.RolePlayer, 1) // 5th player
	// guests don't count
	if _, err := e.s.DB.Sys.Exec(context.Background(), `INSERT INTO users (tenant_id, email, display_name, role, guest)
		VALUES ($1, $2, 'Guest', 'player', true)`, tn.ID, "guest-"+uuid.NewString()[:6]+"@guest.local"); err != nil {
		t.Fatal(err)
	}
	wantPlanLimit(t, e.patchRole(tn, sess, emps[0], store.RolePlayer), "players", 5)
	if e.role(tn, emps[0]) != store.RoleEmployee {
		t.Fatal("must stay employee")
	}
	// free a seat (opt-out by admin) → promotion works again, opting back in is blocked
	if r := e.do("PATCH", "/api/admin/users/"+players[0].String()+"?tenant="+tn.ID.String(), map[string]any{"adminOptOut": true}, sess.cookies...); r.code != 200 {
		t.Fatal(r.code, r.body)
	}
	if r := e.patchRole(tn, sess, emps[0], store.RolePlayer); r.code != 200 {
		t.Fatalf("below the limit: %d %v", r.code, r.body)
	}
	r := e.do("PATCH", "/api/admin/users/"+players[0].String()+"?tenant="+tn.ID.String(), map[string]any{"adminOptOut": false}, sess.cookies...)
	wantPlanLimit(t, r, "players", 5)

	// moderators: free = 0
	wantPlanLimit(t, e.patchRole(tn, sess, players[1], store.RoleModerator), "moderators", 0)
	// admins: free = 1 (the super admin doesn't count)
	if r := e.patchRole(tn, sess, players[1], store.RoleTenantAdmin); r.code != 200 {
		t.Fatalf("first admin: %d %v", r.code, r.body)
	}
	wantPlanLimit(t, e.patchRole(tn, sess, players[2], store.RoleTenantAdmin), "admins", 1)
	// super admin invite of a tenant admin counts too
	r = e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/invites", map[string]any{"email": "new-admin@x.test"}, sess.cookies...)
	wantPlanLimit(t, r, "admins", 1)
	// role changes inside the seats (admin → player) are always allowed
	if r := e.patchRole(tn, sess, players[1], store.RolePlayer); r.code != 200 {
		t.Fatalf("demote: %d %v", r.code, r.body)
	}

	// downgrade: pro with 3 moderators → free keeps them (over limit) but blocks new ones
	e.setPlan(tn, "pro")
	for _, id := range players[1:4] {
		if r := e.patchRole(tn, sess, id, store.RoleModerator); r.code != 200 {
			t.Fatalf("pro moderator: %d %v", r.code, r.body)
		}
	}
	e.setPlan(tn, "free")
	for _, id := range players[1:4] {
		if e.role(tn, id) != store.RoleModerator {
			t.Fatal("downgrade must keep existing moderators")
		}
	}
	wantPlanLimit(t, e.patchRole(tn, sess, emps[1], store.RoleModerator), "moderators", 0)
	r = e.do("GET", "/api/admin/tenants", nil, sess.cookies...)
	for _, x := range r.body["tenants"].([]any) {
		if row := x.(map[string]any); row["id"] == tn.ID.String() {
			if u := row["usage"].(map[string]any); u["moderators"] != float64(3) || u["players"] != float64(5) {
				t.Errorf("usage after downgrade: %v", u)
			}
		}
	}

	// unlimited never blocks
	e.setPlan(tn, "unlimited")
	for _, id := range e.users(tn, store.RoleEmployee, 3) {
		if r := e.patchRole(tn, sess, id, store.RoleModerator); r.code != 200 {
			t.Fatalf("unlimited: %d %v", r.code, r.body)
		}
	}
	if r := e.patchRole(tn, sess, emps[1], store.RoleTenantAdmin); r.code != 200 {
		t.Fatalf("unlimited admin: %d %v", r.code, r.body)
	}
}

// TestPlanTeamFull: unlock on login (status active) stops at the player limit → employee + "team full" in /me.
func TestPlanTeamFull(t *testing.T) {
	e := newManualEnv(t)
	tn, _ := e.planTenant("free")
	e.users(tn, store.RolePlayer, 4)
	a, b := e.user(tn, "a@x.test", store.RoleEmployee), e.user(tn, "b@x.test", store.RoleEmployee)
	if res := e.s.Engine.OnLogin(context.Background(), tn, a, ""); !res.Promoted || res.TeamFull {
		t.Fatalf("below the limit: %+v", res)
	}
	if res := e.s.Engine.OnLogin(context.Background(), tn, b, ""); res.Promoted || !res.TeamFull || e.role(tn, b) != store.RoleEmployee {
		t.Fatalf("at the limit: %+v", res)
	}
	r := e.do("GET", "/api/me", nil, e.sessionFor(tn, b, store.RoleEmployee).cookies...)
	if r.code != 200 || r.body["teamFull"] != true {
		t.Errorf("me: %d %v", r.code, r.body["teamFull"])
	}
	r = e.do("GET", "/api/me", nil, e.sessionFor(tn, a, store.RolePlayer).cookies...)
	if r.body["teamFull"] != false {
		t.Errorf("players never see the notice: %v", r.body["teamFull"])
	}
}

// TestPlanObjectsImport: the XLSX import updates existing people but creates new ones only up to the object
// limit and reports the rest as skipped; self-registration is refused once the limit is reached.
func TestPlanObjectsImport(t *testing.T) {
	e := newManualEnv(t)
	tn, _ := e.planTenant("free") // 50 objects; the super admin doesn't count
	e.users(tn, store.RoleEmployee, 47)
	var first string
	if err := e.s.DB.Sys.QueryRow(context.Background(), `SELECT email FROM users WHERE tenant_id=$1 AND role='employee' LIMIT 1`, tn.ID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	rows := []directory.ImportRow{{Row: 2, Email: first, GivenName: "Up", Surname: "Dated"}}
	for i := 0; i < 5; i++ {
		rows = append(rows, directory.ImportRow{Row: 3 + i, Email: fmt.Sprintf("new%d@x.test", i), GivenName: "New", Surname: fmt.Sprint(i)})
	}
	_, sum, err := e.s.applyImport(context.Background(), tn, rows, false, true) // preview
	if err != nil || sum.Created != 3 || sum.SkippedPlan != 2 || sum.Updated != 1 {
		t.Fatalf("preview: %+v %v", sum, err)
	}
	res, sum, err := e.s.applyImport(context.Background(), tn, rows, false, false)
	if err != nil || sum.Created != 3 || sum.SkippedPlan != 2 || res[5].Status != "skipped_plan" {
		t.Fatalf("import: %+v %v", sum, err)
	}
	if n := e.count(`SELECT count(*) FROM users WHERE tenant_id=$1 AND role <> 'super_admin'`, tn.ID); n != 50 {
		t.Errorf("objects: %d", n)
	}
	// re-import: everything exists or is skipped – nothing new, updates still work
	rows[0].JobTitle = "Changed"
	if _, sum, _ = e.s.applyImport(context.Background(), tn, rows, false, false); sum.Created != 0 || sum.SkippedPlan != 2 || sum.Updated < 1 {
		t.Errorf("re-import: %+v", sum)
	}
	// object limit also stops the creation of single accounts
	_, err = e.s.emailAccount(context.Background(), store.Tenant{ID: tn.ID, Plan: "free", Status: store.TenantActive,
		EmailDomains: []string{"x.test"}, Settings: store.TenantSettings{AuthMode: store.AuthManual, AllowNewUsers: true}},
		"another@x.test", emailPending{})
	if err == nil || !strings.Contains(err.Error(), "plan_limit") {
		t.Errorf("self-registration beyond the object limit: %v", err)
	}
}

// TestPlanSSO: free/basic tenants can't use Entra SSO / Graph sync.
func TestPlanSSO(t *testing.T) {
	e := newManualEnv(t)
	slug := "sso-" + uuid.NewString()[:8]
	tn, err := store.CreateTenant(context.Background(), e.s.DB.Sys, store.TenantInput{Name: slug, Slug: slug, Plan: "basic",
		Status: store.TenantActive}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.DB.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })
	sa := e.sessionFor(tn, e.user(tn, "sa@x.test", store.RoleSuperAdmin), store.RoleSuperAdmin)
	wantPlanLimit(t, e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/sync", nil, sa.cookies...), "sso", 0)
	wantPlanLimit(t, e.do("PUT", "/api/admin/tenants/"+tn.ID.String()+"/sso", map[string]any{"entraTenantId": uuid.NewString()}, sa.cookies...), "sso", 0)
	r := e.do("GET", "/api/auth/entra/start?tenant="+slug, nil)
	if r.code != 302 {
		t.Fatalf("entra start: %d", r.code)
	}
	e.setPlan(tn, "pro")
	if r := e.do("POST", "/api/admin/tenants/"+tn.ID.String()+"/sync", nil, sa.cookies...); r.code == 403 {
		t.Errorf("pro allows sync: %v", r.body)
	}
}

// TestPlanQuestionsPerDay: the plan caps the effective question limit (tenant setting 120 → free 50).
func TestPlanQuestionsPerDay(t *testing.T) {
	e := newManualEnv(t)
	tn, _ := e.planTenant("free")
	tn.Settings.DailyQuestionLimit = mtPtr(120)
	if pol := e.s.Engine.DailyLimit(context.Background(), tn); pol.Limit != 50 {
		t.Errorf("free caps the question limit: %+v", pol)
	}
	tn.Plan = "unlimited"
	if pol := e.s.Engine.DailyLimit(context.Background(), tn); pol.Limit != 120 {
		t.Errorf("unlimited keeps the setting: %+v", pol)
	}
}
