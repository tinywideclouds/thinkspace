package cognition_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

func TestFileRecipeStore_DeduplicatesBlobsAndReconstructsBitForBit(t *testing.T) {
	ledgerDir := t.TempDir()
	store := cognition.NewFileRecipeStore(ledgerDir)

	targetNode1 := uuid.NewV7()
	targetNode2 := uuid.NewV7()
	catalystID := uuid.NewV7()
	rawConfigYAML := "golang:\n  version: 1\n  type: thinkstate\n"

	originalBundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona:               "You are the Go architecture manager.",
			FormattingConstraints: "Use AST JSON patches.",
		},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{
				"Structural": "Directory Tree:\n- src/\n  - src/main.go\n",
				"Conceptual": "Standard Go layout.",
			},
		},
		Trajectory: cognition.Trajectory{
			LongTermMemory: []string{"Sticky digest: Use standard library net/http."},
			WorkingMemory: []cognition.TrajectoryEvent{
				{ID: uuid.NewV7(), Role: "user", Content: "Let's scaffold the server."},
				{ID: uuid.NewV7(), Role: "model", Content: "Ready to scaffold."},
			},
			Catalyst: cognition.TrajectoryEvent{
				ID:      catalystID,
				Role:    "user",
				Content: "Add /healthz endpoint.",
			},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "package main\nfunc main() {}\n", TokenCount: 7},
		},
		ContextSources: []cognition.ContextSource{
			{
				Kind:        "wikipedia",
				Title:       "Epic of Gilgamesh",
				URL:         "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh",
				Description: "Epic poem from ancient Mesopotamia",
			},
		},
		ActiveTags: []string{"http", "golang"},
	}

	recipe1, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:   targetNode1,
		CatalystNodeID: catalystID,
		SubGraphName:   "main",
		Role:           "manager",
		ModelFamily:    "gemini",
		Model:          "gemini-4-carbon",
		Thinking:       "high",
		ThinkState:     "golang",
		ConfigScope:    "space",
		ConfigRawYAML:  rawConfigYAML,
		WorkbenchHeads: map[string]string{"workbench": "abc1234"},
		PrimaryFocus:   []string{"http"},
	}, originalBundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle(1) failed: %v", err)
	}
	if err := store.SaveRecipe(recipe1); err != nil {
		t.Fatalf("SaveRecipe(1) failed: %v", err)
	}

	secondBundle := originalBundle
	secondBundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
		ID:      uuid.NewV7(),
		Role:    "user",
		Content: "Now add graceful shutdown.",
	}
	recipe2, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:  targetNode2,
		SubGraphName:  "main",
		Role:          "manager",
		ModelFamily:   "gemini",
		Model:         "gemini-4-carbon",
		Thinking:      "high",
		ThinkState:    "golang",
		ConfigScope:   "space",
		ConfigRawYAML: rawConfigYAML,
	}, secondBundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle(2) failed: %v", err)
	}
	if err := store.SaveRecipe(recipe2); err != nil {
		t.Fatalf("SaveRecipe(2) failed: %v", err)
	}

	if recipe1.PersonaBlobSHA != recipe2.PersonaBlobSHA || recipe1.ConfigBlobSHA != recipe2.ConfigBlobSHA {
		t.Errorf("expected identical PersonaBlobSHA and ConfigBlobSHA across turns")
	}

	blobEntries, err := os.ReadDir(filepath.Join(ledgerDir, "blobs"))
	if err != nil {
		t.Fatalf("ReadDir(blobs) failed: %v", err)
	}
	// Unique blobs: Config(1) + Persona(1) + Format(1) + Mapbook(2) + LTM(1) + WM(2) + Catalyst1(1) + File(1) + Catalyst2(1) = 11
	if len(blobEntries) != 11 {
		t.Errorf("expected exactly 11 deduplicated blobs across 2 turns, got %d", len(blobEntries))
	}

	loaded, err := store.LoadRecipe(recipe1.ID.String())
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	if loaded.ConfigScope != "space" || loaded.ConfigBlobSHA == "" {
		t.Errorf("expected persisted ConfigScope='space' and non-empty ConfigBlobSHA, got %+v", loaded)
	}
	if loaded.ModelFamily != "gemini" || loaded.Model != "gemini-4-carbon" || loaded.Thinking != "high" {
		t.Errorf("expected persisted ModelFamily='gemini', Model='gemini-4-carbon', Thinking='high', got %+v", loaded)
	}

	reconstructed, err := cognition.ReconstructBundleFromRecipe(store, loaded)
	if err != nil {
		t.Fatalf("ReconstructBundleFromRecipe failed: %v", err)
	}

	if !reflect.DeepEqual(reconstructed, originalBundle) {
		t.Errorf("reconstructed ThinkBundle did not match original bit-for-bit:\ngot:  %+v\nwant: %+v", reconstructed, originalBundle)
	}

	nodeRecipes, err := store.ListRecipesForNode(targetNode1)
	if err != nil || len(nodeRecipes) != 1 || nodeRecipes[0].ID != recipe1.ID {
		t.Errorf("expected ListRecipesForNode to return recipe1, got %+v (err=%v)", nodeRecipes, err)
	}

	if _, err := store.LoadRecipe("../bad"); err == nil {
		t.Errorf("expected LoadRecipe to reject path traversal")
	}
	if _, err := store.GetBlob("../bad"); err == nil {
		t.Errorf("expected GetBlob to reject non-SHA256 key")
	}
}

