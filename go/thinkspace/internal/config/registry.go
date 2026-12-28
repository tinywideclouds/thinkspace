package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	thinkstate_runtime "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

// ConfigScope identifies which configuration tier supplied a resolved config block.
type ConfigScope string

const (
	ConfigScopeMemory   ConfigScope = "memory"
	ConfigScopeEmbedded ConfigScope = "embedded"
	ConfigScopePlugin   ConfigScope = "plugin"
	ConfigScopeSpace    ConfigScope = "space"
	ConfigScopeChat     ConfigScope = "chat"
)

// ConfigProvenance captures the tier and raw YAML definition of a resolved config block.
type ConfigProvenance struct {
	Scope   ConfigScope
	RawYAML string
}

// ThinkStateFactory instantiates a concrete thinkstate.ThinkState from its parsed YAML Config.
type ThinkStateFactory func(cfg thinkstate.Config) thinkstate.ThinkState

type yamlFlowMeta struct {
	Description string `yaml:"description"`
}

// FlowFactory instantiates a concrete flows.Flow from its raw YAML node and a child flow resolver.
type FlowFactory func(node yaml.Node, resolver flows.FlowResolver) (flows.Flow, error)

type Registry struct {
	mu                          sync.RWMutex
	factories                   map[string]ThinkStateFactory
	flowFactories               map[string]FlowFactory
	flowInstances               map[string]flows.Flow
	thinkStates                 map[string]thinkstate.ThinkState
	rawConfigs                  map[string]thinkstate.Config
	configs                     map[string]thinkstate.Config
	flows                       map[string]yaml.Node
	core                        map[string]yaml.Node
	providers                   map[string]yaml.Node
	providerCatalogs            map[string]ProviderCatalog
	provenance                  map[string]ConfigProvenance
	defaultTemplates            map[string]string
	models                      ModelsConfig
	availableThinkStatesSummary string
}

func NewRegistry() *Registry {
	r := &Registry{
		factories:        make(map[string]ThinkStateFactory),
		flowFactories:    make(map[string]FlowFactory),
		flowInstances:    make(map[string]flows.Flow),
		thinkStates:      make(map[string]thinkstate.ThinkState),
		rawConfigs:       make(map[string]thinkstate.Config),
		configs:          make(map[string]thinkstate.Config),
		flows:            make(map[string]yaml.Node),
		core:             make(map[string]yaml.Node),
		providers:        make(map[string]yaml.Node),
		providerCatalogs: make(map[string]ProviderCatalog),
		provenance:       make(map[string]ConfigProvenance),
		defaultTemplates: make(map[string]string),
	}
	r.factories["golang"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return golang.New(cfg) }
	r.factories["concept"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return concept.New(cfg) }
	r.factories["plugin"] = thinkstate_runtime.NewRegistryFactory(nil)

	r.flowFactories["fanout"] = func(node yaml.Node, _ flows.FlowResolver) (flows.Flow, error) {
		var cfg flows.FanOutConfig
		if err := node.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("decoding fanout flow config: %w", err)
		}
		return flows.NewFanOutFlow(slog.Default(), cfg), nil
	}
	r.flowFactories["research"] = func(node yaml.Node, _ flows.FlowResolver) (flows.Flow, error) {
		var cfg flows.ResearchConfig
		if err := node.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("decoding research flow config: %w", err)
		}
		return flows.NewResearchFlow(slog.Default(), cfg), nil
	}
	r.flowFactories["pipeline"] = func(node yaml.Node, resolver flows.FlowResolver) (flows.Flow, error) {
		var cfg flows.PipelineConfig
		if err := node.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("decoding pipeline flow config: %w", err)
		}
		return flows.NewPipelineFlow(slog.Default(), cfg, resolver), nil
	}
	r.flowFactories["epic"] = func(node yaml.Node, resolver flows.FlowResolver) (flows.Flow, error) {
		var cfg flows.EpicConfig
		if err := node.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("decoding epic flow config: %w", err)
		}
		if resolver != nil {
			if subFlow, err := resolver("fanout"); err == nil && subFlow != nil {
				cfg.SubFlow = subFlow
			}
		}
		return flows.NewEpicFlow(slog.Default(), cfg), nil
	}
	r.flowFactories["guided_epic"] = func(node yaml.Node, resolver flows.FlowResolver) (flows.Flow, error) {
		var cfg flows.GuidedEpicConfig
		if err := node.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("decoding guided_epic flow config: %w", err)
		}
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
		if resolver != nil {
			if subFlow, err := resolver("fanout"); err == nil && subFlow != nil {
				cfg.SubFlow = subFlow
			}
		}
		return flows.NewGuidedEpicFlow(slog.Default(), cfg), nil
	}
	return r
}

