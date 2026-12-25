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

func TestFileRecipeStore_PartitionedStableAndRecalledMemoryAndCachedTokenMetrics(t *testing.T) {
	store := cognition.NewFileRecipeStore(t.TempDir())
	droppedDigest := uuid.NewV7()

	bundle := cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: "Architect"},
		ContextStrategy: "long",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Global invariant: standard net/http", "Sticky digest: Go 1.27"},
			RecalledMemory: []string{"[CONTEXT HORIZON METADATA]\nActive Topic Focus: auth\n", "Auth middleware notes"},
			LongTermMemory: []string{
				"Global invariant: standard net/http",
				"Sticky digest: Go 1.27",
				"[CONTEXT HORIZON METADATA]\nActive Topic Focus: auth\n",
				"Auth middleware notes",
			},
			Catalyst: cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "Add bearer middleware"},
		},
	}

	rec, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:     uuid.NewV7(),
		SubGraphName:     "main",
		Role:             "manager",
		ModelFamily:      "gemini",
		Model:            "gemini-4-carbon",
		Thinking:         "high",
		ContextStrategy:  "long",
		DroppedDigestIDs: []uuid.UUID{droppedDigest},
		PromptTokens:     6200,
		CachedTokens:     5100,
		ThoughtsTokens:   340,
		OutputTokens:     210,
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if rec.ContextStrategy != "long" || !rec.HasMemoryPartition {
		t.Fatalf("expected ContextStrategy='long' and HasMemoryPartition=true, got %+v", rec)
	}
	if rec.TokenSummary.CachedTokens != 5100 || rec.TokenSummary.ThoughtsTokens != 340 || rec.TokenSummary.StableMemoryTokens <= 0 || rec.TokenSummary.RecalledTokens <= 0 {
		t.Errorf("unexpected token summary on partitioned recipe: %+v", rec.TokenSummary)
	}
	if err := store.SaveRecipe(rec); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	loaded, err := store.LoadRecipe(rec.ID.String())
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	if len(loaded.DroppedDigestIDs) != 1 || loaded.DroppedDigestIDs[0] != droppedDigest {
		t.Errorf("expected DroppedDigestIDs round-trip, got %+v", loaded.DroppedDigestIDs)
	}

	reconstructed, err := cognition.ReconstructBundleFromRecipe(store, loaded)
	if err != nil {
		t.Fatalf("ReconstructBundleFromRecipe failed: %v", err)
	}
	if !reflect.DeepEqual(reconstructed, bundle) {
		t.Errorf("partitioned ThinkBundle mismatch after reconstruction:\ngot:  %+v\nwant: %+v", reconstructed, bundle)
	}
	if len(reconstructed.Trajectory.EffectiveStableMemory()) != 2 || len(reconstructed.Trajectory.EffectiveRecalledMemory()) != 2 {
		t.Errorf("unexpected EffectiveStableMemory / EffectiveRecalledMemory counts: %+v", reconstructed.Trajectory)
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