func TestFileRecipeStore_RoundTripsInTurnToolExchangesAndThoughtSignaturesBitForBit(t *testing.T) {
	store := cognition.NewFileRecipeStore(t.TempDir())
	bundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "Architect"},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "Inspect and plan"},
			InTurnEvents: []cognition.TrajectoryEvent{
				{
					Role:    "model",
					Content: "ToolCall inspect_workspace({\"paths\":[\"docs\"]})",
					ToolCall: &cognition.ToolCallRecord{
						ID:               "call-1",
						Name:             "inspect_workspace",
						Args:             map[string]any{"paths": []any{"docs"}},
						ThoughtSignature: []byte("encrypted-sig-bytes"),
					},
				},
				{
					Role:    "user",
					Content: "Found docs/spec.md",
					ToolResponse: &cognition.ToolResponseRecord{
						ID:     "call-1",
						Name:   "inspect_workspace",
						Output: "Found docs/spec.md",
					},
				},
			},
		},
	}

	rec, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID: uuid.NewV7(),
		SubGraphName: "main",
		Role:         "manager",
		Model:        "gemini-4-carbon",
		Iteration:    1,
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if rec.TokenSummary.InTurnTokens <= 0 {
		t.Errorf("expected positive InTurnTokens in RecipeTokenSummary, got %+v", rec.TokenSummary)
	}
	if err := store.SaveRecipe(rec); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	loaded, err := store.LoadRecipe(rec.ID.String())
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	reconstructed, err := cognition.ReconstructBundleFromRecipe(store, loaded)
	if err != nil {
		t.Fatalf("ReconstructBundleFromRecipe failed: %v", err)
	}
	if !reflect.DeepEqual(reconstructed.Trajectory.InTurnEvents, bundle.Trajectory.InTurnEvents) {
		t.Errorf("InTurnEvents mismatch after recipe reconstruction:\ngot:  %+v\nwant: %+v",
			reconstructed.Trajectory.InTurnEvents, bundle.Trajectory.InTurnEvents)
	}
}

func TestComputeContextDelta_DetectsDriftAcrossAllSections(t *testing.T) {
	asSent := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "Old persona"},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{"Structural": "tree v1"},
		},
		Trajectory: cognition.Trajectory{
			LongTermMemory: []string{"Digest A"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Turn 1"},
				{Role: "model", Content: "Reply 1"},
			},
			Catalyst: cognition.TrajectoryEvent{Role: "user", Content: "Build API"},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "v1", TokenCount: 10},
			{Path: "src/legacy.go", Content: "old", TokenCount: 8},
		},
	}

	sameDelta := cognition.ComputeContextDelta(asSent, asSent)
	if !sameDelta.Identical || sameDelta.TokenDelta != 0 {
		t.Fatalf("expected Identical=true and TokenDelta=0, got %+v", sameDelta)
	}

	cognition.ApplyConfigProvenanceDelta(&sameDelta, "space", "sha-a", "chat", "sha-b")
	if !sameDelta.ConfigChanged || sameDelta.Identical {
		t.Errorf("expected ConfigChanged=true and Identical=false when YAML tier/hash changed")
	}

	asNow := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "New persona"},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{"Structural": "tree v2"},
		},
		Trajectory: cognition.Trajectory{
			LongTermMemory: []string{"Digest A", "Digest B (compressed Turn 1)"},
			WorkingMemory:  []cognition.TrajectoryEvent{},
			Catalyst:       cognition.TrajectoryEvent{Role: "user", Content: "Build REST API v2"},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "v2 updated", TokenCount: 25},
			{Path: "src/router.go", Content: "new router", TokenCount: 15},
		},
	}

	diff := cognition.ComputeContextDelta(asSent, asNow)
	if diff.Identical {
		t.Fatalf("expected Identical=false")
	}
	if !diff.PersonaChanged || !diff.WorkingMemoryChanged || !diff.CatalystChanged {
		t.Errorf("expected persona, working memory, and catalyst changes to be flagged: %+v", diff)
	}
	if len(diff.ChangedMapbookLayers) != 1 || diff.ChangedMapbookLayers[0] != "Structural" {
		t.Errorf("expected Structural layer change, got %v", diff.ChangedMapbookLayers)
	}
	if diff.AddedLongTermCount != 1 || diff.RemovedLongTermCount != 0 {
		t.Errorf("expected +1/-0 LTM delta, got +%d/-%d", diff.AddedLongTermCount, diff.RemovedLongTermCount)
	}
	if len(diff.FileDeltas) != 3 {
		t.Fatalf("expected 3 file deltas (legacy removed, main modified, router added), got %+v", diff.FileDeltas)
	}
}