// NewDefaultRegistry constructs a Registry preloaded with the embedded defaults/*.yaml templates.
func NewDefaultRegistry() (*Registry, error) {
	r := NewRegistry()
	sub, err := DefaultConfigsFS()
	if err != nil {
		return nil, fmt.Errorf("loading embedded defaults FS: %w", err)
	}
	if err := r.loadFSWithScope(sub, ".", ConfigScopeEmbedded); err != nil {
		return nil, err
	}
	return r, nil
}

func cloneModelsConfig(src ModelsConfig) ModelsConfig {
	out := src
	if src.ModelTiers != nil {
		out.ModelTiers = maps.Clone(src.ModelTiers)
	}
	if src.Intentions != nil {
		out.Intentions = maps.Clone(src.Intentions)
	}
	if src.BundleStrategies != nil {
		out.BundleStrategies = maps.Clone(src.BundleStrategies)
	}
	return out
}

func cloneProviderCatalogs(src map[string]ProviderCatalog) map[string]ProviderCatalog {
	if len(src) == 0 {
		return make(map[string]ProviderCatalog)
	}
	out := make(map[string]ProviderCatalog, len(src))
	for k, v := range src {
		out[k] = v.Clone()
	}
	return out
}

// Clone returns an isolated copy of the Registry suitable for overlaying space or chat configs.
func (r *Registry) Clone() *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	rawConfigsCopy := make(map[string]thinkstate.Config, len(r.rawConfigs))
	for k, v := range r.rawConfigs {
		rawConfigsCopy[k] = cloneThinkStateConfig(v)
	}
	configsCopy := make(map[string]thinkstate.Config, len(r.configs))
	for k, v := range r.configs {
		configsCopy[k] = cloneThinkStateConfig(v)
	}

	return &Registry{
		factories:                   maps.Clone(r.factories),
		flowFactories:               maps.Clone(r.flowFactories),
		flowInstances:               maps.Clone(r.flowInstances),
		thinkStates:                 maps.Clone(r.thinkStates),
		rawConfigs:                  rawConfigsCopy,
		configs:                     configsCopy,
		flows:                       maps.Clone(r.flows),
		core:                        maps.Clone(r.core),
		providers:                   maps.Clone(r.providers),
		providerCatalogs:            cloneProviderCatalogs(r.providerCatalogs),
		provenance:                  maps.Clone(r.provenance),
		defaultTemplates:            maps.Clone(r.defaultTemplates),
		models:                      cloneModelsConfig(r.models),
		availableThinkStatesSummary: r.availableThinkStatesSummary,
	}
}

// ResolveForChat returns an effective Registry by overlaying <spaceID>/chats/configs/ (space tier)
// followed by <spaceID>/chats/<chatID>/configs/ (optional chat tier) on top of the receiver.
func (r *Registry) ResolveForChat(workspaceRoot, spaceID, chatID string) (*Registry, error) {
	if r == nil {
		return NewDefaultRegistry()
	}
	if workspaceRoot == "" || spaceID == "" {
		return r, nil
	}

	spaceCfgDir := filepath.Join(workspaceRoot, spaceID, "chats", "configs")
	var chatCfgDir string
	if chatID != "" {
		chatCfgDir = filepath.Join(workspaceRoot, spaceID, "chats", chatID, "configs")
	}

	spaceInfo, spaceStatErr := os.Stat(spaceCfgDir)
	hasSpaceDir := spaceStatErr == nil && spaceInfo.IsDir()

	hasChatDir := false
	if chatCfgDir != "" {
		if chatInfo, chatStatErr := os.Stat(chatCfgDir); chatStatErr == nil && chatInfo.IsDir() {
			hasChatDir = true
		}
	}

	if !hasSpaceDir && !hasChatDir {
		return r, nil
	}

	effective := r.Clone()
	var errs []error

	if hasSpaceDir {
		if err := effective.loadFSWithScope(os.DirFS(spaceCfgDir), ".", ConfigScopeSpace); err != nil {
			errs = append(errs, fmt.Errorf("loading space configs (%s): %w", spaceID, err))
		}
	}
	if hasChatDir {
		if err := effective.loadFSWithScope(os.DirFS(chatCfgDir), ".", ConfigScopeChat); err != nil {
			errs = append(errs, fmt.Errorf("loading chat override configs (%s/%s): %w", spaceID, chatID, err))
		}
	}

	return effective, errors.Join(errs...)
}

