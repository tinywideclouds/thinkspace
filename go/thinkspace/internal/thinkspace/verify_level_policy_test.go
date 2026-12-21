package thinkspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSpaceState_LocalVerifyPolicyOrthogonalToSourceRootRuntime(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	const spaceID = "polyglot-verify"

	tsCfg := thinkstate.Config{
		Name:    "typescript",
		Driver:  "plugin",
		Runtime: thinkstate.RuntimeContainer,
		Toolchain: thinkstate.ToolchainConfig{
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "npx tsc --noEmit", SafeLocal: true},
				{Cmd: "npx vitest run"},
			},
		},
	}
	tsCfg.ApplyDefaults()

	conceptCfg := thinkstate.Config{Name: "concept"}
	conceptCfg.ApplyDefaults()

	// 1. Containerized root ('docker-ui') always resolves EffectiveRootVerifyLevel == VerifyLevelFull
	// even if space.json persists local_verify: "none" or "safe" for host roots.
	_, err := mgr.UpdateRoot(spaceID, "docker-ui", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeContainer
		r.ThinkStates = []string{"typescript"}
	})
	if err != nil {
		t.Fatalf("UpdateRoot(docker-ui) failed: %v", err)
	}
	_, err = mgr.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"typescript", "concept"}
	})
	if err != nil {
		t.Fatalf("UpdateRoot(main) failed: %v", err)
	}

	st, err := mgr.GetSpaceState(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceState failed: %v", err)
	}

	// Unpersisted typescript on local 'main' defaults strictly to VerifyLevelSafe.
	if got := st.EffectiveRootVerifyLevel("main", "typescript", tsCfg); got != thinkstate.VerifyLevelSafe {
		t.Errorf("expected unpersisted local typescript verify level 'safe', got %q", got)
	}
	// Non-toolchain concept ThinkState stays out of space.json and returns VerifyLevelFull (no-op verifier).
	if got := st.EffectiveRootVerifyLevel("main", "concept", conceptCfg); got != thinkstate.VerifyLevelFull {
		t.Errorf("expected non-toolchain concept verify level 'full', got %q", got)
	}

	// 2. Persist Draft (VerifyLevelNone) for typescript -> affects local 'main' while 'docker-ui' stays VerifyLevelFull!
	if err := mgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.SetThinkStateLocalVerify("typescript", thinkstate.VerifyLevelNone)
	}); err != nil {
		t.Fatalf("UpdateSpaceState(VerifyLevelNone) failed: %v", err)
	}

	stAfter, err := mgr.GetSpaceState(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceState(after) failed: %v", err)
	}
	if got := stAfter.EffectiveRootVerifyLevel("main", "typescript", tsCfg); got != thinkstate.VerifyLevelNone {
		t.Errorf("expected local 'main' verify level 'none', got %q", got)
	}
	if got := stAfter.EffectiveRootVerifyLevel("docker-ui", "typescript", tsCfg); got != thinkstate.VerifyLevelFull {
		t.Errorf("expected containerized 'docker-ui' verify level 'full', got %q", got)
	}

	rawDisk, err := os.ReadFile(filepath.Join(baseRoot, spaceID, "space.json"))
	if err != nil {
		t.Fatalf("ReadFile(space.json) failed: %v", err)
	}
	if !strings.Contains(string(rawDisk), `"local_verify": "none"`) {
		t.Errorf("expected space.json to persist local_verify: 'none', got:\n%s", string(rawDisk))
	}
}