// Package ai wraps the AI providers for moderation (text + image) and translation DE↔EN.
// Providers: Anthropic Claude, OpenAI, Azure OpenAI, OpenAI-compatible/local (Ollama, vLLM,
// LM Studio) and a fake provider for development/tests.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Settings are stored globally (platform_settings "ai") and optionally per tenant.
// Tenant settings have two layers (see Resolve): the question AI policy (enabled, strictness,
// imagePolicy, extraInstructions, hints, dailyLimit) always applies, the provider (provider … effort) only with override.
type Settings struct {
	Enabled           bool   `json:"enabled"`
	Provider          string `json:"provider"`            // anthropic | openai | azure | local | fake
	Model             string `json:"model"`               // Azure: deployment name
	FastModel         string `json:"fastModel,omitempty"` // optional smaller model for latency-sensitive simple tasks (translation preview); "" = Model
	Endpoint          string `json:"endpoint"`            // Azure resource URL or base URL (local)
	APIKeyEnc         string `json:"apiKeyEnc,omitempty"`
	AzureAPIVersion   string `json:"azureApiVersion,omitempty"`
	Vision            string `json:"vision"` // auto | yes | no
	VisionTested      *bool  `json:"visionTested,omitempty"`
	ImagePolicy       string `json:"imagePolicy"` // review | reject (when no image check is possible)
	Strictness        string `json:"strictness"`  // low | medium | high
	Effort            string `json:"effort,omitempty"`
	ExtraInstructions string `json:"extraInstructions,omitempty"`
	Hints             string `json:"hints,omitempty"`      // spellings/terms, inserted into every prompt (max. MaxHints characters)
	DailyLimit        int    `json:"dailyLimit,omitempty"` // AI requests per employee per day, 0 = default
	Override          bool   `json:"override,omitempty"`   // tenant only: own provider (+ API key) instead of global
	Version           int    `json:"version,omitempty"`    // tenant only: 2 = two-layer model (legacy see TenantLayer)
}

// Fast: settings for simple, latency-sensitive tasks (live translation preview) – the fast model if set, otherwise
// unchanged. Moderation of submitted questions, special-question suggestions and document translation keep Model.
func (s Settings) Fast() Settings {
	if m := strings.TrimSpace(s.FastModel); m != "" {
		s.Model = m
	}
	return s
}

func DefaultSettings() Settings {
	return Settings{Enabled: false, Provider: "anthropic", Model: "claude-opus-5-5", Vision: "auto",
		ImagePolicy: "review", Strictness: "medium", Effort: "low"}
}

// VisionSupport answers "image check supported?" and where that statement comes from.
func (s Settings) VisionSupport() (supported bool, source string) {
	switch s.Vision {
	case "yes":
		return true, "manual"
	case "no":
		return false, "manual"
	}
	if s.VisionTested != nil {
		return *s.VisionTested, "tested"
	}
	m := strings.ToLower(s.Model)
	switch s.Provider {
	case "fake":
		return true, "known"
	case "anthropic":
		return strings.HasPrefix(m, "claude-"), "known"
	case "openai":
		for _, p := range []string{"gpt-4o", "gpt-4.1", "gpt-5", "o3", "o4", "gpt-4-turbo"} {
			if strings.HasPrefix(m, p) {
				return true, "known"
			}
		}
		return false, "unknown"
	case "local", "azure":
		for _, p := range []string{"llava", "vision", "-vl", "vl:", "gemma3", "minicpm-v", "moondream", "pixtral",
			"llama4", "gpt-4o", "gpt-4.1", "gpt-5", "mistral-small3"} {
			if strings.Contains(m, p) {
				return true, "known"
			}
		}
	}
	return false, "unknown"
}

type Image struct {
	MediaType string
	Data      []byte
}

type Request struct {
	System     string
	Prompt     string
	Images     []Image
	Schema     map[string]any
	SchemaName string
	MaxTokens  int
}

// Response contains the (JSON) text and whether the model refused the request.
type Response struct {
	Text    string
	Refused bool
}

type Provider interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

var ErrNotConfigured = errors.New("KI-Provider nicht konfiguriert")

// NewProvider creates the matching client. apiKey is already decrypted.
func NewProvider(s Settings, apiKey string) (Provider, error) {
	switch s.Provider {
	case "anthropic":
		if apiKey == "" {
			return nil, fmt.Errorf("%w: API-Key fehlt", ErrNotConfigured)
		}
		return newAnthropic(s, apiKey), nil
	case "openai":
		if apiKey == "" {
			return nil, fmt.Errorf("%w: API-Key fehlt", ErrNotConfigured)
		}
		base := s.Endpoint
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		return &openAICompat{base: base, key: apiKey, model: s.Model, strictSchema: true}, nil
	case "azure":
		if s.Endpoint == "" || apiKey == "" {
			return nil, fmt.Errorf("%w: Endpoint/API-Key fehlt", ErrNotConfigured)
		}
		ver := s.AzureAPIVersion
		if ver == "" {
			ver = "2024-10-21"
		}
		return &openAICompat{base: strings.TrimRight(s.Endpoint, "/") + "/openai/deployments/" + s.Model,
			key: apiKey, model: s.Model, azure: true, apiVersion: ver, strictSchema: true}, nil
	case "local":
		base := s.Endpoint
		if base == "" {
			base = "http://localhost:11434/v1" // Ollama
		}
		return &openAICompat{base: base, key: apiKey, model: s.Model}, nil
	case "fake":
		return fakeProvider{}, nil
	}
	return nil, fmt.Errorf("%w: unbekannter Provider %q", ErrNotConfigured, s.Provider)
}

// extractJSON extracts the first JSON object from a response (local models like to wrap it in text).
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func decodeJSON(text string, v any) error {
	if err := json.Unmarshal([]byte(extractJSON(text)), v); err != nil {
		return fmt.Errorf("KI-Antwort ist kein gültiges JSON: %w", err)
	}
	return nil
}
