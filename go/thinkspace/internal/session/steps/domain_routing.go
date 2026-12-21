package steps

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// RepoMountsProvider is optionally implemented by SessionState (such as ChatSession)
// to expose mounted repository -> ThinkState mappings for polyglot task routing.
type RepoMountsProvider interface {
	RepoMounts() []workbench.RepoMount
}

func resolveSessionRepoMounts(session SessionState) []workbench.RepoMount {
	if provider, ok := session.(RepoMountsProvider); ok {
		return provider.RepoMounts()
	}
	return nil
}

func inferThinkStateFromPath(slashPath string, mounts []workbench.RepoMount) (mountName string, thinkStateName string) {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(slashPath)))
	if clean == "" || clean == "." {
		return "", ""
	}
	for _, m := range mounts {
		repo := strings.TrimSpace(m.Name)
		ts := strings.TrimSpace(m.ThinkState)
		if repo == "" || ts == "" {
			continue
		}
		if clean == repo || strings.HasPrefix(clean, repo+"/") {
			return repo, ts
		}
	}
	return "", ""
}

// ResolveTaskDomain enforces that a single SubAgentTask belongs to exactly ONE ThinkState
// (never mixing files across distinct language/plugin repositories in one worker invocation)
// and resolves its ThinkState implementation and ConfigProvenance from effectiveRegistry.
func ResolveTaskDomain(
	effectiveRegistry *config.Registry,
	defaultThinkState string,
	mounts []workbench.RepoMount,
	task flows.SubAgentTask,
) (resolvedName string, space thinkstate.ThinkState, prov config.ConfigProvenance, err error) {
	if effectiveRegistry == nil {
		return "", nil, config.ConfigProvenance{}, fmt.Errorf("configuration registry is nil")
	}

	explicit := strings.TrimSpace(task.ThinkState)
	var inferredState string
	var inferredMount string

	for _, rawPath := range task.TargetFiles {
		mountName, pathState := inferThinkStateFromPath(rawPath, mounts)
		if pathState == "" {
			continue
		}
		if explicit != "" && pathState != explicit {
			return "", nil, config.ConfigProvenance{}, fmt.Errorf(
				"domain boundary violation on task %q: explicit think_state %q conflicts with file %q in mounted repo %q (%s); split cross-language changes into separate tasks",
				task.AgentID, explicit, rawPath, mountName, pathState,
			)
		}
		if inferredState == "" {
			inferredState = pathState
			inferredMount = mountName
		} else if inferredState != pathState {
			return "", nil, config.ConfigProvenance{}, fmt.Errorf(
				"domain boundary violation on task %q: target_files mix multiple ThinkStates (%s in %q vs %s in %q); a single worker task must target one language/plugin only",
				task.AgentID, inferredState, inferredMount, pathState, mountName,
			)
		}
	}

	resolvedName = explicit
	if resolvedName == "" {
		resolvedName = inferredState
	}
	if resolvedName == "" {
		resolvedName = strings.TrimSpace(defaultThinkState)
	}

	space, exists := effectiveRegistry.GetThinkState(resolvedName)
	if !exists || space == nil {
		return "", nil, config.ConfigProvenance{}, fmt.Errorf("think state configuration not found: %s", resolvedName)
	}
	prov, _ = effectiveRegistry.GetProvenance(resolvedName)
	return resolvedName, space, prov, nil
}