func cloneThinkStateConfig(cfg thinkstate.Config) thinkstate.Config {
	out := cfg
	out.ScaffoldDirectories = slices.Clone(cfg.ScaffoldDirectories)
	out.Shortcuts = slices.Clone(cfg.Shortcuts)
	out.Toolchain = cfg.Toolchain.Clone()
	out.Challenge = cfg.Challenge.Clone()
	if cfg.BundleStrategies != nil {
		out.BundleStrategies = maps.Clone(cfg.BundleStrategies)
	}
	if cfg.Plugin.CacheMounts != nil {
		out.Plugin.CacheMounts = maps.Clone(cfg.Plugin.CacheMounts)
	}
	if cfg.Plugin.Env != nil {
		out.Plugin.Env = maps.Clone(cfg.Plugin.Env)
	}
	if cfg.Roles.Worker.ModelPatchFormats != nil {
		out.Roles.Worker.ModelPatchFormats = maps.Clone(cfg.Roles.Worker.ModelPatchFormats)
	}
	if cfg.Roles.Worker.ModelPatcherInstructions != nil {
		out.Roles.Worker.ModelPatcherInstructions = maps.Clone(cfg.Roles.Worker.ModelPatcherInstructions)
	}
	if cfg.Roles.Extra != nil {
		out.Roles.Extra = maps.Clone(cfg.Roles.Extra)
	}
	if cfg.Options != nil {
		out.Options = maps.Clone(cfg.Options)
	}
	return out
}

func applyResolvedRoleFields(
	models ModelsConfig,
	providers map[string]ProviderCatalog,
	intention *string,
	family *string,
	model *string,
	thinking *string,
	strategy *thinkstate.BundleStrategy,
	fbFamily *string,
	fbModel *string,
	fbThinking *string,
) {
	if strings.TrimSpace(*intention) == "" && strings.TrimSpace(*model) == "" {
		return
	}
	spec := models.ResolveSpec(providers, *intention, *model, *family, *thinking, *strategy)
	*intention = spec.Intention
	*family = spec.Family
	*model = spec.Name
	*thinking = spec.Thinking
	*strategy = spec.BundleStrategy
	if strings.TrimSpace(*fbModel) == "" {
		*fbFamily = spec.FallbackFamily
		*fbModel = spec.FallbackName
		*fbThinking = spec.FallbackThinking
	}
}

func applyResolvedRoleConfig(rc *thinkstate.RoleConfig, models ModelsConfig, providers map[string]ProviderCatalog) {
	applyResolvedRoleFields(
		models,
		providers,
		&rc.Intention,
		&rc.Family,
		&rc.Model,
		&rc.Thinking,
		&rc.BundleStrategy,
		&rc.FallbackFamily,
		&rc.FallbackModel,
		&rc.FallbackThinking,
	)
}

