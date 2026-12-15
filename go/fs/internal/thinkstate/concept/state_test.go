package concept_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestConceptState_InterfaceContractsInitializeAndModelPatcher(t *testing.T) {
	ctx := context.Background()
	cfg := thinkstate.Config{
		Name:                "concept",
		ScaffoldDirectories: []string{"docs", "notes"},
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeChange: thinkstate.ToolProposeChangeConfig{Description: "propose"},
					QueryLens:     thinkstate.ToolQueryLensConfig{Description: "query"},
					CreateDigest:  thinkstate.ToolCreateDigestConfig{Description: "digest"},
				},
			},
			Worker: thinkstate.WorkerConfig{
				Model:               "gemini-4-hydrogen",
				PatchFormat:         thinkstate.PatchFormatSearchReplace,
				PatcherInstructions: "Default concept instructions",
				ModelPatcherInstructions: map[string]string{
					"custom-writer": "Custom writer instructions",
				},
			},
		},
	}

	space := concept.New(cfg)

	if space.Config().Name != "concept" {
		t.Errorf("Config() failed to return injected config")
	}
	if space.Verifier() == nil {
		t.Errorf("Verifier() returned nil")
	}
	if space.Mapbook() == nil {
		t.Errorf("Mapbook() returned nil")
	}
	if space.Patcher() == nil || space.Patcher().SystemInstructions() != "Default concept instructions" {
		t.Errorf("unexpected default Patcher(): %v", space.Patcher())
	}
	if ov := thinkstate.ResolvePatcher(space, "custom-writer"); ov == nil || ov.SystemInstructions() != "Custom writer instructions" {
		t.Errorf("expected model-specific patcher instructions, got %v", ov)
	}

	root := t.TempDir()
	ws := workbench.New(root)
	if err := space.Initialize(ctx, ws); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	for _, dir := range []string{"docs", "notes"} {
		if info, err := os.Stat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			t.Errorf("expected Initialize to scaffold %q: err=%v", dir, err)
		}
	}

	bundle := &cognition.ThinkBundle{}
	if err := space.EnrichBundle(ctx, bundle, thinkgraph.AttentionFocus{}, ws); err != nil {
		t.Errorf("expected EnrichBundle no-op to return nil, got %v", err)
	}
}
