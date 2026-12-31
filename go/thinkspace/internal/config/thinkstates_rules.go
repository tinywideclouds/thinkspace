package config

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// ThinkStatesPersonaData holds the structured template variables available to
// ThinkState role `system_prompt` templates and `thinkstates.yaml` rule templates.
type ThinkStatesPersonaData struct {
	ActiveThinkState     string
	SourceRoot           string
	AvailableThinkStates string
}

// ThinkStatesRulesConfig defines the typed schema for `thinkstates.yaml` (`type: "core"`),
// keeping global cross-ThinkState system, workbench-root, and citation rules editable in YAML.
type ThinkStatesRulesConfig struct {
	Version               int    `yaml:"version"`
	Type                  string `yaml:"type"`
	Name                  string `yaml:"name"`
	NoThinkStatesFallback string `yaml:"no_thinkstates_fallback,omitempty"`
	GlobalSystemRule      string `yaml:"global_system_rule"`
	WorkbenchRootRule     string `yaml:"workbench_root_rule"`
	TaxonomyRule          string `yaml:"taxonomy_rule"`
	CitationRule          string `yaml:"citation_rule,omitempty"`
}

func (c ThinkStatesRulesConfig) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("thinkstates core config is missing required field 'name'")
	}

	requiredTemplates := []struct {
		field string
		value string
	}{
		{field: "global_system_rule", value: c.GlobalSystemRule},
		{field: "workbench_root_rule", value: c.WorkbenchRootRule},
		{field: "taxonomy_rule", value: c.TaxonomyRule},
	}

	for _, item := range requiredTemplates {
		if strings.TrimSpace(item.value) == "" {
			return fmt.Errorf("thinkstates core config is missing required rule '%s'", item.field)
		}
		if _, err := template.New(item.field).Option("missingkey=error").Parse(item.value); err != nil {
			return fmt.Errorf("thinkstates core config has invalid template in '%s': %w", item.field, err)
		}
	}

	if trimmedCit := strings.TrimSpace(c.CitationRule); trimmedCit != "" {
		if _, err := template.New("citation_rule").Option("missingkey=error").Parse(trimmedCit); err != nil {
			return fmt.Errorf("thinkstates core config has invalid template in 'citation_rule': %w", err)
		}
	}
	return nil
}

func executeRuleTemplate(name string, rawTemplate string, data ThinkStatesPersonaData) (string, error) {
	trimmed := strings.TrimSpace(rawTemplate)
	if trimmed == "" {
		return "", nil
	}
	tmpl, err := template.New(name).Option("missingkey=error").Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("parsing %s template: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("executing %s template: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// RenderFooter compiles the default rule blocks ([GLOBAL SYSTEM RULE], [WORKBENCH ROOT], [TAXONOMY RULE]).
func (c ThinkStatesRulesConfig) RenderFooter(data ThinkStatesPersonaData) (string, error) {
	return c.RenderFooterWithTaxonomyOverride(data, "")
}

// RenderFooterWithTaxonomyOverride compiles the global rule blocks, substituting taxonomyRuleOverride
// (resolved from `graph.yaml` `tagging.profiles`) when non-empty.
func (c ThinkStatesRulesConfig) RenderFooterWithTaxonomyOverride(
	data ThinkStatesPersonaData,
	taxonomyRuleOverride string,
) (string, error) {
	taxTmpl := strings.TrimSpace(taxonomyRuleOverride)
	if taxTmpl == "" {
		taxTmpl = c.TaxonomyRule
	}

	blocks := []struct {
		name string
		tmpl string
	}{
		{name: "global_system_rule", tmpl: c.GlobalSystemRule},
		{name: "workbench_root_rule", tmpl: c.WorkbenchRootRule},
		{name: "taxonomy_rule", tmpl: taxTmpl},
	}

	var rendered []string
	for _, b := range blocks {
		out, err := executeRuleTemplate(b.name, b.tmpl, data)
		if err != nil {
			return "", err
		}
		if out != "" {
			rendered = append(rendered, out)
		}
	}
	return strings.Join(rendered, "\n"), nil
}

// RenderCitationRule compiles the optional virtual-attribution citation rule from thinkstates.yaml.
func (c ThinkStatesRulesConfig) RenderCitationRule(data ThinkStatesPersonaData) (string, error) {
	return executeRuleTemplate("citation_rule", c.CitationRule, data)
}

// ThinkStatesRules decodes the active `thinkstates` core config from r, returning (cfg, true, nil)
// when present in the registry, (zero, false, nil) when unconfigured, or a validation error.
func (r *Registry) ThinkStatesRules() (ThinkStatesRulesConfig, bool, error) {
	if r == nil {
		return ThinkStatesRulesConfig{}, false, nil
	}
	r.mu.RLock()
	node, exists := r.core["thinkstates"]
	r.mu.RUnlock()
	if !exists {
		return ThinkStatesRulesConfig{}, false, nil
	}

	var cfg ThinkStatesRulesConfig
	if err := node.Decode(&cfg); err != nil {
		return ThinkStatesRulesConfig{}, true, fmt.Errorf("decoding thinkstates core config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return ThinkStatesRulesConfig{}, true, err
	}
	return cfg, true, nil
}