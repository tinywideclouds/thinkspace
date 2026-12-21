package config

import (
	"fmt"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type ConfigHeader struct {
	Type   string `yaml:"type"` // "thinkstate", "flow", "core", or "provider"
	Driver string `yaml:"driver,omitempty"`
}

// FallbackModelSpec configures an optional secondary model when the primary model fails pre-chunk (e.g. 503).
type FallbackModelSpec struct {
	Family   string `yaml:"family,omitempty"`
	Name     string `yaml:"name"`
	Thinking string `yaml:"thinking,omitempty"`
}

// IntentionSpec binds a semantic intention (such as "simple_chat", "architect", or "wave_review")
// to a concrete model family, model name, semantic thinking level, and optional fallback model.
type IntentionSpec struct {
	Family   string             `yaml:"family"`
	Name     string             `yaml:"name"`
	Thinking string             `yaml:"thinking,omitempty"`
	Fallback *FallbackModelSpec `yaml:"fallback,omitempty"`
}

// ModelsConfig maps semantic intentions in YAML templates to structured IntentionSpecs.
type ModelsConfig struct {
	Version    int                      `yaml:"version"`
	Type       string                   `yaml:"type"`
	Name       string                   `yaml:"name"`
	Intentions map[string]IntentionSpec `yaml:"intentions"`
}

// Validate ensures every configured intention declares both a model family and model name.
func (c ModelsConfig) Validate() error {
	for key, spec := range c.Intentions {
		if strings.TrimSpace(spec.Family) == "" || strings.TrimSpace(spec.Name) == "" {
			return fmt.Errorf("models config intention %q requires non-empty 'family' and 'name'", key)
		}
		if spec.Fallback != nil && strings.TrimSpace(spec.Fallback.Name) == "" {
			return fmt.Errorf("models config intention %q fallback requires non-empty 'name'", key)
		}
	}
	return nil
}

// ResolveSpec resolves a role's configured intention (or explicit model name) against ModelsConfig,
// preserving any role-level family, thinking, or fallback overrides.
func (c ModelsConfig) ResolveSpec(intention, explicitModel, explicitFamily, explicitThinking string) thinkstate.ModelSpec {
	lookupKey := strings.TrimSpace(intention)
	if lookupKey == "" {
		lookupKey = strings.TrimSpace(explicitModel)
	}
	if lookupKey == "" {
		return thinkstate.ModelSpec{}
	}

	if c.Intentions != nil {
		if mapped, ok := c.Intentions[lookupKey]; ok && strings.TrimSpace(mapped.Name) != "" {
			family := strings.TrimSpace(mapped.Family)
			if strings.TrimSpace(explicitFamily) != "" {
				family = strings.TrimSpace(explicitFamily)
			}
			thinking := strings.TrimSpace(mapped.Thinking)
			if strings.TrimSpace(explicitThinking) != "" {
				thinking = strings.TrimSpace(explicitThinking)
			}
			name := strings.TrimSpace(mapped.Name)
			if strings.TrimSpace(intention) != "" && strings.TrimSpace(explicitModel) != "" && strings.TrimSpace(explicitModel) != lookupKey {
				name = strings.TrimSpace(explicitModel)
			}

			var fbFamily, fbName, fbThinking string
			if mapped.Fallback != nil && strings.TrimSpace(mapped.Fallback.Name) != "" {
				fbName = strings.TrimSpace(mapped.Fallback.Name)
				fbFamily = strings.TrimSpace(mapped.Fallback.Family)
				if fbFamily == "" {
					fbFamily = family
				}
				fbThinking = strings.TrimSpace(mapped.Fallback.Thinking)
				if fbThinking == "" {
					fbThinking = thinking
				}
			}

			return thinkstate.ModelSpec{
				Intention:        lookupKey,
				Family:           family,
				Name:             name,
				Thinking:         thinking,
				FallbackFamily:   fbFamily,
				FallbackName:     fbName,
				FallbackThinking: fbThinking,
			}
		}
	}

	family := strings.TrimSpace(explicitFamily)
	if family == "" {
		family = "gemini"
	}
	name := strings.TrimSpace(explicitModel)
	if name == "" {
		name = lookupKey
	}
	return thinkstate.ModelSpec{
		Intention: strings.TrimSpace(intention),
		Family:    family,
		Name:      name,
		Thinking:  strings.TrimSpace(explicitThinking),
	}
}

// ProviderHeader validates the common schema of provider adapter YAML files (such as gemini.yaml).
type ProviderHeader struct {
	Version        int               `yaml:"version"`
	Type           string            `yaml:"type"`
	Driver         string            `yaml:"driver"`
	Name           string            `yaml:"name"`
	ThinkingLevels map[string]string `yaml:"thinking_levels"`
}

func (p ProviderHeader) Validate(id string) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("provider config '%s' is missing required field 'name'", id)
	}
	if len(p.ThinkingLevels) == 0 {
		return fmt.Errorf("provider config '%s' must define non-empty 'thinking_levels'", id)
	}
	return nil
}

