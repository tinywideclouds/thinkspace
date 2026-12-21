package thinkspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ContainerProfileState describes the readiness and alignment posture of a ThinkState's container runtime.
type ContainerProfileState string

const (
	ContainerStateUnspecified    ContainerProfileState = ""
	ContainerStateUnsupported    ContainerProfileState = "unsupported"
	ContainerStateUnavailable    ContainerProfileState = "unavailable"
	ContainerStateNeedsProvision ContainerProfileState = "needs_provision"
	ContainerStateReady          ContainerProfileState = "ready"
	ContainerStateMisaligned     ContainerProfileState = "misaligned"
)

// ContainerRuntimeProfile summarizes container availability, image metadata, and requirement checks.
type ContainerRuntimeProfile struct {
	Supported         bool
	State             ContainerProfileState
	Ready             bool
	Image             string
	SupportsChallenge bool
	Requirements      []thinkstate.RequirementCheckResult
	ActiveCommands    []string
}

// LocalVerifyProfile summarizes readiness, requirement checks, and command splits for a single LocalVerifyLevel.
type LocalVerifyProfile struct {
	Level             thinkstate.LocalVerifyLevel
	Ready             bool
	SupportsChallenge bool
	Requirements      []thinkstate.RequirementCheckResult
	ActiveCommands    []string
	SkippedCommands   []string
}

// ScaffoldSpec is the single unified domain model shared by both the WebSocket RequestScaffold gate
// and the REST /api/spaces/{space_id}/scaffold/{think_state} endpoints.
type ScaffoldSpec struct {
	SpaceID                string
	SourceRoot             string
	ThinkState             string
	HasToolchain           bool
	RecommendedRuntime     thinkstate.Runtime
	CurrentRootRuntime     thinkstate.Runtime
	RecommendedLocalVerify thinkstate.LocalVerifyLevel
	CurrentLocalVerify     thinkstate.LocalVerifyLevel
	ScaffoldDirectories    []string
	ConfigTargetPath       string
	ConfigExistsOnDisk     bool
	ConfigYAML             string
	DefaultConfigYAML      string
	Container              ContainerRuntimeProfile
	LocalProfiles          []LocalVerifyProfile
}

// ContainerInspector abstracts non-mutating Docker daemon & warm-container inspection
// so internal/thinkspace remains decoupled from internal/docker and internal/plugin.
type ContainerInspector func(
	ctx context.Context,
	spaceID string,
	rootID string,
	thinkStateID string,
	cfg thinkstate.Config,
) ContainerRuntimeProfile

// EvaluateScaffoldInput carries the resolved configuration inputs for EvaluateScaffoldSpec.
type EvaluateScaffoldInput struct {
	WorkspaceRoot      string
	SpaceID            string
	SourceRoot         string
	ThinkState         string
	BaseConfig         thinkstate.Config
	EffectiveConfig    thinkstate.Config
	DefaultConfigYAML  string
	SpaceState         SpaceState
	SupportsChallenger bool
	InspectContainer   ContainerInspector
}

// DefaultContainerImage resolves the explicit or conventional container image name for cfg.
func DefaultContainerImage(thinkStateID string, cfg thinkstate.Config) string {
	if explicit := strings.TrimSpace(cfg.Plugin.Image); explicit != "" {
		return explicit
	}
	name := strings.ToLower(strings.TrimSpace(cfg.Name))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(thinkStateID))
	}
	if name == "" {
		name = "generic"
	}
	return "thinkspace/" + name + "-plugin:latest"
}