func (r *Registry) resolveConfigModels(cfg *thinkstate.Config) {
	if globalStrategies := r.models.NormalizedBundleStrategies(); len(globalStrategies) > 0 {
		merged := maps.Clone(globalStrategies)
		for key, tsOverride := range cfg.BundleStrategies {
			if base, exists := merged[key]; exists {
				merged[key] = base.WithOverrides(tsOverride, nil)
			} else {
				merged[key] = tsOverride
			}
		}
		cfg.BundleStrategies = merged
	}

	applyResolvedRoleFields(
		r.models,
		r.providerCatalogs,
		&cfg.Roles.Chat.Intention,
		&cfg.Roles.Chat.Family,
		&cfg.Roles.Chat.Model,
		&cfg.Roles.Chat.Thinking,
		&cfg.Roles.Chat.BundleStrategy,
		&cfg.Roles.Chat.FallbackFamily,
		&cfg.Roles.Chat.FallbackModel,
		&cfg.Roles.Chat.FallbackThinking,
	)

	applyResolvedRoleFields(
		r.models,
		r.providerCatalogs,
		&cfg.Roles.Manager.Intention,
		&cfg.Roles.Manager.Family,
		&cfg.Roles.Manager.Model,
		&cfg.Roles.Manager.Thinking,
		&cfg.Roles.Manager.BundleStrategy,
		&cfg.Roles.Manager.FallbackFamily,
		&cfg.Roles.Manager.FallbackModel,
		&cfg.Roles.Manager.FallbackThinking,
	)

	applyResolvedRoleFields(
		r.models,
		r.providerCatalogs,
		&cfg.Roles.Worker.Intention,
		&cfg.Roles.Worker.Family,
		&cfg.Roles.Worker.Model,
		&cfg.Roles.Worker.Thinking,
		&cfg.Roles.Worker.BundleStrategy,
		&cfg.Roles.Worker.FallbackFamily,
		&cfg.Roles.Worker.FallbackModel,
		&cfg.Roles.Worker.FallbackThinking,
	)

	applyResolvedRoleConfig(&cfg.Roles.Planner, r.models, r.providerCatalogs)
	applyResolvedRoleConfig(&cfg.Roles.WaveReviewer, r.models, r.providerCatalogs)
	applyResolvedRoleConfig(&cfg.Roles.Challenger, r.models, r.providerCatalogs)
	applyResolvedRoleConfig(&cfg.Roles.Synthesis, r.models, r.providerCatalogs)
	applyResolvedRoleConfig(&cfg.Roles.Scout, r.models, r.providerCatalogs)
	applyResolvedRoleConfig(&cfg.Roles.MemoryDistiller, r.models, r.providerCatalogs)

	for roleName, roleCfg := range cfg.Roles.Extra {
		applyResolvedRoleConfig(&roleCfg, r.models, r.providerCatalogs)
		cfg.Roles.Extra[roleName] = roleCfg
	}
}

func (r *Registry) buildThinkStateLocked(id string, resolvedCfg thinkstate.Config) thinkstate.ThinkState {
	driver := strings.ToLower(strings.TrimSpace(resolvedCfg.Driver))
	if resolvedCfg.EffectiveRuntime() == thinkstate.RuntimeContainer {
		driver = "plugin"
	} else if driver == "" {
		driver = strings.ToLower(strings.TrimSpace(id))
	}
	if factory, ok := r.factories[driver]; ok {
		return factory(resolvedCfg)
	}
	return generic.New(resolvedCfg)
}

func (r *Registry) RegisterThinkStateFactory(driver string, factory ThinkStateFactory) {
	key := strings.ToLower(strings.TrimSpace(driver))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[key] = factory
}

func (r *Registry) RegisterFlowFactory(driver string, factory FlowFactory) {
	key := strings.ToLower(strings.TrimSpace(driver))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flowFactories[key] = factory
}

func (r *Registry) RegisterFlow(id string, flow flows.Flow) {
	key := strings.TrimSpace(id)
	if key == "" || flow == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flowInstances[key] = flow
}

func (r *Registry) ResolveFlow(id string) (flows.Flow, error) {
	key := strings.TrimSpace(id)
	if key == "" {
		return nil, fmt.Errorf("flow id cannot be empty")
	}

	r.mu.RLock()
	if inst, ok := r.flowInstances[key]; ok {
		r.mu.RUnlock()
		return inst, nil
	}
	node, ok := r.flows[key]
	if !ok {
		r.mu.RUnlock()
		return nil, fmt.Errorf("flow configuration not found: %s", key)
	}

	var header ConfigHeader
	if err := node.Decode(&header); err != nil {
		r.mu.RUnlock()
		return nil, fmt.Errorf("decoding flow header for %q: %w", key, err)
	}
	driver := strings.ToLower(strings.TrimSpace(header.Driver))
	if driver == "" {
		driver = strings.ToLower(key)
	}
	factory, hasFactory := r.flowFactories[driver]
	r.mu.RUnlock()

	if !hasFactory {
		return nil, fmt.Errorf("no FlowFactory registered for driver %q (flow %q)", driver, key)
	}
	return factory(node, r.ResolveFlow)
}

func (r *Registry) LoadDirectory(dir string) error {
	return r.loadFSWithScope(os.DirFS(dir), ".", ConfigScopeSpace)
}

func (r *Registry) LoadFS(fsys fs.FS, dir string) error {
	return r.loadFSWithScope(fsys, dir, ConfigScopeSpace)
}

