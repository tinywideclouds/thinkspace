package thinkstate_test

import (
	"context"
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"gopkg.in/yaml.v3"
)

func TestVerifyLevel_StrictByDefaultCommandFilteringChallengePeekAndContext(t *testing.T) {
	rawYAML := `
name: typescript
driver: plugin
runtime: container
toolchain:
  marker_files:
    - "tsconfig.json"
  requirements:
    - id: "node"
      name: "Node.js"
      check_cmd: "node --version"
    - id: "vitest"
      name: "Vitest"
      check_cmd: "vitest --version"
      required_for: "full"
  pre_verify:
    - cmd: "npm ci --ignore-scripts"
  verify:
    - cmd: "npx tsc --noEmit --pretty false"
      safe_local: true
    - cmd: "npx vitest run"
challenge:
  enabled: true
  verify:
    - cmd: "npx tsc --noEmit --pretty false"
      safe_local: true
    - cmd: "npx vitest run"
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	cfg.ApplyDefaults()

	if !cfg.HasToolchain() || !cfg.SupportsContainerRuntime() {
		t.Fatalf("expected HasToolchain=true and SupportsContainerRuntime=true")
	}

	// Unspecified local_verify defaults strictly to VerifyLevelSafe for toolchain ThinkStates.
	if got := cfg.EffectiveDefaultLocalVerify(); got != thinkstate.VerifyLevelSafe {
		t.Errorf("expected strict default EffectiveDefaultLocalVerify() == 'safe', got %q", got)
	}

	// Unspecified required_for on requirements defaults strictly to VerifyLevelSafe.
	if cfg.Toolchain.Requirements[0].EffectiveRequiredFor() != thinkstate.VerifyLevelSafe {
		t.Errorf("expected omitted required_for on 'node' to default to 'safe', got %q", cfg.Toolchain.Requirements[0].EffectiveRequiredFor())
	}
	if cfg.Toolchain.Requirements[1].EffectiveRequiredFor() != thinkstate.VerifyLevelFull {
		t.Errorf("expected explicit required_for on 'vitest' to be 'full', got %q", cfg.Toolchain.Requirements[1].EffectiveRequiredFor())
	}

	// SAFE mode runs ONLY commands explicitly tagged safe_local: true; untrusted commands fail closed into skipped!
	safeActive, safeSkipped := cfg.CommandsForLevel(thinkstate.VerifyLevelSafe)
	if !slices.Equal(safeActive, []string{"npx tsc --noEmit --pretty false"}) {
		t.Errorf("expected safe active commands ['npx tsc --noEmit --pretty false'], got %v", safeActive)
	}
	if !slices.Equal(safeSkipped, []string{"npm ci --ignore-scripts", "npx vitest run"}) {
		t.Errorf("expected untrusted commands skipped in safe mode, got %v", safeSkipped)
	}

	// Unspecified level passed to FilterVerifyCommands also fails closed to SAFE.
	unspecActive, unspecSkipped := cfg.CommandsForLevel(thinkstate.VerifyLevelUnspecified)
	if !slices.Equal(unspecActive, safeActive) || !slices.Equal(unspecSkipped, safeSkipped) {
		t.Errorf("expected unspecified level to fail closed to SAFE, got active=%v skipped=%v", unspecActive, unspecSkipped)
	}

	// NONE (Draft) mode skips every command cleanly.
	noneActive, noneSkipped := cfg.CommandsForLevel(thinkstate.VerifyLevelNone)
	if len(noneActive) != 0 || len(noneSkipped) != 3 {
		t.Errorf("expected NONE mode to run 0 commands and skip all 3, got active=%v skipped=%v", noneActive, noneSkipped)
	}

	// FULL mode runs every command.
	fullActive, fullSkipped := cfg.CommandsForLevel(thinkstate.VerifyLevelFull)
	if len(fullActive) != 3 || len(fullSkipped) != 0 {
		t.Errorf("expected FULL mode to run all 3 commands, got active=%v skipped=%v", fullActive, fullSkipped)
	}

	// Challenge peek across levels:
	if cfg.Challenge.CanRunAtLevel(thinkstate.VerifyLevelNone) {
		t.Errorf("expected CanRunAtLevel(NONE) == false")
	}
	if cfg.Challenge.CanRunAtLevel(thinkstate.VerifyLevelSafe) {
		t.Errorf("expected CanRunAtLevel(SAFE) == false when challenge includes untrusted vitest command")
	}
	if !cfg.Challenge.CanRunAtLevel(thinkstate.VerifyLevelFull) {
		t.Errorf("expected CanRunAtLevel(FULL) == true")
	}

	// Non-toolchain ThinkState (e.g. concept) has HasToolchain=false and VerifyLevelUnspecified.
	var conceptCfg thinkstate.Config
	if err := yaml.Unmarshal([]byte("name: concept\n"), &conceptCfg); err != nil {
		t.Fatalf("yaml.Unmarshal(concept) failed: %v", err)
	}
	conceptCfg.ApplyDefaults()
	if conceptCfg.HasToolchain() || conceptCfg.EffectiveDefaultLocalVerify() != thinkstate.VerifyLevelUnspecified {
		t.Errorf("expected non-toolchain concept config to report HasToolchain=false and VerifyLevelUnspecified")
	}

	// Context helpers:
	safeCtx := thinkstate.WithVerifyLevel(context.Background(), thinkstate.VerifyLevelSafe)
	if got := thinkstate.EffectiveVerifyLevel(safeCtx); got != thinkstate.VerifyLevelSafe {
		t.Errorf("expected EffectiveVerifyLevel(safeCtx) == 'safe', got %q", got)
	}
	if got := thinkstate.EffectiveVerifyLevel(context.Background()); got != thinkstate.VerifyLevelFull {
		t.Errorf("expected undecorated background context to default to VerifyLevelFull, got %q", got)
	}
}