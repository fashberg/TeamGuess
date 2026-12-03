package ai

import "testing"

const globalJSON = `{"enabled":true,"provider":"openai","model":"gpt-5","apiKeyEnc":"GLOBALKEY","strictness":"high","imagePolicy":"reject","extraInstructions":"global extra","dailyLimit":30}`

func TestResolveGlobalOnly(t *testing.T) {
	s := Resolve([]byte(globalJSON), nil)
	if !s.Enabled || s.Provider != "openai" || s.APIKeyEnc != "GLOBALKEY" || s.Strictness != "high" || s.DailyLimit != 30 || s.Override {
		t.Fatalf("global settings expected: %+v", s)
	}
}

func TestResolvePolicyWithoutOverride(t *testing.T) {
	s := Resolve([]byte(globalJSON), []byte(`{"version":2,"enabled":true,"provider":"anthropic","apiKeyEnc":"TENANTKEY",
		"strictness":"low","hints":"ACME groß","dailyLimit":5}`))
	if s.Provider != "openai" || s.APIKeyEnc != "GLOBALKEY" || s.Override {
		t.Fatalf("without override the global provider must be used: %+v", s)
	}
	if s.Strictness != "low" || s.Hints != "ACME groß" || s.DailyLimit != 5 {
		t.Fatalf("tenant policy must apply: %+v", s)
	}
	if s.ImagePolicy != "reject" || s.ExtraInstructions != "global extra" {
		t.Fatalf("empty tenant policy fields must fall back to global: %+v", s)
	}
}

func TestResolveOverride(t *testing.T) {
	s := Resolve([]byte(globalJSON), []byte(`{"version":2,"override":true,"enabled":true,"provider":"anthropic","model":"claude-opus-5-5","apiKeyEnc":"TENANTKEY"}`))
	if !s.Override || s.Provider != "anthropic" || s.APIKeyEnc != "TENANTKEY" || s.Model != "claude-opus-5-5" {
		t.Fatalf("tenant provider expected: %+v", s)
	}
	if s.Strictness != "high" || s.DailyLimit != 30 {
		t.Fatalf("policy falls back to global: %+v", s)
	}
}

func TestResolveEnabled(t *testing.T) {
	disabledGlobal := []byte(`{"enabled":false,"provider":"openai"}`)
	cases := []struct {
		name           string
		global, tenant string
		want           bool
	}{
		{"tenant switches off", globalJSON, `{"version":2,"enabled":false}`, false},
		{"tenant cannot enable without global", string(disabledGlobal), `{"version":2,"enabled":true}`, false},
		{"own provider decides", string(disabledGlobal), `{"version":2,"override":true,"enabled":true,"provider":"fake"}`, true},
		{"own provider off", globalJSON, `{"version":2,"override":true,"enabled":false,"provider":"fake"}`, false},
		// legacy settings without version and without override: form defaults (enabled=false) must not disable anything
		{"legacy non-override ignored", globalJSON, `{"enabled":false,"override":false,"strictness":"medium","imagePolicy":"review"}`, true},
		{"legacy override kept", globalJSON, `{"enabled":false,"override":true,"provider":"fake"}`, false},
		{"empty tenant", globalJSON, `{}`, true},
	}
	for _, c := range cases {
		if got := Resolve([]byte(c.global), []byte(c.tenant)).Enabled; got != c.want {
			t.Errorf("%s: enabled=%v want %v", c.name, got, c.want)
		}
	}
	if s := Resolve([]byte(globalJSON), []byte(`{"enabled":false,"strictness":"medium","imagePolicy":"review"}`)); s.Strictness != "high" || s.ImagePolicy != "reject" {
		t.Fatalf("legacy non-override policy must be ignored: %+v", s)
	}
}

func TestTenantLayerDefaults(t *testing.T) {
	if l := TenantLayer(nil); !l.Enabled || l.Version != TenantSettingsVersion || l.Strictness != "" {
		t.Fatalf("new tenant layer: %+v", l)
	}
}

// TestFastModel: the fast model applies only via Fast(), follows the provider layer and falls back to Model.
func TestFastModel(t *testing.T) {
	s := Resolve([]byte(`{"enabled":true,"provider":"anthropic","model":"claude-opus-5-5","fastModel":"claude-haiku-5-5"}`), nil)
	if s.Model != "claude-opus-5-5" || s.Fast().Model != "claude-haiku-5-5" {
		t.Fatalf("global fast model: %+v", s)
	}
	// tenant with its own provider but no fast model → its own model everywhere
	s = Resolve([]byte(`{"enabled":true,"provider":"anthropic","model":"claude-opus-5-5","fastModel":"claude-haiku-5-5"}`),
		[]byte(`{"version":2,"override":true,"enabled":true,"provider":"openai","model":"gpt-5"}`))
	if s.Fast().Model != "gpt-5" {
		t.Fatalf("override without fast model: %+v", s.Fast())
	}
}