func (r *Registry) loadFSWithScope(fsys fs.FS, dir string, scope ConfigScope) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}

	var loadErrs []error
	pendingThinkStates := make(map[string]thinkstate.Config)
	modelsOrProvidersUpdated := false
	var candidateModels *ModelsConfig

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}

		filePath := path.Join(dir, entry.Name())
		data, err := fs.ReadFile(fsys, filePath)
		if err != nil {
			loadErrs = append(loadErrs, fmt.Errorf("reading config file %s: %w", filePath, err))
			continue
		}

		parsed, err := ParseConfigBytes(data)
		if err != nil {
			loadErrs = append(loadErrs, fmt.Errorf("parsing config file %s: %w", filePath, err))
			continue
		}

		for k, v := range parsed.Core {
			// models.yaml is Space-scoped truth (never shadowed by per-chat overrides).
			if k == "models" && scope == ConfigScopeChat {
				continue
			}
			if k == "models" {
				var nextModels ModelsConfig
				if decodeErr := v.Decode(&nextModels); decodeErr != nil {
					loadErrs = append(loadErrs, fmt.Errorf("decoding models config: %w", decodeErr))
					continue
				}
				candidateModels = &nextModels
			}
			r.core[k] = v
			r.provenance[k] = ConfigProvenance{Scope: scope, RawYAML: parsed.RawBlocks[k]}
		}
		for k, v := range parsed.Providers {
			// Provider catalogs (e.g. gemini.yaml) are Space-scoped truth alongside models.yaml.
			if scope == ConfigScopeChat {
				continue
			}
			r.providers[k] = v
			if cat, ok := parsed.ProviderCatalogs[k]; ok {
				r.providerCatalogs[k] = cat.Clone()
			}
			r.provenance[k] = ConfigProvenance{Scope: scope, RawYAML: parsed.RawBlocks[k]}
			modelsOrProvidersUpdated = true
		}
		for k, v := range parsed.Flows {
			r.flows[k] = v
			r.provenance[k] = ConfigProvenance{Scope: scope, RawYAML: parsed.RawBlocks[k]}
		}
		for k, v := range parsed.ThinkStates {
			if scope == ConfigScopeEmbedded || scope == ConfigScopePlugin {
				r.defaultTemplates[k] = parsed.RawBlocks[k]
			}
			if existingRaw, hasExisting := r.rawConfigs[k]; hasExisting {
				if strings.TrimSpace(v.Plugin.Endpoint) == "" && strings.TrimSpace(existingRaw.Plugin.Endpoint) != "" {
					v.Plugin.Endpoint = existingRaw.Plugin.Endpoint
				}
				if strings.TrimSpace(v.Plugin.ChallengeFileSuffix) == "" && strings.TrimSpace(existingRaw.Plugin.ChallengeFileSuffix) != "" {
					v.Plugin.ChallengeFileSuffix = existingRaw.Plugin.ChallengeFileSuffix
				}
			}
			pendingThinkStates[k] = v
			r.rawConfigs[k] = cloneThinkStateConfig(v)
			r.provenance[k] = ConfigProvenance{Scope: scope, RawYAML: parsed.RawBlocks[k]}
		}
	}

	if candidateModels != nil {
		if valErr := candidateModels.ValidateAgainstProviders(r.providerCatalogs); valErr != nil {
			loadErrs = append(loadErrs, valErr)
		} else {
			r.models = *candidateModels
			modelsOrProvidersUpdated = true
		}
	} else if modelsOrProvidersUpdated && len(r.models.ModelTiers) > 0 {
		if valErr := r.models.ValidateAgainstProviders(r.providerCatalogs); valErr != nil {
			loadErrs = append(loadErrs, valErr)
		}
	}

	if modelsOrProvidersUpdated {
		for k, rawCfg := range r.rawConfigs {
			if _, inPending := pendingThinkStates[k]; !inPending {
				pendingThinkStates[k] = cloneThinkStateConfig(rawCfg)
			}
		}
	}

	for k, v := range pendingThinkStates {
		resolved := cloneThinkStateConfig(v)
		r.resolveConfigModels(&resolved)
		r.configs[k] = resolved
		r.thinkStates[k] = r.buildThinkStateLocked(k, resolved)
	}

	r.thinkStatesSummaries()

	return errors.Join(loadErrs...)
}

