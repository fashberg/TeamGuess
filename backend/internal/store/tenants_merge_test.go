package store

import (
	"encoding/json"
	"testing"

	"github.com/teamguess/backend/internal/directory"
)

// The tenant form sends only part of the settings – import rules must not get lost.
func TestTenantSettingsMerge(t *testing.T) {
	cur := TenantSettings{ImportRules: &directory.Rules{}, AllowSelfSignup: true, Skin: "default", Timezone: "Europe/Berlin"}
	var in TenantInput
	if err := json.Unmarshal([]byte(`{"name":"Acme","settings":{"skin":"glass","timezone":"Europe/Zurich"}}`), &in); err != nil {
		t.Fatal(err)
	}
	got, err := in.MergeSettings(cur)
	if err != nil {
		t.Fatal(err)
	}
	if got.ImportRules == nil || !got.AllowSelfSignup || got.Skin != "glass" || got.Timezone != "Europe/Zurich" {
		t.Fatalf("merge lost fields: %+v", got)
	}
	if in.Settings.Skin != "glass" || in.Name != "Acme" {
		t.Fatalf("decode: %+v", in)
	}
}

func TestCreditsNeeded(t *testing.T) {
	for earned, want := range map[int]int{0: 10, 1: 15, 2: 20, 4: 30, 8: 50, 20: 50, -1: 10} {
		if got := CreditsNeeded(earned); got != want {
			t.Errorf("earned %d: got %d want %d", earned, got, want)
		}
	}
}
