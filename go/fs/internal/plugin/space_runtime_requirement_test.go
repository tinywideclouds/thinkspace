package plugin_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mapConfigLookup map[string]thinkstate.Config

func (m mapConfigLookup) GetConfig(id string) (thinkstate.Config, bool) {
	c, ok := m[id]
	return c, ok
}

func TestResolveSpaceContainerRequirement_HonorsLocalOverrideAndContainerDefault(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	sm := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)

	lookup := mapConfigLookup{
		"intake": {
			Name:    "intake",
			Runtime: thinkstate.RuntimeLocal,
		},
		"python": {
			Name:    "python",
			Driver:  "plugin",
			Runtime: thinkstate.RuntimeContainer,
			Plugin:  thinkstate.PluginConfig{WorkbenchEndpoint: "127.0.0.1:50051"},
		},
	}

	// 1. Default unset SpaceState.Runtime inherits "container" from python ThinkState
	_ = sm.UpdateSpaceState("jupyter-space", func(s *thinkspace.SpaceState) {
		s.ThinkState = "python"
	})
	needsDocker, wbEp := plugin.ResolveSpaceContainerRequirement(ctx, "jupyter-space", lookup, sm)
	if !needsDocker || wbEp != "127.0.0.1:50051" {
		t.Fatalf("expected jupyter-space to default to container mode, got needs=%v ep=%q", needsDocker, wbEp)
	}

	// 2. User chooses "local" (no Docker) for quick Python helpers -> overrides plugin's container default!
	_ = sm.UpdateSpaceState("local-helpers", func(s *thinkspace.SpaceState) {
		s.ThinkState = "python"
		s.Runtime = thinkstate.RuntimeLocal
	})
	needsDockerLocal, _ := plugin.ResolveSpaceContainerRequirement(ctx, "local-helpers", lookup, sm)
	if needsDockerLocal {
		t.Fatalf("expected SpaceState.Runtime='local' to disable Docker requirement even when plugin defaults to container")
	}

	// 3. User explicitly forces "container" on an otherwise local ThinkState
	_ = sm.UpdateSpaceState("forced-sandbox", func(s *thinkspace.SpaceState) {
		s.ThinkState = "intake"
		s.Runtime = thinkstate.RuntimeContainer
	})
	needsDockerForced, _ := plugin.ResolveSpaceContainerRequirement(ctx, "forced-sandbox", lookup, sm)
	if !needsDockerForced {
		t.Fatalf("expected SpaceState.Runtime='container' to enable containerized workbench")
	}
}