func (r *Registry) thinkStatesSummaries() {
	var keys []string
	for k := range r.configs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var summaryBuilder strings.Builder
	for _, k := range keys {
		if k == "intake" {
			continue
		}

		cfg := r.configs[k]
		desc := "Specialized ThinkState environment."

		if cfg.SystemPrompt != "" {
			lines := strings.Split(strings.TrimSpace(cfg.SystemPrompt), "\n")
			if len(lines) > 0 && lines[0] != "" {
				desc = lines[0]
			}
		}

		summaryBuilder.WriteString(fmt.Sprintf("- %s: %s\n", k, desc))
	}
	r.availableThinkStatesSummary = strings.TrimSpace(summaryBuilder.String())
}

func (r *Registry) AvailableThinkStatesSummary() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.availableThinkStatesSummary
}

// AvailableModels returns the Space's configured `model_tiers` resolved against loaded providers in deterministic tier-ID order.
func (r *Registry) AvailableModels() []thinkstate.AvailableModel {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.models.SortedAvailableModels(r.providerCatalogs)
}

// LookupModel resolves a `model_tiers` key (e.g. "fast"), a `<provider>/<model_key>` ref, or a configured wire model name.
func (r *Registry) LookupModel(idOrName string) (thinkstate.AvailableModel, bool) {
	if r == nil {
		return thinkstate.AvailableModel{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.models.LookupModel(idOrName, r.providerCatalogs)
}

// ResolveModelSpec resolves an intention or explicit model tier/ref/wire_name against the Registry's ModelsConfig and ProviderCatalogs.
func (r *Registry) ResolveModelSpec(
	intention string,
	explicitModel string,
	explicitFamily string,
	explicitThinking string,
	explicitStrategy ...thinkstate.BundleStrategy,
) thinkstate.ModelSpec {
	if r == nil {
		return thinkstate.ModelSpec{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.models.ResolveSpec(r.providerCatalogs, intention, explicitModel, explicitFamily, explicitThinking, explicitStrategy...)
}

// DefaultRouterMode returns the normalized default router mode from models.yaml ("off" when unset).
func (r *Registry) DefaultRouterMode() string {
	if r == nil {
		return "off"
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.models.EffectiveDefaultRouter()
}

// ModelsConfig returns an isolated copy of the active ModelsConfig.
func (r *Registry) ModelsConfig() ModelsConfig {
	if r == nil {
		return ModelsConfig{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneModelsConfig(r.models)
}

// ProviderCatalogs returns an isolated copy of the loaded ProviderCatalogs.
func (r *Registry) ProviderCatalogs() map[string]ProviderCatalog {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneProviderCatalogs(r.providerCatalogs)
}

func (r *Registry) GetProvenance(id string) (ConfigProvenance, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	prov, ok := r.provenance[id]
	return prov, ok
}

func (r *Registry) GetThinkState(id string) (thinkstate.ThinkState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ts, ok := r.thinkStates[id]
	return ts, ok
}

func (r *Registry) GetConfig(id string) (thinkstate.Config, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cfg, ok := r.configs[id]
	if !ok {
		return thinkstate.Config{}, false
	}
	return cloneThinkStateConfig(cfg), true
}

func (r *Registry) DecodeFlowConfig(id string, dest any) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	node, ok := r.flows[id]
	if !ok {
		return fmt.Errorf("flow configuration not found: %s", id)
	}
	return node.Decode(dest)
}

func (r *Registry) GetFanOutConfig() (FanOutFlowConfig, error) {
	var cfg FanOutFlowConfig
	if err := r.DecodeFlowConfig("fanout", &cfg); err != nil {
		return FanOutFlowConfig{}, err
	}
	if err := cfg.Validate(); err != nil {
		return FanOutFlowConfig{}, err
	}
	return cfg, nil
}

func (r *Registry) DecodeCoreConfig(id string, dest any) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	node, ok := r.core[id]
	if !ok {
		return fmt.Errorf("core configuration not found: %s", id)
	}
	return node.Decode(dest)
}

func (r *Registry) DecodeProviderConfig(id string, dest any) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	node, ok := r.providers[id]
	if !ok {
		return fmt.Errorf("provider configuration not found: %s", id)
	}
	return node.Decode(dest)
}

func (r *Registry) GetAllThinkStates() map[string]thinkstate.Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make(map[string]thinkstate.Config, len(r.configs))
	for k, v := range r.configs {
		res[k] = cloneThinkStateConfig(v)
	}
	return res
}

func (r *Registry) RegisterThinkState(id string, state thinkstate.ThinkState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.thinkStates[id] = state
	if _, exists := r.provenance[id]; !exists {
		r.provenance[id] = ConfigProvenance{Scope: ConfigScopeMemory}
	}
	r.thinkStatesSummaries()
}

func (r *Registry) RegisterConfig(id string, cfg thinkstate.Config) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rawConfigs[id] = cloneThinkStateConfig(cfg)
	r.resolveConfigModels(&cfg)
	r.configs[id] = cloneThinkStateConfig(cfg)
	rawBytes, _ := yaml.Marshal(map[string]thinkstate.Config{id: cfg})
	r.provenance[id] = ConfigProvenance{Scope: ConfigScopeMemory, RawYAML: string(rawBytes)}
	r.thinkStatesSummaries()
}

// RegisterAdvertisedPluginYAML parses a plugin's self-advertised ThinkState YAML, retains its
// clean raw YAML template (without ephemeral port numbers) for lazy per-space disk scaffolding,
// attaches its live gRPC endpoint in memory, resolves model intentions, and registers it under ConfigScopePlugin.
func (r *Registry) RegisterAdvertisedPluginYAML(
	rawYAML []byte,
	endpoint string,
	challengeSuffix string,
) ([]string, error) {
	parsed, err := ParseConfigBytes(rawYAML)
	if err != nil {
		return nil, err
	}
	if len(parsed.ThinkStates) == 0 {
		return nil, fmt.Errorf("advertised plugin YAML contains no type: \"thinkstate\" blocks")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	registered := make([]string, 0, len(parsed.ThinkStates))
	for id, cfg := range parsed.ThinkStates {
		cleanTemplate := parsed.RawBlocks[id]
		r.defaultTemplates[id] = cleanTemplate

		cfg.Driver = "plugin"
		cfg.Plugin.Endpoint = strings.TrimSpace(endpoint)
		if strings.TrimSpace(cfg.Plugin.ChallengeFileSuffix) == "" && strings.TrimSpace(challengeSuffix) != "" {
			cfg.Plugin.ChallengeFileSuffix = strings.TrimSpace(challengeSuffix)
		}
		cfg.ApplyDefaults()

		r.rawConfigs[id] = cloneThinkStateConfig(cfg)
		r.provenance[id] = ConfigProvenance{
			Scope:   ConfigScopePlugin,
			RawYAML: cleanTemplate,
		}

		resolved := cloneThinkStateConfig(cfg)
		r.resolveConfigModels(&resolved)
		r.configs[id] = resolved
		r.thinkStates[id] = r.buildThinkStateLocked(id, resolved)
		registered = append(registered, id)
	}
	sort.Strings(registered)
	r.thinkStatesSummaries()
	return registered, nil
}

// DefaultThinkStateYAML returns the clean base YAML template for thinkStateID (from embedded defaults
// or an advertised plugin manifest), suitable for lazy disk scaffolding into <space>/chats/configs/<id>.yaml.
func (r *Registry) DefaultThinkStateYAML(thinkStateID string) (string, bool) {
	if r == nil {
		return "", false
	}
	key := strings.TrimSpace(thinkStateID)
	if key == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if tmpl, ok := r.defaultTemplates[key]; ok && strings.TrimSpace(tmpl) != "" {
		return tmpl, true
	}
	return "", false
}

// ScaffoldThinkStateConfig lazily materializes (or version-upgrades with a .bak backup)
// <configurationsDirectory>/<thinkStateID>.yaml from the Registry's base template for thinkStateID,
// returning the exact disk path and ScaffoldAction so the UI/timeline can inform the user where to edit it.
func (r *Registry) ScaffoldThinkStateConfig(
	logger *slog.Logger,
	configurationsDirectory string,
	thinkStateID string,
) (ScaffoldResult, bool, error) {
	key := strings.TrimSpace(thinkStateID)
	if key == "" {
		return ScaffoldResult{}, false, nil
	}
	rawTemplate, ok := r.DefaultThinkStateYAML(key)
	if !ok {
		return ScaffoldResult{}, false, nil
	}
	res, err := ScaffoldYAMLFile(logger, configurationsDirectory, key+".yaml", []byte(rawTemplate))
	if err != nil {
		return ScaffoldResult{}, false, err
	}
	return res, true, nil
}

func (r *Registry) HasFlow(id string) bool {
	key := strings.TrimSpace(id)
	if key == "" || r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.flowInstances[key]; ok {
		return true
	}
	_, ok := r.flows[key]
	return ok
}

// SlashRegistryForThinkState assembles the effective SlashRegistry for thinkStateID.
func (r *Registry) SlashRegistryForThinkState(thinkStateID string) *flows.SlashRegistry {
	out := flows.NewSlashRegistry()
	if r == nil {
		return flows.DefaultSlashRegistry().Clone()
	}

	for _, cmd := range flows.DefaultSlashRegistry().All() {
		if cmd.FlowOverride != "" && !r.HasFlow(cmd.FlowOverride) {
			continue
		}
		if cmd.FlowOverride != "" {
			var meta yamlFlowMeta
			if err := r.DecodeFlowConfig(cmd.FlowOverride, &meta); err == nil && strings.TrimSpace(meta.Description) != "" {
				cmd.Description = strings.TrimSpace(meta.Description)
			}
		}
		out.Register(cmd)
	}

	r.mu.RLock()
	flowIDSet := make(map[string]bool, len(r.flows)+len(r.flowInstances))
	for k := range r.flows {
		flowIDSet[k] = true
	}
	for k := range r.flowInstances {
		flowIDSet[k] = true
	}
	cfg, hasCfg := r.configs[strings.TrimSpace(thinkStateID)]
	r.mu.RUnlock()

	flowIDs := make([]string, 0, len(flowIDSet))
	for k := range flowIDSet {
		flowIDs = append(flowIDs, k)
	}
	sort.Strings(flowIDs)

	for _, flowID := range flowIDs {
		resolved, err := r.ResolveFlow(flowID)
		if err != nil || resolved == nil {
			continue
		}
		provider, ok := resolved.(flows.SlashCommandProvider)
		if !ok {
			continue
		}
		for _, customCmd := range provider.SlashCommands() {
			if customCmd.ID == "" {
				customCmd.ID = "flow:" + flowID
			}
			if customCmd.FlowOverride == "" {
				customCmd.FlowOverride = flowID
			}
			out.Register(customCmd)
		}
	}

	if hasCfg {
		for _, sc := range cfg.Shortcuts {
			rawSlug := strings.TrimSpace(sc.Slash)
			if rawSlug == "" {
				rawSlug = strings.TrimSpace(sc.ID)
			}
			if rawSlug == "" {
				rawSlug = strings.TrimSpace(sc.Label)
			}
			slash := flows.NormalizeSlashToken(rawSlug)
			if slash == "" {
				continue
			}

			var aliases []string
			if labelSlug := flows.NormalizeSlashToken(sc.Label); labelSlug != "" && labelSlug != slash && !strings.Contains(strings.TrimPrefix(labelSlug, "/"), "-") {
				aliases = append(aliases, labelSlug)
			}

			flowKey := strings.TrimSpace(sc.Flow)
			flowOverride := ""
			if flowKey != "" && !strings.EqualFold(flowKey, "auto") {
				if parsed := flows.ParseEscalationFlow(flowKey); parsed != flows.EscalationFlowUnspecified {
					flowOverride = parsed.TargetFlowName()
				} else {
					flowOverride = flowKey
				}
			}

			var gateFn func(flows.SlashGateContext) bool
			switch flowOverride {
			case "guided_epic":
				gateFn = func(ctx flows.SlashGateContext) bool { return ctx.AllowGuidedEpic }
			case "epic":
				gateFn = func(ctx flows.SlashGateContext) bool { return ctx.AllowAgenticEpic }
			}

			desc := strings.TrimSpace(sc.Description)
			if desc == "" {
				desc = strings.TrimSpace(sc.Prompt)
			}

			out.Register(flows.SlashCommand{
				ID:           "shortcut:" + sc.ID,
				Slash:        slash,
				Aliases:      aliases,
				Label:        sc.Label,
				Description:  desc,
				Placeholder:  "Add extra context, target files, or constraints... (optional)",
				Kind:         flows.SlashKindTemplate,
				RoleOverride: strings.TrimSpace(sc.Role),
				FlowOverride: flowOverride,
				Prompt:       sc.Prompt,
				IsEnabled:    gateFn,
			})
		}
	}

	return out
}