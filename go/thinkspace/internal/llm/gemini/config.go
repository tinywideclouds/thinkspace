package gemini

import (
	"net/http"
	"strings"
	"time"
)

const (
	DefaultResponseHeaderTimeout = 45 * time.Second
	DefaultMaxRetries            = 2
	DefaultInitialBackoff        = 800 * time.Millisecond
)

// ModelOverride allows per-model overrides inside gemini.yaml (e.g., capping thinking levels
// or overriding temperature on a specific Gemini model variant).
type ModelOverride struct {
	DefaultTemperature *float32          `yaml:"default_temperature,omitempty"`
	IncludeThoughts    *bool             `yaml:"include_thoughts,omitempty"`
	ThinkingLevels     map[string]string `yaml:"thinking_levels,omitempty"`
}

// Config holds the YAML-loaded provider settings from gemini.yaml, keeping SDK-specific
// ThinkingLevel wire strings, retry policy, and transport defaults decoupled from Go domain code.
type Config struct {
	Version                      int                      `yaml:"version"`
	Type                         string                   `yaml:"type"`
	Driver                       string                   `yaml:"driver"`
	Name                         string                   `yaml:"name"`
	DefaultTemperature           *float32                 `yaml:"default_temperature,omitempty"`
	IncludeThoughts              bool                     `yaml:"include_thoughts,omitempty"`
	ResponseHeaderTimeoutSeconds int                      `yaml:"response_header_timeout_seconds,omitempty"`
	MaxRetries                   *int                     `yaml:"max_retries,omitempty"`
	InitialBackoffMs             int                      `yaml:"initial_backoff_ms,omitempty"`
	ThinkingLevels               map[string]string        `yaml:"thinking_levels"`
	ModelOverrides               map[string]ModelOverride `yaml:"model_overrides,omitempty"`
}

// EffectiveResponseHeaderTimeout returns the configured header timeout, defaulting to 45s.
func (c Config) EffectiveResponseHeaderTimeout() time.Duration {
	if c.ResponseHeaderTimeoutSeconds > 0 {
		return time.Duration(c.ResponseHeaderTimeoutSeconds) * time.Second
	}
	return DefaultResponseHeaderTimeout
}

// EffectiveMaxRetries returns the configured pre-chunk transient retry count, defaulting to 2.
func (c Config) EffectiveMaxRetries() int {
	if c.MaxRetries != nil {
		if *c.MaxRetries < 0 {
			return 0
		}
		return *c.MaxRetries
	}
	return DefaultMaxRetries
}

// EffectiveInitialBackoff returns the base retry delay before exponential doubling, defaulting to 800ms.
func (c Config) EffectiveInitialBackoff() time.Duration {
	if c.InitialBackoffMs > 0 {
		return time.Duration(c.InitialBackoffMs) * time.Millisecond
	}
	return DefaultInitialBackoff
}

// ResolveThinkingLevel translates a semantic thinking key (e.g., "low", "medium", "high", "max")
// into the provider wire value defined in gemini.yaml for modelName.
func (c Config) ResolveThinkingLevel(modelName string, semanticThinking string) string {
	key := strings.ToLower(strings.TrimSpace(semanticThinking))
	if key == "" {
		return ""
	}
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.ThinkingLevels != nil {
			if wire, hasWire := ov.ThinkingLevels[key]; hasWire {
				return strings.TrimSpace(wire)
			}
		}
	}
	if c.ThinkingLevels != nil {
		if wire, ok := c.ThinkingLevels[key]; ok {
			return strings.TrimSpace(wire)
		}
	}
	return ""
}

// EffectiveTemperature resolves the temperature for modelName, falling back to 0.2 when unset.
func (c Config) EffectiveTemperature(modelName string) float32 {
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.DefaultTemperature != nil {
			return *ov.DefaultTemperature
		}
	}
	if c.DefaultTemperature != nil {
		return *c.DefaultTemperature
	}
	return 0.2
}

// EffectiveIncludeThoughts resolves whether thought parts should be requested for modelName.
func (c Config) EffectiveIncludeThoughts(modelName string) bool {
	trimmedModel := strings.TrimSpace(modelName)
	if trimmedModel != "" && c.ModelOverrides != nil {
		if ov, ok := c.ModelOverrides[trimmedModel]; ok && ov.IncludeThoughts != nil {
			return *ov.IncludeThoughts
		}
	}
	return c.IncludeThoughts
}

// NewHTTPClient builds an *http.Client with a bounded ResponseHeaderTimeout so stalled
// upstream connections fail fast, while keeping overall Client.Timeout at 0 for long SSE streams.
func NewHTTPClient(responseHeaderTimeout time.Duration) *http.Client {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = DefaultResponseHeaderTimeout
	}
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{
		Transport: transport,
	}
}
