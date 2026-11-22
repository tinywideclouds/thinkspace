package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

// ThinkStateFactory instantiates a concrete thinkstate.ThinkState from its parsed YAML Config.
type ThinkStateFactory func(cfg thinkstate.Config) thinkstate.ThinkState

type Registry struct {
	mu                          sync.RWMutex
	factories                   map[string]ThinkStateFactory
	thinkStates                 map[string]thinkstate.ThinkState
	configs                     map[string]thinkstate.Config
	flows                       map[string]yaml.Node
	core                        map[string]yaml.Node
	availableThinkStatesSummary string
}

func NewRegistry() *Registry {
	r := &Registry{
		factories:   make(map[string]ThinkStateFactory),
		thinkStates: make(map[string]thinkstate.ThinkState),
		configs:     make(map[string]thinkstate.Config),
		flows:       make(map[string]yaml.Node),
		core:        make(map[string]yaml.Node),
	}
	r.factories["golang"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return golang.New(cfg) }
	r.factories["concept"] = func(cfg thinkstate.Config) thinkstate.ThinkState { return concept.New(cfg) }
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

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}

		// io/fs requires forward slashes on all platforms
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

		for k, v := range parsed.ThinkStates {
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
		for k, v := range parsed.Flows {
			r.flows[k] = v
		}
		for k, v := range parsed.Core {
			r.core[k] = v
		}
	}

	r.thinkStatesSummaries()

	return errors.Join(loadErrs...)
}

// thinkStatesSummaries builds the markdown summary string exactly once.
// Caller MUST hold r.mu (Write Lock).
func (r *Registry) thinkStatesSummaries() {
	var keys []string
	for k := range r.configs {
		keys = append(keys, k)
	}
	sort.Strings(keys) // Ensure deterministic output

	var summaryBuilder strings.Builder
	for _, k := range keys {
		if k == "intake" {
			continue // Do not present intake as a transition target to itself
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
	r.configs[id] = cfg
	r.thinkStatesSummaries()
}
