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
	Type   string `yaml:"type"` // "thinkstate", "flow", or "core"
	Driver string `yaml:"driver,omitempty"`
}

// ModelsConfig maps semantic intentions (e.g., "simple_chat", "architect", "code_generation")
// in YAML templates to concrete model identifiers.
type ModelsConfig struct {
	Version    int               `yaml:"version"`
	Type       string            `yaml:"type"`
	Name       string            `yaml:"name"`
	Intentions map[string]string `yaml:"intentions"`
}

// Resolve translates an intention name into its configured model ID, falling back
// to the raw string if no intention mapping exists.
func (c ModelsConfig) Resolve(intentionOrModel string) string {
	key := strings.TrimSpace(intentionOrModel)
	if key == "" {
		return ""
	}
	if c.Intentions != nil {
		if mapped, ok := c.Intentions[key]; ok && strings.TrimSpace(mapped) != "" {
			return strings.TrimSpace(mapped)
		}
	}
	return key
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

type ParsedConfig struct {
	ThinkStates map[string]thinkstate.Config
	Flows       map[string]yaml.Node
	Core        map[string]yaml.Node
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
			}
			result.Core[id] = node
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
