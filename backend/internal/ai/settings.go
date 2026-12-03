package ai

import "encoding/json"

// TenantSettingsVersion marks tenant settings in the two-layer model.
const TenantSettingsVersion = 2

// TenantLayer reads the stored tenant settings. Legacy settings (without version) were ignored entirely
// without override and contained form defaults (e.g. enabled=false) → their policy fields
// count as unset (inherit global). With override everything stays as stored.
func TenantLayer(raw json.RawMessage) Settings {
	t := Settings{Enabled: true, Version: TenantSettingsVersion}
	if len(raw) == 0 {
		return t
	}
	var st Settings
	if json.Unmarshal(raw, &st) != nil {
		return t
	}
	if st.Version < TenantSettingsVersion {
		if !st.Override {
			st.Enabled, st.Strictness, st.ImagePolicy, st.ExtraInstructions, st.Hints, st.DailyLimit = true, "", "", "", "", 0
		}
		st.Version = TenantSettingsVersion
	}
	return st
}

// Resolve returns a tenant's effective settings:
//   - provider layer (provider, model, fastModel, endpoint, API key, azureApiVersion, vision, effort): from the
//     tenant with override, otherwise global.
//   - policy (strictness, imagePolicy, extraInstructions, hints, dailyLimit): tenant value, empty = global.
//   - enabled: without override only if both global AND tenant are enabled (tenant can only disable);
//     with its own provider the tenant decides.
func Resolve(global, tenant json.RawMessage) Settings {
	s := DefaultSettings()
	if len(global) > 0 {
		_ = json.Unmarshal(global, &s)
	}
	s.Override, s.Version = false, 0
	if len(tenant) == 0 {
		return withDefaults(s)
	}
	t := TenantLayer(tenant)
	if t.Override {
		s.Provider, s.Model, s.FastModel, s.Endpoint, s.APIKeyEnc, s.AzureAPIVersion = t.Provider, t.Model, t.FastModel, t.Endpoint, t.APIKeyEnc, t.AzureAPIVersion
		s.Vision, s.VisionTested, s.Effort = t.Vision, t.VisionTested, t.Effort
		s.Enabled, s.Override = t.Enabled, true
	} else {
		s.Enabled = s.Enabled && t.Enabled
	}
	if t.Strictness != "" {
		s.Strictness = t.Strictness
	}
	if t.ImagePolicy != "" {
		s.ImagePolicy = t.ImagePolicy
	}
	if t.ExtraInstructions != "" {
		s.ExtraInstructions = t.ExtraInstructions
	}
	if t.Hints != "" {
		s.Hints = t.Hints
	}
	if t.DailyLimit > 0 {
		s.DailyLimit = t.DailyLimit
	}
	return withDefaults(s)
}

func withDefaults(s Settings) Settings {
	d := DefaultSettings()
	if s.Provider == "" {
		s.Provider = d.Provider
	}
	if s.Vision == "" {
		s.Vision = d.Vision
	}
	if s.ImagePolicy == "" {
		s.ImagePolicy = d.ImagePolicy
	}
	if s.Strictness == "" {
		s.Strictness = d.Strictness
	}
	return s
}

// View is the API representation (without API key).
type View struct {
	Settings
	HasAPIKey       bool   `json:"hasApiKey"`
	VisionSupported bool   `json:"visionSupported"`
	VisionSource    string `json:"visionSource"` // manual | tested | known | unknown
}

func (s Settings) View() View {
	v := View{Settings: s, HasAPIKey: s.APIKeyEnc != ""}
	v.APIKeyEnc = ""
	v.VisionSupported, v.VisionSource = s.VisionSupport()
	return v
}
