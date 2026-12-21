package thinkspace_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestEvaluateScaffoldSpec_NonToolchainAndToolchainFallbackProfiles(t *testing.T) {
	ctx := context.Background()
	wsRoot := t.TempDir()

	// 1. Non-toolchain ThinkState (concept) produces HasToolchain=false and empty LocalProfiles.
	conceptCfg := thinkstate.Config{
		Name:                "concept",
		ScaffoldDirectories: []string{"docs"},
	}
	conceptCfg.ApplyDefaults()

	conceptSpec := thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:     wsRoot,
		SpaceID:           "editorial-space",
		SourceRoot:        "main",
		ThinkState:        "concept",
		BaseConfig:        conceptCfg,
		EffectiveConfig:   conceptCfg,
		DefaultConfigYAML: "concept:\n  version: 7\n",
	})
	if conceptSpec.HasToolchain || len(conceptSpec.LocalProfiles) != 0 || conceptSpec.Container.Supported {
		t.Fatalf("expected clean non-toolchain spec for concept, got %+v", conceptSpec)
	}
	if conceptSpec.RecommendedRuntime != thinkstate.RuntimeLocal || conceptSpec.RecommendedLocalVerify != thinkstate.VerifyLevelUnspecified {
		t.Errorf("unexpected recommended posture for concept: runtime=%q verify=%q", conceptSpec.RecommendedRuntime, conceptSpec.RecommendedLocalVerify)
	}

	// 2. Toolchain ThinkState (typescript) with Docker offline & missing vitest:
	// seed fake `tsc-probe` in main/node_modules/.bin so SAFE is ready while FULL is unready!
	mainDir := filepath.Join(wsRoot, "ts-space", thinkspace.WorkbenchLocation, "main")
	binDir := filepath.Join(mainDir, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(filepath.Join(binDir, "tsc-probe.cmd"), []byte("@echo off\r\necho Version 5.8.2\r\n"), 0755)
	} else {
		_ = os.WriteFile(filepath.Join(binDir, "tsc-probe"), []byte("#!/bin/sh\necho 'Version 5.8.2'\n"), 0755)
	}

	tsCfg := thinkstate.Config{
		Name:        "typescript",
		Driver:      "plugin",
		Runtime:     thinkstate.RuntimeContainer,
		LocalVerify: thinkstate.VerifyLevelSafe,
		Plugin:      thinkstate.PluginConfig{Image: "thinkspace/typescript-plugin:latest"},
		Toolchain: thinkstate.ToolchainConfig{
			Requirements: []thinkstate.ToolchainRequirement{
				{ID: "tsc", Name: "TypeScript", CheckCmd: "tsc-probe --version", RequiredFor: thinkstate.VerifyLevelSafe},
				{ID: "vitest", Name: "Vitest", CheckCmd: "missing-vitest-xyz --version", RequiredFor: thinkstate.VerifyLevelFull},
			},
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "npx tsc --noEmit", SafeLocal: true},
				{Cmd: "npx vitest run"},
			},
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled: true,
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "npx tsc --noEmit", SafeLocal: true},
				{Cmd: "npx vitest run"},
			},
		},
	}
	tsCfg.ApplyDefaults()

	// Case A: Docker daemon offline -> falls back to RecommendedRuntime=local, RecommendedLocalVerify=safe!
	offlineSpec := thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:      wsRoot,
		SpaceID:            "ts-space",
		SourceRoot:         "main",
		ThinkState:         "typescript",
		BaseConfig:         tsCfg,
		EffectiveConfig:    tsCfg,
		DefaultConfigYAML:  "typescript:\n  version: 3\n",
		SupportsChallenger: true,
		InspectContainer: func(context.Context, string, string, string, thinkstate.Config) thinkspace.ContainerRuntimeProfile {
			return thinkspace.ContainerRuntimeProfile{
				State: thinkspace.ContainerStateUnavailable,
				Ready: false,
				Requirements: []thinkstate.RequirementCheckResult{
					{ID: "docker", Name: "Docker Engine", Satisfied: false, Detail: "could not connect to Docker — is it running?"},
				},
			}
		},
	})

	if !offlineSpec.HasToolchain || len(offlineSpec.LocalProfiles) != 3 {
		t.Fatalf("expected 3 local profiles [none, safe, full], got %+v", offlineSpec.LocalProfiles)
	}
	if offlineSpec.RecommendedRuntime != thinkstate.RuntimeLocal || offlineSpec.RecommendedLocalVerify != thinkstate.VerifyLevelSafe {
		t.Errorf("expected offline Docker fallback to recommend local + safe, got runtime=%q verify=%q",
			offlineSpec.RecommendedRuntime, offlineSpec.RecommendedLocalVerify)
	}
	// NONE: ready=true, 0 active commands; SAFE: ready=true, 1 active, 1 skipped, challenge=false; FULL: ready=false, challenge=true.
	if !offlineSpec.LocalProfiles[0].Ready || len(offlineSpec.LocalProfiles[0].ActiveCommands) != 0 {
		t.Errorf("unexpected NONE profile: %+v", offlineSpec.LocalProfiles[0])
	}
	if !offlineSpec.LocalProfiles[1].Ready || offlineSpec.LocalProfiles[1].SupportsChallenge || len(offlineSpec.LocalProfiles[1].ActiveCommands) != 1 {
		t.Errorf("unexpected SAFE profile: %+v", offlineSpec.LocalProfiles[1])
	}
	if offlineSpec.LocalProfiles[2].Ready || !offlineSpec.LocalProfiles[2].SupportsChallenge {
		t.Errorf("unexpected FULL profile: %+v", offlineSpec.LocalProfiles[2])
	}

	// Case B: Docker daemon reachable (NEEDS_PROVISION) -> honors plugin's container preference!
	onlineSpec := thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:      wsRoot,
		SpaceID:            "ts-space",
		SourceRoot:         "main",
		ThinkState:         "typescript",
		BaseConfig:         tsCfg,
		EffectiveConfig:    tsCfg,
		DefaultConfigYAML:  "typescript:\n  version: 3\n",
		SupportsChallenger: true,
		InspectContainer: func(context.Context, string, string, string, thinkstate.Config) thinkspace.ContainerRuntimeProfile {
			return thinkspace.ContainerRuntimeProfile{
				State: thinkspace.ContainerStateNeedsProvision,
				Ready: true,
				Requirements: []thinkstate.RequirementCheckResult{
					{ID: "docker", Name: "Docker Engine", Satisfied: true, Detail: "Docker API v1.51"},
				},
			}
		},
	})
	if onlineSpec.RecommendedRuntime != thinkstate.RuntimeContainer || !onlineSpec.Container.SupportsChallenge {
		t.Errorf("expected reachable Docker to recommend container runtime with challenge support, got %+v", onlineSpec)
	}
}