// FanOutFlowConfig defines the typed configuration and prompt templates for the parallel fan-out flow.
type FanOutFlowConfig struct {
	Version               int    `yaml:"version"`
	Type                  string `yaml:"type"`
	Driver                string `yaml:"driver,omitempty"`
	Name                  string `yaml:"name"`
	Description           string `yaml:"description"`
	RetryPrompt           string `yaml:"retry_prompt"`
	ReviewPrompt          string `yaml:"review_prompt"`
	RefinePrompt          string `yaml:"refine_prompt"`
	SynthesizePrompt      string `yaml:"synthesize_prompt"`
	SynthesisReviewPrompt string `yaml:"synthesis_review_prompt"`
}

// Validate ensures all required flow prompts are present and parse cleanly as Go templates.
func (c FanOutFlowConfig) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("fanout flow config is missing required field 'name'")
	}

	requiredPrompts := []struct {
		field string
		value string
	}{
		{field: "retry_prompt", value: c.RetryPrompt},
		{field: "review_prompt", value: c.ReviewPrompt},
		{field: "refine_prompt", value: c.RefinePrompt},
		{field: "synthesize_prompt", value: c.SynthesizePrompt},
		{field: "synthesis_review_prompt", value: c.SynthesisReviewPrompt},
	}

	for _, p := range requiredPrompts {
		if strings.TrimSpace(p.value) == "" {
			return fmt.Errorf("fanout flow config is missing required prompt '%s'", p.field)
		}
		if _, err := template.New(p.field).Parse(p.value); err != nil {
			return fmt.Errorf("fanout flow config has invalid template in '%s': %w", p.field, err)
		}
	}

	return nil
}

func validateEpicConfig(id string, cfg flows.EpicConfig) error {
	if strings.TrimSpace(cfg.RetryPrompt) != "" {
		if _, err := template.New("retry_prompt").Parse(cfg.RetryPrompt); err != nil {
			return fmt.Errorf("epic flow '%s' has invalid template in 'retry_prompt': %w", id, err)
		}
	}
	if strings.TrimSpace(cfg.WaveReviewPrompt) != "" {
		if _, err := template.New("wave_review_prompt").Funcs(template.FuncMap{"join": strings.Join}).Parse(cfg.WaveReviewPrompt); err != nil {
			return fmt.Errorf("epic flow '%s' has invalid template in 'wave_review_prompt': %w", id, err)
		}
	}
	return nil
}

type ParsedConfig struct {
	ThinkStates map[string]thinkstate.Config
	Flows       map[string]yaml.Node
	Core        map[string]yaml.Node
	Providers   map[string]yaml.Node
	RawBlocks   map[string]string
}

func extractBlockYAML(rawFile []byte, totalBlocks int, id string, node yaml.Node) string {
	if totalBlocks == 1 {
		return string(rawFile)
	}
	wrapped := map[string]*yaml.Node{id: &node}
	if out, err := yaml.Marshal(wrapped); err == nil {
		return string(out)
	}
	return string(rawFile)
}

