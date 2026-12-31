package config

import (
	"fmt"
	"maps"
	"sort"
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

// ProviderModelSpec declares a concrete model inside a provider YAML (e.g. gemini.yaml `models.helium`).
type ProviderModelSpec struct {
	WireName    string `yaml:"wire_name"`
	Description string `yaml:"description,omitempty"`
}

// ProviderCatalog validates and indexes the common schema of provider adapter YAML files (such as gemini.yaml).
type ProviderCatalog struct {
	Version        int                          `yaml:"version"`
	Type           string                       `yaml:"type"`
	Driver         string                       `yaml:"driver"`
	Name           string                       `yaml:"name"`
	ThinkingLevels map[string]string            `yaml:"thinking_levels"`
	Models         map[string]ProviderModelSpec `yaml:"models"`
}

// ProviderHeader aliases ProviderCatalog for callers decoding provider metadata headers.
type ProviderHeader = ProviderCatalog

func (p ProviderCatalog) Clone() ProviderCatalog {
	out := p
	if p.ThinkingLevels != nil {
		out.ThinkingLevels = maps.Clone(p.ThinkingLevels)
	}
	if p.Models != nil {
		out.Models = maps.Clone(p.Models)
	}
	return out
}

func (p ProviderCatalog) EffectiveFamily(providerID string) string {
	if drv := strings.TrimSpace(p.Driver); drv != "" {
		return drv
	}
	return strings.TrimSpace(providerID)
}

func (p ProviderCatalog) Validate(id string) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("provider config '%s' is missing required field 'name'", id)
	}
	if len(p.ThinkingLevels) == 0 {
		return fmt.Errorf("provider config '%s' must define non-empty 'thinking_levels'", id)
	}
	if len(p.Models) == 0 {
		return fmt.Errorf("provider config '%s' must define non-empty 'models'", id)
	}
	for key, m := range p.Models {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("provider config '%s' models contains an empty key", id)
		}
		if strings.TrimSpace(m.WireName) == "" {
			return fmt.Errorf("provider config '%s' models[%q] requires non-empty 'wire_name'", id, key)
		}
	}
	return nil
}

// ParseProviderModelRef splits a "<provider>/<model_key>" reference into its provider ID and model key.
func ParseProviderModelRef(raw string) (providerID string, modelKey string, err error) {
	trimmed := strings.TrimSpace(raw)
	slashIdx := strings.IndexByte(trimmed, '/')
	if slashIdx <= 0 || slashIdx >= len(trimmed)-1 {
		return "", "", fmt.Errorf("model tier reference %q must have format '<provider>/<model_key>' (e.g. 'gemini/neon')", raw)
	}
	providerID = strings.TrimSpace(trimmed[:slashIdx])
	modelKey = strings.TrimSpace(trimmed[slashIdx+1:])
	if providerID == "" || modelKey == "" || strings.Contains(modelKey, "/") {
		return "", "", fmt.Errorf("model tier reference %q must have format '<provider>/<model_key>'", raw)
	}
	return providerID, modelKey, nil
}

// IntentionSpec binds a semantic intention (such as "quick_exchange", "simple_chat", or "architect")
// to a logical tier key in `model_tiers`, default reasoning effort, default bundle strategy,
// and optional fallback tier key in `model_tiers`.
type IntentionSpec struct {
	Model            string                    `yaml:"model"`
	Thinking         string                    `yaml:"thinking,omitempty"`
	BundleStrategy   thinkstate.BundleStrategy `yaml:"bundle_strategy,omitempty"`
	Description      string                    `yaml:"description,omitempty"`
	Fallback         string                    `yaml:"fallback,omitempty"`
	FallbackThinking string                    `yaml:"fallback_thinking,omitempty"`
}

// NormalizeRouterMode canonicalizes router mode strings ("off", "deterministic"), returning "" if unrecognized.
func NormalizeRouterMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off", "none", "disabled":
		return "off"
	case "deterministic", "heuristic":
		return "deterministic"
	default:
		return ""
	}
}

