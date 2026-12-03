package api

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

func TestAdminDeleteTenant(t *testing.T) {
	e := newManualEnv(t)
	host := e.tenant(store.TenantActive, false)
	sa := e.user(host, "sa-del@x.test", store.RoleSuperAdmin)
	sess := e.sessionFor(host, sa, store.RoleSuperAdmin).cookies
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-del@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, c := e.famPlayer(tn, "anna-del@fam.test")
	anna := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Del"}, c), "person")
	e.do("POST", "/api/family/persons", map[string]any{"givenName": "Mia", "surname": "Del",
		"relation": map[string]any{"kind": "mother", "otherId": anna}}, c)
	path := "/api/admin/tenants/" + tn.ID.String()

	if r := e.do("DELETE", path+"?tenant="+tn.ID.String(), map[string]any{"confirm": tn.Slug}, cadm); r.code != 403 {
		t.Errorf("tenant admin must not delete: %d", r.code)
	}
	if r := e.do("DELETE", path, map[string]any{"confirm": "nope"}, sess...); r.code != 400 || r.body["error"] != "confirm_mismatch" {
		t.Errorf("wrong confirmation: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/admin/tenants/"+host.ID.String(), map[string]any{"confirm": host.Slug}, sess...); r.code != 409 || r.body["error"] != "own_tenant" {
		t.Errorf("own tenant: %d %v", r.code, r.body)
	}
	r := e.do("DELETE", path, map[string]any{"confirm": " " + tn.Slug + " "}, sess...)
	if r.code != 200 || r.body["users"] != float64(2) {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	for _, q := range []string{`SELECT count(*) FROM tenants WHERE id=$1`, `SELECT count(*) FROM users WHERE tenant_id=$1`,
		`SELECT count(*) FROM family_persons WHERE tenant_id=$1`, `SELECT count(*) FROM family_anchors WHERE tenant_id=$1`} {
		if n := e.count(q, tn.ID); n != 0 {
			t.Errorf("%s: %d left", q, n)
		}
	}
	if r := e.do("GET", "/api/me", nil, c); r.code != 401 {
		t.Errorf("session of a deleted tenant's user must be gone: %d", r.code)
	}
	if r := e.do("DELETE", "/api/admin/tenants/"+uuid.NewString(), map[string]any{"confirm": "x"}, sess...); r.code != 404 {
		t.Errorf("unknown tenant: %d", r.code)
	}
}