func ParseConfigBytes(data []byte) (*ParsedConfig, error) {
	var rawMap map[string]yaml.Node
	if err := yaml.Unmarshal(data, &rawMap); err != nil {
		return nil, fmt.Errorf("invalid YAML structure: %w", err)
	}

	result := &ParsedConfig{
		ThinkStates: make(map[string]thinkstate.Config),
		Flows:       make(map[string]yaml.Node),
		Core:        make(map[string]yaml.Node),
		Providers:   make(map[string]yaml.Node),
		RawBlocks:   make(map[string]string, len(rawMap)),
	}

	totalBlocks := len(rawMap)

	for id, node := range rawMap {
		var header ConfigHeader
		if err := node.Decode(&header); err != nil {
			return nil, fmt.Errorf("invalid config block '%s': %w", id, err)
		}

		switch header.Type {
		case "flow":
			driver := strings.ToLower(strings.TrimSpace(header.Driver))
			if driver == "" {
				driver = strings.ToLower(strings.TrimSpace(id))
			}

			switch driver {
			case "fanout":
				var fanoutCfg FanOutFlowConfig
				if err := node.Decode(&fanoutCfg); err != nil {
					return nil, fmt.Errorf("failed to parse flow '%s': %w", id, err)
				}
				if err := fanoutCfg.Validate(); err != nil {
					return nil, err
				}
			case "pipeline":
				var pipeCfg flows.PipelineConfig
				if err := node.Decode(&pipeCfg); err != nil {
					return nil, fmt.Errorf("failed to parse pipeline flow '%s': %w", id, err)
				}
				if len(pipeCfg.Steps) == 0 {
					return nil, fmt.Errorf("pipeline flow '%s' must define at least one step", id)
				}
				if pipeCfg.SlashCommand != nil && flows.NormalizeSlashToken(pipeCfg.SlashCommand.Slash) == "" {
					return nil, fmt.Errorf("pipeline flow '%s' defines invalid slash_command.slash %q", id, pipeCfg.SlashCommand.Slash)
				}
			case "epic":
				var epicCfg flows.EpicConfig
				if err := node.Decode(&epicCfg); err != nil {
					return nil, fmt.Errorf("failed to parse epic flow '%s': %w", id, err)
				}
				if err := validateEpicConfig(id, epicCfg); err != nil {
					return nil, err
				}
			case "guided_epic":
				var guidedCfg flows.GuidedEpicConfig
				if err := node.Decode(&guidedCfg); err != nil {
					return nil, fmt.Errorf("failed to parse guided_epic flow '%s': %w", id, err)
				}
				if err := guidedCfg.Validate(); err != nil {
					return nil, err
				}
			}
			result.Flows[id] = node
			result.RawBlocks[id] = extractBlockYAML(data, totalBlocks, id, node)

		case "core":
			if id == "models" {
				var modelsCfg ModelsConfig
				if err := node.Decode(&modelsCfg); err != nil {
					return nil, fmt.Errorf("failed to parse core config '%s': %w", id, err)
				}
				if err := modelsCfg.Validate(); err != nil {
					return nil, err
				}
			}
			result.Core[id] = node
			result.RawBlocks[id] = extractBlockYAML(data, totalBlocks, id, node)

		case "provider":
			var provHeader ProviderHeader
			if err := node.Decode(&provHeader); err != nil {
				return nil, fmt.Errorf("failed to parse provider config '%s': %w", id, err)
			}
			if err := provHeader.Validate(id); err != nil {
				return nil, err
			}
			result.Providers[id] = node
			result.RawBlocks[id] = extractBlockYAML(data, totalBlocks, id, node)

		case "thinkstate":
			var cfg thinkstate.Config
			if err := node.Decode(&cfg); err != nil {
				return nil, fmt.Errorf("failed to parse space '%s': %w", id, err)
			}
			cfg.ApplyDefaults()
			result.ThinkStates[id] = cfg
			result.RawBlocks[id] = extractBlockYAML(data, totalBlocks, id, node)

		default:
			return nil, fmt.Errorf("unknown config type '%s' for '%s'", header.Type, id)
		}
	}

	return result, nil
}
