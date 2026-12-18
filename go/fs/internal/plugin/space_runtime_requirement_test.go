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

func TestResolveRootContainerRequirement_IsolatesLocalAndContainerPeerRoots(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	sm := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)

	lookup := mapConfigLookup{
		"golang": {
			Name:    "golang",
			Runtime: thinkstate.RuntimeLocal,
		},
		"typescript": {
			Name:    "typescript",
			Driver:  "plugin",
			Runtime: thinkstate.RuntimeContainer,
			Plugin:  thinkstate.PluginConfig{WorkbenchEndpoint: "127.0.0.1:50055"},
		},
	}

	const spaceID = "split-stack"
	_, err := sm.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"golang"}
	})
	if err != nil {
		t.Fatalf("UpdateRoot(main) failed: %v", err)
	}

	_, err = sm.CreateOrCloneRoot(ctx, spaceID, thinkspace.SourceRoot{
		ID:          "ng-ui",
		Name:        "Angular UI",
		ThinkStates: []string{"typescript"},
	})
	if err != nil {
		t.Fatalf("CreateOrCloneRoot(ng-ui) failed: %v", err)
	}

	if got := plugin.ContainerWorkbenchSpaceID(spaceID, "main"); got != "split-stack" {
		t.Errorf("expected main container space ID 'split-stack', got %q", got)
	}
	if got := plugin.ContainerWorkbenchSpaceID(spaceID, "ng-ui"); got != "split-stack--ng-ui" {
		t.Errorf("expected secondary root container space ID 'split-stack--ng-ui', got %q", got)
	}

	// Main root stays local even though sibling 'ng-ui' uses containerized TypeScript!
	mainNeedsDocker, _ := plugin.ResolveRootContainerRequirement(ctx, spaceID, "main", lookup, sm)
	if mainNeedsDocker {
		t.Errorf("expected 'main' root to remain local without requiring Docker")
	}

	// Sibling 'ng-ui' inherits container requirement from its bound 'typescript' ThinkState!
	uiNeedsDocker, uiEp := plugin.ResolveRootContainerRequirement(ctx, spaceID, "ng-ui", lookup, sm)
	if !uiNeedsDocker || uiEp != "127.0.0.1:50055" {
		t.Errorf("expected 'ng-ui' root to require container at 127.0.0.1:50055, got needs=%v ep=%q", uiNeedsDocker, uiEp)
	}

	// Explicitly switching 'ng-ui' to Safe Local / Local disables container requirement on 'ng-ui'
	_, _ = sm.UpdateRoot(spaceID, "ng-ui", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
	})
	uiNeedsAfterLocal, _ := plugin.ResolveRootContainerRequirement(ctx, spaceID, "ng-ui", lookup, sm)
	if uiNeedsAfterLocal {
		t.Errorf("expected explicit RuntimeLocal on 'ng-ui' to disable container requirement")
	}
}
