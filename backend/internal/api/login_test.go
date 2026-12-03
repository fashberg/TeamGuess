package api

import (
	"testing"

	"github.com/teamguess/backend/internal/store"
)

func TestLoginBlocked(t *testing.T) {
	cases := []struct {
		status, role string
		want         bool
	}{
		{store.TenantActive, store.RoleEmployee, false},
		{store.TenantInvite, store.RoleEmployee, false},
		{store.TenantInactive, store.RoleEmployee, true},
		{store.TenantInactive, store.RolePlayer, true},
		{store.TenantInactive, store.RoleTenantAdmin, true},
		{store.TenantInactive, store.RoleSuperAdmin, false},
	}
	for _, c := range cases {
		if got := loginBlocked(store.Tenant{Status: c.status}, c.role); got != c.want {
			t.Errorf("loginBlocked(%s, %s) = %v, want %v", c.status, c.role, got, c.want)
		}
	}
}