// ModelsConfig defines the Space's `model_tiers` (referencing `<provider>/<model_key>` entries in
// provider YAMLs), optional `default_router`, global `bundle_strategies`, and semantic `intentions`.
type ModelsConfig struct {
	Version          int                                                         `yaml:"version"`
	Type             string                                                      `yaml:"type"`
	Name             string                                                      `yaml:"name"`
	DefaultRouter    string                                                      `yaml:"default_router,omitempty"`
	ModelTiers       map[string]string                                           `yaml:"model_tiers"`
	BundleStrategies map[thinkstate.BundleStrategy]thinkstate.BundleStrategySpec `yaml:"bundle_strategies,omitempty"`
	Intentions       map[string]IntentionSpec                                    `yaml:"intentions"`
}

// Validate enforces the standalone syntactic and structural rules of models.yaml.
func (c ModelsConfig) Validate() error {
	if strings.TrimSpace(c.DefaultRouter) != "" && NormalizeRouterMode(c.DefaultRouter) == "" {
		return fmt.Errorf("models config has invalid default_router %q (must be 'off' or 'deterministic')", c.DefaultRouter)
	}
	if len(c.ModelTiers) == 0 {
		return fmt.Errorf("models config requires non-empty 'model_tiers'")
	}

	for tier, ref := range c.ModelTiers {
		if strings.TrimSpace(tier) == "" {
			return fmt.Errorf("models config model_tiers contains an empty tier key")
		}
		if _, _, err := ParseProviderModelRef(ref); err != nil {
			return fmt.Errorf("models config model_tiers[%q]: %w", tier, err)
		}
	}

	for rawKey, spec := range c.BundleStrategies {
		normKey := thinkstate.NormalizeBundleStrategy(rawKey)
		if normKey == thinkstate.BundleStrategyUnspecified || normKey == thinkstate.BundleStrategyAuto {
			return fmt.Errorf("models config bundle_strategies key %q must be 'short', 'medium', or 'long'", rawKey)
		}
		if rawMB := strings.TrimSpace(string(spec.Mapbook)); rawMB != "" && thinkstate.NormalizeMapbookTier(spec.Mapbook) == thinkstate.MapbookTierUnspecified {
			return fmt.Errorf("models config bundle_strategies[%q] has invalid mapbook tier %q", rawKey, spec.Mapbook)
		}
		if rawLS := strings.TrimSpace(string(spec.LensStability)); rawLS != "" && thinkstate.NormalizeLensStability(spec.LensStability) == thinkstate.LensStabilityUnspecified {
			return fmt.Errorf("models config bundle_strategies[%q] has invalid lens_stability %q", rawKey, spec.LensStability)
		}
	}

	for key, spec := range c.Intentions {
		tierKey := strings.TrimSpace(spec.Model)
		if tierKey == "" {
			return fmt.Errorf("models config intention %q requires non-empty 'model' referencing model_tiers", key)
		}
		if _, ok := c.ModelTiers[tierKey]; !ok {
			return fmt.Errorf("models config intention %q references unknown model tier %q (not in model_tiers)", key, tierKey)
		}
		if rawBS := strings.TrimSpace(string(spec.BundleStrategy)); rawBS != "" && thinkstate.NormalizeBundleStrategy(spec.BundleStrategy) == thinkstate.BundleStrategyUnspecified {
			return fmt.Errorf("models config intention %q has invalid bundle_strategy %q", key, spec.BundleStrategy)
		}
		if fbTier := strings.TrimSpace(spec.Fallback); fbTier != "" {
			if _, ok := c.ModelTiers[fbTier]; !ok {
				return fmt.Errorf("models config intention %q fallback references unknown model tier %q (not in model_tiers)", key, fbTier)
			}
		}
	}
	return nil
}

