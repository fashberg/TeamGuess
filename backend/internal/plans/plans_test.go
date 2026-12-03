package plans

import (
	"testing"

	"github.com/teamguess/backend/internal/store"
)

func TestPlanDefinitions(t *testing.T) {
	want := map[string][5]int{ // players, moderators, admins, objects, ai (-1 = unlimited)
		Free: {5, 0, 1, 50, 50}, Basic: {50, 1, 1, 500, 250}, Pro: {500, 10, 3, 5000, 2000}, Unlimited: {-1, -1, -1, -1, 10000},
	}
	v := func(p *int) int {
		if p == nil {
			return -1
		}
		return *p
	}
	for id, w := range want {
		l := Get(id).Limits
		got := [5]int{v(l.Players), v(l.Moderators), v(l.Admins), v(l.Objects), l.AIMonthly}
		if got != w {
			t.Errorf("%s: %v, want %v", id, got, w)
		}
	}
	if v(Get(Free).Limits.QuestionsPerDay) != 50 || v(Get(Basic).Limits.QuestionsPerDay) != 250 ||
		Get(Pro).Limits.QuestionsPerDay != nil || Get(Unlimited).Limits.QuestionsPerDay != nil {
		t.Error("questions per day")
	}
	if Get(Free).Limits.SSO || Get(Basic).Limits.SSO || !Get(Pro).Limits.SSO || !Get(Unlimited).Limits.SSO {
		t.Error("sso")
	}
	if Get("").ID != Unlimited || Get("bogus").ID != Unlimited || Valid("") || Valid("bogus") || !Valid(Pro) {
		t.Error("unknown plans must behave like the column default (unlimited) and be invalid as input")
	}
	if Default != Free {
		t.Error("new tenants default to free")
	}
}

func TestEffectiveAIOverride(t *testing.T) {
	o := 7
	if l := Effective(store.Tenant{Plan: Free, AIMonthlyOverride: &o}); l.AIMonthly != 7 {
		t.Errorf("override: %d", l.AIMonthly)
	}
	if l := Effective(store.Tenant{Plan: Basic}); l.AIMonthly != 250 {
		t.Errorf("default: %d", l.AIMonthly)
	}
	zero := 0
	if l := Effective(store.Tenant{Plan: Pro, AIMonthlyOverride: &zero}); l.AIMonthly != 0 {
		t.Error("override 0 = AI off for the tenant")
	}
}

func TestSeats(t *testing.T) {
	cases := []struct {
		u    store.User
		want seats
	}{
		{store.User{Role: store.RoleEmployee, AccountEnabled: true}, seats{}},
		{store.User{Role: store.RolePlayer, AccountEnabled: true}, seats{player: true}},
		{store.User{Role: store.RoleModerator, AccountEnabled: true}, seats{player: true, moderator: true}},
		{store.User{Role: store.RoleTenantAdmin, AccountEnabled: true}, seats{player: true, admin: true}},
		{store.User{Role: store.RoleTenantAdmin, AccountEnabled: true, UserOptOut: true}, seats{admin: true}},
		{store.User{Role: store.RolePlayer, AccountEnabled: false}, seats{}},
		{store.User{Role: store.RolePlayer, AccountEnabled: true, Guest: true}, seats{}},
		{store.User{Role: store.RoleSuperAdmin, AccountEnabled: true}, seats{}},
	}
	for _, c := range cases {
		if got := seatsOf(c.u); got != c.want {
			t.Errorf("%+v: %+v, want %+v", c.u.Role, got, c.want)
		}
	}
}

func TestObjectBudget(t *testing.T) {
	b := &ObjectBudget{left: 2}
	if !b.Take() || !b.Take() || b.Take() || b.Take() || b.Skipped != 2 || b.Remaining() != 0 {
		t.Errorf("budget: %+v", b)
	}
	u := &ObjectBudget{unlimited: true}
	for i := 0; i < 1000; i++ {
		if !u.Take() {
			t.Fatal("unlimited never blocks")
		}
	}
	if u.Remaining() != -1 {
		t.Error("unlimited remaining")
	}
}
