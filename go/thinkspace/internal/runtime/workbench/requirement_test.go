package workbench_test

import (
	"context"
	"testing"

	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mapConfigLookup map[string]domainthinkstate.Config

func (m mapConfigLookup) GetConfig(id string) (domainthinkstate.Config, bool) {
	c, ok := m[id]
	return c, ok
}

func TestResolveSpaceAndRootContainerRequirement(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	sm := thinkspace.NewServiceManager(nil, baseRoot, func(string) domainwb.Versioner { return nil }, nil)

	lookup := mapConfigLookup{
		"intake": {
			Name:    "intake",
			Runtime: domainthinkstate.RuntimeLocal,
		},
		"golang": {
			Name:    "golang",
			Runtime: domainthinkstate.RuntimeLocal,
		},
		"typescript": {
			Name:    "typescript",
			Driver:  "plugin",
			Runtime: domainthinkstate.RuntimeContainer,
			Plugin:  domainthinkstate.PluginConfig{WorkbenchEndpoint: "127.0.0.1:50055"},
		},
	}

	const spaceID = "split-stack"
	_, err := sm.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = domainthinkstate.RuntimeLocal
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

	if got := rtworkbench.ContainerSpaceID(spaceID, "main"); got != "split-stack" {
		t.Errorf("expected main container space ID 'split-stack', got %q", got)
	}
	if got := rtworkbench.ContainerSpaceID(spaceID, "ng-ui"); got != "split-stack--ng-ui" {
		t.Errorf("expected secondary root container space ID 'split-stack--ng-ui', got %q", got)
	}

	if mainNeeds, _ := rtworkbench.ResolveSpaceContainerRequirement(ctx, spaceID, lookup, sm); mainNeeds {
		t.Errorf("expected 'main' root to remain local without requiring Docker")
	}

	uiNeeds, uiEp := rtworkbench.ResolveRootContainerRequirement(ctx, spaceID, "ng-ui", lookup, sm)
	if !uiNeeds || uiEp != "127.0.0.1:50055" {
		t.Errorf("expected 'ng-ui' root to require container at 127.0.0.1:50055, got needs=%v ep=%q", uiNeeds, uiEp)
	}

	_, _ = sm.UpdateRoot(spaceID, "ng-ui", func(r *thinkspace.SourceRoot) {
		r.Runtime = domainthinkstate.RuntimeLocal
	})
	if uiAfter, _ := rtworkbench.ResolveRootContainerRequirement(ctx, spaceID, "ng-ui", lookup, sm); uiAfter {
		t.Errorf("expected explicit RuntimeLocal on 'ng-ui' to disable container requirement")
	}
}