// ValidateAgainstProviders verifies that every `<provider>/<model_key>` in `model_tiers` exists
// in the loaded provider catalogs, preventing models.yaml and gemini.yaml from drifting out of sync.
func (c ModelsConfig) ValidateAgainstProviders(providers map[string]ProviderCatalog) error {
	for tier, ref := range c.ModelTiers {
		provID, modelKey, err := ParseProviderModelRef(ref)
		if err != nil {
			return fmt.Errorf("models config model_tiers[%q]: %w", tier, err)
		}
		prov, hasProv := providers[provID]
		if !hasProv {
			return fmt.Errorf("models config model_tiers[%q] references unknown provider %q (%q)", tier, provID, ref)
		}
		if _, hasModel := prov.Models[modelKey]; !hasModel {
			return fmt.Errorf("models config model_tiers[%q] references unknown model %q in provider %q (%q)", tier, modelKey, provID, ref)
		}
	}
	return nil
}

// EffectiveDefaultRouter returns the normalized default router mode ("off" when omitted).
func (c ModelsConfig) EffectiveDefaultRouter() string {
	if norm := NormalizeRouterMode(c.DefaultRouter); norm != "" {
		return norm
	}
	return "off"
}

// SortedAvailableModels resolves `model_tiers` against `providers` in deterministic tier-ID order.
func (c ModelsConfig) SortedAvailableModels(providers map[string]ProviderCatalog) []thinkstate.AvailableModel {
	if len(c.ModelTiers) == 0 {
		return nil
	}
	tiers := make([]string, 0, len(c.ModelTiers))
	for k := range c.ModelTiers {
		tiers = append(tiers, k)
	}
	sort.Strings(tiers)

	out := make([]thinkstate.AvailableModel, 0, len(tiers))
	for _, tier := range tiers {
		if resolved, ok := c.resolveTier(tier, providers); ok {
			out = append(out, resolved)
		}
	}
	return out
}

func (c ModelsConfig) resolveTier(tier string, providers map[string]ProviderCatalog) (thinkstate.AvailableModel, bool) {
	ref, ok := c.ModelTiers[strings.TrimSpace(tier)]
	if !ok {
		return thinkstate.AvailableModel{}, false
	}
	provID, modelKey, err := ParseProviderModelRef(ref)
	if err != nil {
		return thinkstate.AvailableModel{}, false
	}
	prov, hasProv := providers[provID]
	if !hasProv {
		return thinkstate.AvailableModel{}, false
	}
	def, hasModel := prov.Models[modelKey]
	if !hasModel {
		return thinkstate.AvailableModel{}, false
	}
	return thinkstate.AvailableModel{
		ID:          strings.TrimSpace(tier),
		Family:      prov.EffectiveFamily(provID),
		Name:        strings.TrimSpace(def.WireName),
		Description: strings.TrimSpace(def.Description),
	}, true
}

// LookupModel resolves a `model_tiers` key (e.g. "fast"), a `<provider>/<model_key>` ref
// (e.g. "gemini/helium"), or an exact wire_name declared in `providers` (e.g. "gemini-4-helium").
func (c ModelsConfig) LookupModel(idOrName string, providers map[string]ProviderCatalog) (thinkstate.AvailableModel, bool) {
	key := strings.TrimSpace(idOrName)
	if key == "" {
		return thinkstate.AvailableModel{}, false
	}

	if tierModel, ok := c.resolveTier(key, providers); ok {
		return tierModel, true
	}

	if strings.Contains(key, "/") {
		if provID, modelKey, err := ParseProviderModelRef(key); err == nil {
			if prov, hasProv := providers[provID]; hasProv {
				if def, hasModel := prov.Models[modelKey]; hasModel {
					id := key
					for tier, ref := range c.ModelTiers {
						if strings.TrimSpace(ref) == provID+"/"+modelKey {
							id = tier
							break
						}
					}
					return thinkstate.AvailableModel{
						ID:          id,
						Family:      prov.EffectiveFamily(provID),
						Name:        strings.TrimSpace(def.WireName),
						Description: strings.TrimSpace(def.Description),
					}, true
				}
			}
		}
	}

	// Match wire_name across configured model_tiers first so the canonical tier ID is returned.
	if len(c.ModelTiers) > 0 {
		tiers := make([]string, 0, len(c.ModelTiers))
		for t := range c.ModelTiers {
			tiers = append(tiers, t)
		}
		sort.Strings(tiers)
		for _, tier := range tiers {
			if resolved, ok := c.resolveTier(tier, providers); ok && strings.EqualFold(resolved.Name, key) {
				return resolved, true
			}
		}
	}

	// Fall back to any other model declared inside loaded providers.
	if len(providers) > 0 {
		provIDs := make([]string, 0, len(providers))
		for id := range providers {
			provIDs = append(provIDs, id)
		}
		sort.Strings(provIDs)
		for _, provID := range provIDs {
			prov := providers[provID]
			for modelKey, def := range prov.Models {
				if strings.EqualFold(strings.TrimSpace(def.WireName), key) {
					return thinkstate.AvailableModel{
						ID:          provID + "/" + modelKey,
						Family:      prov.EffectiveFamily(provID),
						Name:        strings.TrimSpace(def.WireName),
						Description: strings.TrimSpace(def.Description),
					}, true
				}
			}
		}
	}

	return thinkstate.AvailableModel{}, false
}

