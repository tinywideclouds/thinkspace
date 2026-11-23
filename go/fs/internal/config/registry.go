package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

// ThinkStateFactory instantiates a concrete thinkstate.ThinkState from its parsed YAML Config.
type ThinkStateFactory func(cfg thinkstate.Config) thinkstate.ThinkState

// FlowFactory instantiates a concrete flows.Flow from its raw YAML node and a child flow resolver.
type FlowFactory func(node yaml.Node, resolver flows.FlowResolver) (flows.Flow, error)

type Registry struct {
	mu                          sync.RWMutex
	factories                   map[string]ThinkStateFactory
	flowFactories               map[string]FlowFactory
	flowInstances               map[string]flows.Flow
	thinkStates                 map[string]thinkstate.ThinkState
	configs                     map[string]thinkstate.Config
	flows                       map[string]yaml.Node
	core                        map[string]yaml.Node
	models                      ModelsConfig
	availableThinkStatesSummary string
}

func NewRegistry() *Registry {
	r := &Registry{
		factories:     make(map[string]ThinkStateFactory),
		flowFactories: make(map[string]FlowFactory),
		flowInstances: make(map[string]flows.Flow),
		thinkStates:   make(map[string]thinkstate.ThinkState),
		configs:       make(map[string]thinkstate.Config),
		flows:         make(map[string]yaml.Node),
		core:          make(map[string]yaml.Node),
	}
	r.factories["golang"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return golang.New(cfg) }
	r.factories["concept"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return concept.New(cfg) }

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
	return r
}

// RegisterThinkStateFactory registers a constructor for a ThinkState driver name (such as "golang"
// or "concept") so custom YAML configs can declare `driver: <name>` without hardcoding switch cases.
func (r *Registry) RegisterThinkStateFactory(driver string, factory ThinkStateFactory) {
	key := strings.ToLower(strings.TrimSpace(driver))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[key] = factory
}

// RegisterFlowFactory registers a constructor for a Flow driver name (such as "fanout",
// "research", or "pipeline") so YAML flow definitions can declare `driver: <name>`.
func (r *Registry) RegisterFlowFactory(driver string, factory FlowFactory) {
	key := strings.ToLower(strings.TrimSpace(driver))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flowFactories[key] = factory
}

// RegisterFlow registers a pre-built flows.Flow instance by name (useful for programmatic flows or tests).
func (r *Registry) RegisterFlow(id string, flow flows.Flow) {
	key := strings.TrimSpace(id)
	if key == "" || flow == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flowInstances[key] = flow
}

// ResolveFlow resolves a flow by ID from either explicitly registered instances or loaded YAML
// definitions instantiated via their registered FlowFactory driver.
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
	return r.LoadFS(os.DirFS(dir), ".")
}

func (r *Registry) LoadFS(fsys fs.FS, dir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}

	var loadErrs []error
	pendingThinkStates := make(map[string]thinkstate.Config)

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
			r.core[k] = v
			if k == "models" {
				if decodeErr := v.Decode(&r.models); decodeErr != nil {
					loadErrs = append(loadErrs, fmt.Errorf("decoding models config: %w", decodeErr))
				}
			}
		}
		for k, v := range parsed.Flows {
			r.flows[k] = v
		}
		for k, v := range parsed.ThinkStates {
			pendingThinkStates[k] = v
		}
	}

	// Resolve model intentions after all core configs (including models.yaml) are loaded.
	for k, v := range pendingThinkStates {
		v.Roles.Manager.Model = r.models.Resolve(v.Roles.Manager.Model)
		v.Roles.Worker.Model = r.models.Resolve(v.Roles.Worker.Model)
		r.configs[k] = v

		driver := strings.ToLower(strings.TrimSpace(v.Driver))
		if driver == "" {
			driver = strings.ToLower(strings.TrimSpace(k))
		}

		if factory, ok := r.factories[driver]; ok {
			r.thinkStates[k] = factory(v)
		} else {
			r.thinkStates[k] = generic.New(v)
		}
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

func (r *Registry) GetThinkState(id string) (thinkstate.ThinkState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	thinkState, ok := r.thinkStates[id]
	return thinkState, ok
}

func (r *Registry) GetConfig(id string) (thinkstate.Config, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cfg, ok := r.configs[id]
	return cfg, ok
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

func (r *Registry) GetAllThinkStates() map[string]thinkstate.Config {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make(map[string]thinkstate.Config)
	for k, v := range r.configs {
		res[k] = v
	}
	return res
}

func (r *Registry) RegisterThinkState(id string, state thinkstate.ThinkState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.thinkStates[id] = state
	r.thinkStatesSummaries()
}

func (r *Registry) RegisterConfig(id string, cfg thinkstate.Config) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg.Roles.Manager.Model = r.models.Resolve(cfg.Roles.Manager.Model)
	cfg.Roles.Worker.Model = r.models.Resolve(cfg.Roles.Worker.Model)
	r.configs[id] = cfg
	r.thinkStatesSummaries()
}
