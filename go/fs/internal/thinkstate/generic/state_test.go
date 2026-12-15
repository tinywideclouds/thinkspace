package generic_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestGenericThinkState_VerifierSelectionMapbookPatcherAndInitialize(t *testing.T) {
	ctx := context.Background()

	// 1. Without Toolchain commands -> NoOpVerifier
	noopState := generic.New(thinkstate.Config{
		Name:                "intake",
		ScaffoldDirectories: []string{"docs"},
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{
				PatcherInstructions: "Generic patch rules",
			},
		},
	})
	if _, isNoOp := noopState.Verifier().(*generic.NoOpVerifier); !isNoOp {
		t.Errorf("expected *generic.NoOpVerifier when Toolchain is empty, got %T", noopState.Verifier())
	}

	// 2. With Toolchain commands -> CIVerifier
	ciState := generic.New(thinkstate.Config{
		Name:      "custom-ci",
		Toolchain: thinkstate.ToolchainConfig{Verify: []string{"echo ok"}},
	})
	if _, isCI := ciState.Verifier().(*generic.CIVerifier); !isCI {
		t.Errorf("expected *generic.CIVerifier when Toolchain.Verify is configured, got %T", ciState.Verifier())
	}

	// 3. Mapbook, Patcher, Initialize, EnrichBundle
	root := t.TempDir()
	ws := workbench.New(root)
	if err := noopState.Initialize(ctx, ws); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "docs")); err != nil || !info.IsDir() {
		t.Errorf("expected docs/ directory scaffolded: err=%v", err)
	}

	layers, err := noopState.Mapbook().GenerateLayers(ctx, ws)
	if err != nil || !strings.Contains(layers[thinkstate.LayerConceptual], "Generic ThinkState") {
		t.Errorf("unexpected generic mapbook layers: %+v (err=%v)", layers, err)
	}

	if p := noopState.Patcher(); p == nil || p.SystemInstructions() != "Generic patch rules" {
		t.Errorf("unexpected generic Patcher(): %v", p)
	}

	if err := noopState.EnrichBundle(ctx, &cognition.ThinkBundle{}, thinkgraph.AttentionFocus{}, ws); err != nil {
		t.Errorf("expected nil error from generic EnrichBundle, got %v", err)
	}
}