// NormalizedBundleStrategies returns global strategy specs keyed by canonical BundleStrategy.
func (c ModelsConfig) NormalizedBundleStrategies() map[thinkstate.BundleStrategy]thinkstate.BundleStrategySpec {
	if len(c.BundleStrategies) == 0 {
		return nil
	}
	out := make(map[thinkstate.BundleStrategy]thinkstate.BundleStrategySpec, len(c.BundleStrategies))
	for rawKey, spec := range c.BundleStrategies {
		normKey := thinkstate.NormalizeBundleStrategy(rawKey)
		if normKey == thinkstate.BundleStrategyUnspecified || normKey == thinkstate.BundleStrategyAuto {
			continue
		}
		base := thinkstate.DefaultBundleStrategySpec(normKey)
		merged := base.WithOverrides(spec, nil)
		merged.EnrichWorkbench = spec.EnrichWorkbench
		merged.Strategy = normKey
		out[normKey] = merged
	}
	return out
}

// ResolveSpec resolves a role's configured intention (or explicit model tier/ref/wire_name)
// against ModelsConfig and the loaded ProviderCatalogs, preserving role-level refinements.
func (c ModelsConfig) ResolveSpec(
	providers map[string]ProviderCatalog,
	intention string,
	explicitModel string,
	explicitFamily string,
	explicitThinking string,
	explicitStrategy ...thinkstate.BundleStrategy,
) thinkstate.ModelSpec {
	var roleStrategy thinkstate.BundleStrategy
	if len(explicitStrategy) > 0 {
		roleStrategy = thinkstate.NormalizeBundleStrategy(explicitStrategy[0])
	}

	trimmedIntention := strings.TrimSpace(intention)
	trimmedExplicitModel := strings.TrimSpace(explicitModel)

	if trimmedIntention != "" && c.Intentions != nil {
		if mapped, ok := c.Intentions[trimmedIntention]; ok {
			avail, hasModel := c.LookupModel(mapped.Model, providers)
			if hasModel {
				family := avail.Family
				name := avail.Name
				if trimmedExplicitModel != "" {
					if ovAvail, hasOv := c.LookupModel(trimmedExplicitModel, providers); hasOv {
						family = ovAvail.Family
						name = ovAvail.Name
					} else {
						name = trimmedExplicitModel
					}
				}
				if strings.TrimSpace(explicitFamily) != "" {
					family = strings.TrimSpace(explicitFamily)
				}
				thinking := strings.TrimSpace(mapped.Thinking)
				if strings.TrimSpace(explicitThinking) != "" {
					thinking = strings.TrimSpace(explicitThinking)
				}
				strategy := thinkstate.NormalizeBundleStrategy(mapped.BundleStrategy)
				if roleStrategy != thinkstate.BundleStrategyUnspecified && roleStrategy != thinkstate.BundleStrategyAuto {
					strategy = roleStrategy
				}

				var fbFamily, fbName, fbThinking string
				if fbKey := strings.TrimSpace(mapped.Fallback); fbKey != "" {
					if fbAvail, hasFB := c.LookupModel(fbKey, providers); hasFB {
						fbFamily = fbAvail.Family
						fbName = fbAvail.Name
						fbThinking = strings.TrimSpace(mapped.FallbackThinking)
						if fbThinking == "" {
							fbThinking = thinking
						}
					}
				}

				return thinkstate.ModelSpec{
					Intention:        trimmedIntention,
					Family:           family,
					Name:             name,
					Thinking:         thinking,
					BundleStrategy:   strategy,
					FallbackFamily:   fbFamily,
					FallbackName:     fbName,
					FallbackThinking: fbThinking,
				}
			}
		}
	}

	lookupTarget := trimmedExplicitModel
	if lookupTarget == "" {
		lookupTarget = trimmedIntention
	}
	if lookupTarget == "" {
		return thinkstate.ModelSpec{BundleStrategy: roleStrategy}
	}

	if avail, ok := c.LookupModel(lookupTarget, providers); ok {
		family := avail.Family
		if strings.TrimSpace(explicitFamily) != "" {
			family = strings.TrimSpace(explicitFamily)
		}
		return thinkstate.ModelSpec{
			Intention:      trimmedIntention,
			Family:         family,
			Name:           avail.Name,
			Thinking:       strings.TrimSpace(explicitThinking),
			BundleStrategy: roleStrategy,
		}
	}

	family := strings.TrimSpace(explicitFamily)
	if family == "" {
		family = "gemini"
	}
	return thinkstate.ModelSpec{
		Intention:      trimmedIntention,
		Family:         family,
		Name:           lookupTarget,
		Thinking:       strings.TrimSpace(explicitThinking),
		BundleStrategy: roleStrategy,
	}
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
	ThinkStates      map[string]thinkstate.Config
	Flows            map[string]yaml.Node
	Core             map[string]yaml.Node
	Providers        map[string]yaml.Node
	ProviderCatalogs map[string]ProviderCatalog
	RawBlocks        map[string]string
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
		ThinkStates:      make(map[string]thinkstate.Config),
		Flows:            make(map[string]yaml.Node),
		Core:             make(map[string]yaml.Node),
		Providers:        make(map[string]yaml.Node),
		ProviderCatalogs: make(map[string]ProviderCatalog),
		RawBlocks:        make(map[string]string, len(rawMap)),
	}

	totalBlocks := len(rawMap)
	var parsedModels *ModelsConfig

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
			switch id {
			case "models":
				var modelsCfg ModelsConfig
				if err := node.Decode(&modelsCfg); err != nil {
					return nil, fmt.Errorf("failed to parse core config '%s': %w", id, err)
				}
				if err := modelsCfg.Validate(); err != nil {
					return nil, err
				}
				parsedModels = &modelsCfg
			case "thinkstates":
				var tsRulesCfg ThinkStatesRulesConfig
				if err := node.Decode(&tsRulesCfg); err != nil {
					return nil, fmt.Errorf("failed to parse core config '%s': %w", id, err)
				}
				if err := tsRulesCfg.Validate(); err != nil {
					return nil, err
				}
			case "graph":
				var graphCfg GraphCoreConfig
				if err := node.Decode(&graphCfg); err != nil {
					return nil, fmt.Errorf("failed to parse core config '%s': %w", id, err)
				}
				if err := graphCfg.Validate(); err != nil {
					return nil, err
				}
			}
			result.Core[id] = node
			result.RawBlocks[id] = extractBlockYAML(data, totalBlocks, id, node)

		case "provider":
			var provCat ProviderCatalog
			if err := node.Decode(&provCat); err != nil {
				return nil, fmt.Errorf("failed to parse provider config '%s': %w", id, err)
			}
			if err := provCat.Validate(id); err != nil {
				return nil, err
			}
			result.Providers[id] = node
			result.ProviderCatalogs[id] = provCat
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

	if parsedModels != nil && len(result.ProviderCatalogs) > 0 {
		if err := parsedModels.ValidateAgainstProviders(result.ProviderCatalogs); err != nil {
			return nil, err
		}
	}

	return result, nil
}