package plugin

import (
	"context"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ThinkStateConfigLookup abstracts config.Registry lookup without creating a package cycle.
type ThinkStateConfigLookup interface {
	GetConfig(id string) (thinkstate.Config, bool)
}

// ResolveSpaceContainerRequirement determines whether spaceID should route workbench operations
// through a containerized workbench-server or execute directly on the local host disk.
//
// Precedence:
//  1. Explicit SpaceState.Runtime == "local"     -> always local (zero Docker required).
//  2. Explicit SpaceState.Runtime == "container" -> always containerized.
//  3. SpaceState.Runtime == "" (unset)           -> containerized if any active/mounted/initialized
//     ThinkState in the space defaults to runtime: "container".
func ResolveSpaceContainerRequirement(
	ctx context.Context,
	spaceID string,
	lookup ThinkStateConfigLookup,
	sm *thinkspace.ServiceManager,
) (needsContainer bool, explicitWBEndpoint string) {
	if strings.TrimSpace(spaceID) == "" || sm == nil || lookup == nil {
		return false, ""
	}

	seen := make(map[string]bool)
	var thinkStates []string
	addState := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			thinkStates = append(thinkStates, trimmed)
		}
	}

	var explicitRuntime thinkstate.Runtime
	if state, err := sm.GetSpaceState(spaceID); err == nil {
		explicitRuntime = state.NormalizedRuntime()
		addState(state.ThinkState)
		for _, r := range state.Repos {
			addState(r.ThinkState)
		}
	}

	if explicitRuntime == thinkstate.RuntimeLocal {
		return false, ""
	}

	if chats, err := sm.ListChats(ctx, spaceID); err == nil {
		for _, ch := range chats {
			addState(ch.ActiveThinkState)
			for _, initTS := range ch.InitializedThinkStates {
				addState(initTS)
			}
		}
	}

	for _, tsID := range thinkStates {
		if cfg, ok := lookup.GetConfig(tsID); ok {
			if explicitRuntime == thinkstate.RuntimeContainer {
				return true, cfg.Plugin.WorkbenchEndpoint
			}
			if cfg.EffectiveRuntime() == thinkstate.RuntimeContainer {
				return true, cfg.Plugin.WorkbenchEndpoint
			}
		}
	}

	if explicitRuntime == thinkstate.RuntimeContainer {
		return true, ""
	}
	return false, ""
}
