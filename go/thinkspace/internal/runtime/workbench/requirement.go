package workbench

import (
	"context"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	domainthinkstate "github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ThinkStateConfigLookup abstracts config.Registry lookup without creating a package cycle.
type ThinkStateConfigLookup interface {
	GetConfig(id string) (domainthinkstate.Config, bool)
}

// ContainerSpaceID formats the single-segment container volume key sent over plugin/v1 gRPC
// for (spaceID, rootID). The primary "main" root uses spaceID directly for backwards compatibility,
// while secondary roots use "<spaceID>--<rootID>".
func ContainerSpaceID(spaceID string, rootID string) string {
	cleanSpace := strings.TrimSpace(spaceID)
	if cleanSpace == "" {
		return ""
	}
	normRoot := thinkspace.NormalizeSourceRootID(rootID)
	if normRoot == thinkspace.DefaultSourceRootID {
		return cleanSpace
	}
	return cleanSpace + "--" + normRoot
}

// ResolveSpaceContainerRequirement determines whether the default "main" SourceRoot of spaceID
// should route workbench operations through a containerized workbench-server or execute locally.
func ResolveSpaceContainerRequirement(
	ctx context.Context,
	spaceID string,
	lookup ThinkStateConfigLookup,
	sm *thinkspace.ServiceManager,
) (needsContainer bool, explicitWBEndpoint string) {
	return ResolveRootContainerRequirement(ctx, spaceID, thinkspace.DefaultSourceRootID, lookup, sm)
}

// ResolveRootContainerRequirement determines whether (spaceID, rootID) should route workbench
// operations through a containerized workbench-server or execute directly on the local host disk.
//
// Precedence:
//  1. Explicit SourceRoot.Runtime == "local"     -> local host execution (no Docker required).
//  2. Explicit SourceRoot.Runtime == "container" -> containerized workbench-server.
//  3. SourceRoot.Runtime == "" (unset)           -> containerized if any ThinkState bound to or
//     active on rootID defaults to runtime: "container".
func ResolveRootContainerRequirement(
	ctx context.Context,
	spaceID string,
	rootID string,
	lookup ThinkStateConfigLookup,
	sm *thinkspace.ServiceManager,
) (needsContainer bool, explicitWBEndpoint string) {
	if strings.TrimSpace(spaceID) == "" || sm == nil || lookup == nil {
		return false, ""
	}

	normRoot := thinkspace.NormalizeSourceRootID(rootID)
	seen := make(map[string]bool)
	var thinkStates []string
	addState := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			thinkStates = append(thinkStates, trimmed)
		}
	}

	var explicitRuntime domainthinkstate.Runtime
	if state, err := sm.GetSpaceState(spaceID); err == nil {
		root := state.EffectiveRoot(normRoot)
		explicitRuntime = root.NormalizedRuntime()
		for _, ts := range root.ThinkStates {
			addState(ts)
		}
		if normRoot == thinkspace.DefaultSourceRootID {
			addState(state.ThinkState)
		}
	}

	if explicitRuntime == domainthinkstate.RuntimeLocal {
		return false, ""
	}

	if chats, err := sm.ListChats(ctx, spaceID); err == nil {
		for _, ch := range chats {
			if ch.EffectiveSourceRoot() != normRoot {
				continue
			}
			addState(ch.ActiveThinkState)
			for _, initTS := range ch.InitializedThinkStates {
				addState(initTS)
			}
		}
	}

	for _, stateID := range thinkStates {
		if cfg, ok := lookup.GetConfig(stateID); ok {
			if explicitRuntime == domainthinkstate.RuntimeContainer {
				return true, cfg.Plugin.WorkbenchEndpoint
			}
			if cfg.EffectiveRuntime() == domainthinkstate.RuntimeContainer {
				return true, cfg.Plugin.WorkbenchEndpoint
			}
		}
	}

	if explicitRuntime == domainthinkstate.RuntimeContainer {
		return true, ""
	}
	return false, ""
}