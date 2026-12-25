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

// ModelDefinition declares a concrete Gemini model inside gemini.yaml alongside optional
// per-model overrides (such as capping thinking levels or overriding temperature).
type ModelDefinition struct {
	WireName           string            `yaml:"wire_name"`
	Description        string            `yaml:"description,omitempty"`
	DefaultTemperature *float32          `yaml:"default_temperature,omitempty"`
	IncludeThoughts    *bool             `yaml:"include_thoughts,omitempty"`
	ThinkingLevels     map[string]string `yaml:"thinking_levels,omitempty"`
}

// Config holds the YAML-loaded provider settings from gemini.yaml, keeping SDK-specific
// wire model names, ThinkingLevel wire strings, retry policy, and transport defaults
// decoupled from Go domain code and models.yaml.
type Config struct {
	Version                      int                        `yaml:"version"`
	Type                         string                     `yaml:"type"`
	Driver                       string                     `yaml:"driver"`
	Name                         string                     `yaml:"name"`
	DefaultTemperature           *float32                   `yaml:"default_temperature,omitempty"`
	IncludeThoughts              bool                       `yaml:"include_thoughts,omitempty"`
	ResponseHeaderTimeoutSeconds int                        `yaml:"response_header_timeout_seconds,omitempty"`
	MaxRetries                   *int                       `yaml:"max_retries,omitempty"`
	InitialBackoffMs             int                        `yaml:"initial_backoff_ms,omitempty"`
	ThinkingLevels               map[string]string          `yaml:"thinking_levels"`
	Models                       map[string]ModelDefinition `yaml:"models"`
}

func (c Config) lookupModelDefinition(modelName string) (ModelDefinition, bool) {
	trimmed := strings.TrimSpace(modelName)
	if trimmed == "" || len(c.Models) == 0 {
		return ModelDefinition{}, false
	}
	if direct, ok := c.Models[trimmed]; ok {
		return direct, true
	}
	for _, def := range c.Models {
		if strings.EqualFold(strings.TrimSpace(def.WireName), trimmed) {
			return def, true
		}
	}
	return ModelDefinition{}, false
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
	if def, ok := c.lookupModelDefinition(modelName); ok && def.ThinkingLevels != nil {
		if wire, hasWire := def.ThinkingLevels[key]; hasWire {
			return strings.TrimSpace(wire)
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
	if def, ok := c.lookupModelDefinition(modelName); ok && def.DefaultTemperature != nil {
		return *def.DefaultTemperature
	}
	if c.DefaultTemperature != nil {
		return *c.DefaultTemperature
	}
	return 0.2
}

// EffectiveIncludeThoughts resolves whether thought parts should be requested for modelName.
func (c Config) EffectiveIncludeThoughts(modelName string) bool {
	if def, ok := c.lookupModelDefinition(modelName); ok && def.IncludeThoughts != nil {
		return *def.IncludeThoughts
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