// EvaluateScaffoldSpec computes the complete ScaffoldSpec for (SpaceID, SourceRoot, ThinkState),
// evaluating local host requirements across NONE/SAFE/FULL profiles and container readiness/alignment.
func EvaluateScaffoldSpec(ctx context.Context, in EvaluateScaffoldInput) ScaffoldSpec {
	normRoot := NormalizeSourceRootID(in.SourceRoot)
	tsID := strings.TrimSpace(in.ThinkState)
	effCfg := in.EffectiveConfig
	baseCfg := in.BaseConfig
	if baseCfg.Name == "" {
		baseCfg = effCfg
	}

	var diskPath string
	var existsOnDisk bool
	activeYAML := in.DefaultConfigYAML
	if strings.TrimSpace(in.WorkspaceRoot) != "" && strings.TrimSpace(in.SpaceID) != "" && tsID != "" {
		diskPath = filepath.Join(in.WorkspaceRoot, strings.TrimSpace(in.SpaceID), "chats", ConfigsLocation, tsID+".yaml")
		if rawDisk, err := os.ReadFile(diskPath); err == nil {
			existsOnDisk = true
			activeYAML = string(rawDisk)
		}
	}

	rootCfg := in.SpaceState.EffectiveRoot(normRoot)
	currentRootRuntime := rootCfg.NormalizedRuntime()
	hasToolchain := effCfg.HasToolchain()

	currentLocalVerify, _ := in.SpaceState.ThinkStateLocalVerify(tsID, effCfg.EffectiveDefaultLocalVerify())
	if hasToolchain && currentLocalVerify == thinkstate.VerifyLevelUnspecified {
		currentLocalVerify = thinkstate.VerifyLevelSafe
	}

	spec := ScaffoldSpec{
		SpaceID:             strings.TrimSpace(in.SpaceID),
		SourceRoot:          normRoot,
		ThinkState:          tsID,
		HasToolchain:        hasToolchain,
		CurrentRootRuntime:  currentRootRuntime,
		CurrentLocalVerify:  currentLocalVerify,
		ScaffoldDirectories: slices.Clone(effCfg.ScaffoldDirectories),
		ConfigTargetPath:    filepath.ToSlash(diskPath),
		ConfigExistsOnDisk:  existsOnDisk,
		ConfigYAML:          activeYAML,
		DefaultConfigYAML:   in.DefaultConfigYAML,
	}

	// 1. Evaluate Container Runtime Profile
	if !effCfg.SupportsContainerRuntime() {
		spec.Container = ContainerRuntimeProfile{
			Supported: false,
			State:     ContainerStateUnsupported,
			Ready:     false,
		}
	} else if in.InspectContainer != nil {
		prof := in.InspectContainer(ctx, spec.SpaceID, normRoot, tsID, effCfg)
		prof.Supported = true
		if prof.Image == "" {
			prof.Image = DefaultContainerImage(tsID, effCfg)
		}
		if len(prof.ActiveCommands) == 0 {
			activeCmds, _ := effCfg.CommandsForLevel(thinkstate.VerifyLevelFull)
			prof.ActiveCommands = activeCmds
		}
		prof.SupportsChallenge = in.SupportsChallenger && effCfg.Challenge.CanRunAtLevel(thinkstate.VerifyLevelFull)
		spec.Container = prof
	} else {
		activeCmds, _ := effCfg.CommandsForLevel(thinkstate.VerifyLevelFull)
		spec.Container = ContainerRuntimeProfile{
			Supported:         true,
			State:             ContainerStateUnavailable,
			Ready:             false,
			Image:             DefaultContainerImage(tsID, effCfg),
			SupportsChallenge: in.SupportsChallenger && effCfg.Challenge.CanRunAtLevel(thinkstate.VerifyLevelFull),
			Requirements: []thinkstate.RequirementCheckResult{
				{
					ID:          "docker",
					Name:        "Docker Engine",
					Satisfied:   false,
					Detail:      "Container runtime is not enabled on this server",
					InstallHint: "Start Docker Desktop or enable container support",
				},
			},
			ActiveCommands: activeCmds,
		}
	}

	// 2. Evaluate Local Verify Profiles (empty for non-toolchain ThinkStates such as concept/intake)
	var workDir string
	if strings.TrimSpace(in.WorkspaceRoot) != "" && strings.TrimSpace(in.SpaceID) != "" {
		workDir = filepath.Join(in.WorkspaceRoot, strings.TrimSpace(in.SpaceID), WorkbenchLocation, normRoot)
	}

	var safeReady, fullReady bool
	if hasToolchain {
		allLocalChecks := thinkstate.ProbeLocalRequirements(
			ctx,
			workDir,
			effCfg.Toolchain.Requirements,
			thinkstate.DefaultRequirementProbeTimeout,
		)

		for _, lvl := range []thinkstate.LocalVerifyLevel{
			thinkstate.VerifyLevelNone,
			thinkstate.VerifyLevelSafe,
			thinkstate.VerifyLevelFull,
		} {
			lvlReqs := thinkstate.FilterRequirementChecksForLevel(effCfg.Toolchain.Requirements, allLocalChecks, lvl)
			ready := thinkstate.AllRequirementsSatisfied(lvlReqs)
			activeCmds, skippedCmds := effCfg.CommandsForLevel(lvl)
			canChal := in.SupportsChallenger && effCfg.Challenge.CanRunAtLevel(lvl)

			if lvl == thinkstate.VerifyLevelSafe {
				safeReady = ready
			} else if lvl == thinkstate.VerifyLevelFull {
				fullReady = ready
			}

			spec.LocalProfiles = append(spec.LocalProfiles, LocalVerifyProfile{
				Level:             lvl,
				Ready:             ready,
				SupportsChallenge: canChal,
				Requirements:      lvlReqs,
				ActiveCommands:    activeCmds,
				SkippedCommands:   skippedCmds,
			})
		}
	}

	// 3. Compute Recommended Runtime & Recommended Local Verify Level
	if !hasToolchain {
		if currentRootRuntime != thinkstate.RuntimeUnspecified {
			spec.RecommendedRuntime = currentRootRuntime
		} else {
			spec.RecommendedRuntime = baseCfg.EffectiveRuntime()
		}
		spec.RecommendedLocalVerify = thinkstate.VerifyLevelUnspecified
		return spec
	}

	preferredLocal := effCfg.EffectiveDefaultLocalVerify()
	if persistedLvl, persisted := in.SpaceState.ThinkStateLocalVerify(tsID, preferredLocal); persisted && persistedLvl != thinkstate.VerifyLevelUnspecified {
		preferredLocal = persistedLvl
	}

	spec.RecommendedLocalVerify = chooseReadyLocalLevel(preferredLocal, safeReady, fullReady)

	containerUsable := spec.Container.Supported &&
		(spec.Container.State == ContainerStateReady || spec.Container.State == ContainerStateNeedsProvision)

	preferredRuntime := currentRootRuntime
	if preferredRuntime == thinkstate.RuntimeUnspecified {
		preferredRuntime = baseCfg.EffectiveRuntime()
	}

	if preferredRuntime == thinkstate.RuntimeContainer && containerUsable {
		spec.RecommendedRuntime = thinkstate.RuntimeContainer
	} else {
		spec.RecommendedRuntime = thinkstate.RuntimeLocal
	}

	return spec
}

func chooseReadyLocalLevel(
	preferred thinkstate.LocalVerifyLevel,
	safeReady bool,
	fullReady bool,
) thinkstate.LocalVerifyLevel {
	switch thinkstate.NormalizeVerifyLevel(preferred) {
	case thinkstate.VerifyLevelFull:
		if fullReady {
			return thinkstate.VerifyLevelFull
		}
		if safeReady {
			return thinkstate.VerifyLevelSafe
		}
		return thinkstate.VerifyLevelNone
	case thinkstate.VerifyLevelNone:
		return thinkstate.VerifyLevelNone
	default:
		if safeReady {
			return thinkstate.VerifyLevelSafe
		}
		return thinkstate.VerifyLevelNone
	}
}