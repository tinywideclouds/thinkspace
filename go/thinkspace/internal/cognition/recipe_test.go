package cognition_test

import (
	"fmt"
	"reflect"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

type memBlobStore struct {
	blobs map[string]string
}

func newMemBlobStore() *memBlobStore {
	return &memBlobStore{blobs: make(map[string]string)}
}

func (m *memBlobStore) PutBlob(content string) (string, error) {
	if content == "" {
		return "", nil
	}
	sha := cognition.HashTextSHA256(content)
	m.blobs[sha] = content
	return sha, nil
}

func (m *memBlobStore) GetBlob(sha string) (string, error) {
	if sha == "" {
		return "", nil
	}
	v, ok := m.blobs[sha]
	if !ok {
		return "", fmt.Errorf("blob %s not found", sha)
	}
	return v, nil
}

func TestEstimateTextTokensAndHashTextSHA256(t *testing.T) {
	if got := cognition.EstimateTextTokens(""); got != 0 {
		t.Errorf("EstimateTextTokens(\"\") = %d, want 0", got)
	}
	if got := cognition.EstimateTextTokens("hi"); got != 1 {
		t.Errorf("EstimateTextTokens(\"hi\") = %d, want 1", got)
	}
	if got := cognition.EstimateTextTokens("12345678"); got != 2 {
		t.Errorf("EstimateTextTokens(\"12345678\") = %d, want 2", got)
	}

	if got := cognition.HashTextSHA256(""); got != "" {
		t.Errorf("HashTextSHA256(\"\") = %q, want empty", got)
	}
	h1 := cognition.HashTextSHA256("hello")
	h2 := cognition.HashTextSHA256("hello")
	if len(h1) != 64 || h1 != h2 {
		t.Errorf("expected deterministic 64-char hex sha256, got %q vs %q", h1, h2)
	}
}

func TestRecipe_NilBlobStoreGuards(t *testing.T) {
	if _, err := cognition.BuildRecipeFromBundle(nil, cognition.RecipeTurnMeta{}, cognition.ThinkBundle{}); err == nil {
		t.Errorf("expected error from BuildRecipeFromBundle with nil BlobStore")
	}
	if _, err := cognition.ReconstructBundleFromRecipe(nil, cognition.ContextRecipe{}); err == nil {
		t.Errorf("expected error from ReconstructBundleFromRecipe with nil BlobStore")
	}
}

func TestRecipe_SynthesizesCombinedLongTermFromPartitionAndStrategyPrecedence(t *testing.T) {
	blobs := newMemBlobStore()

	// Partitioned memory with empty LongTermMemory should synthesize LongTermSHAs + LongTermTokens
	// and fall back to bundle.ContextStrategy when meta.ContextStrategy is empty.
	bundle := cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: "Chat Advisor"},
		ContextStrategy: "short",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky invariant"},
			RecalledMemory: []string{"Tail recall"},
			Catalyst:       cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "Quick question"},
		},
	}

	rec, err := cognition.BuildRecipeFromBundle(blobs, cognition.RecipeTurnMeta{
		TargetNodeID: uuid.NewV7(),
		Role:         "chat",
		Model:        "gemini-4-neon",
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if rec.ContextStrategy != "short" {
		t.Errorf("expected fallback ContextStrategy 'short', got %q", rec.ContextStrategy)
	}
	if len(rec.LongTermSHAs) != 2 {
		t.Fatalf("expected 2 synthesized LongTermSHAs, got %d", len(rec.LongTermSHAs))
	}
	if rec.TokenSummary.LongTermTokens != rec.TokenSummary.StableMemoryTokens+rec.TokenSummary.RecalledTokens {
		t.Errorf("expected LongTermTokens (%d) == Stable (%d) + Recalled (%d)",
			rec.TokenSummary.LongTermTokens, rec.TokenSummary.StableMemoryTokens, rec.TokenSummary.RecalledTokens)
	}

	// Explicit meta.ContextStrategy overrides bundle.ContextStrategy.
	recOverride, err := cognition.BuildRecipeFromBundle(blobs, cognition.RecipeTurnMeta{
		TargetNodeID:    uuid.NewV7(),
		Role:            "chat",
		Model:           "gemini-4-neon",
		ContextStrategy: "long",
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle(override) failed: %v", err)
	}
	if recOverride.ContextStrategy != "long" {
		t.Errorf("expected meta.ContextStrategy 'long' to override bundle strategy, got %q", recOverride.ContextStrategy)
	}

	// Reconstructing a partitioned recipe whose LongTermSHAs is empty must still populate LongTermMemory.
	rec.LongTermSHAs = nil
	reconstructed, err := cognition.ReconstructBundleFromRecipe(blobs, rec)
	if err != nil {
		t.Fatalf("ReconstructBundleFromRecipe failed: %v", err)
	}
	wantCombined := []string{"Sticky invariant", "Tail recall"}
	if !reflect.DeepEqual(reconstructed.Trajectory.LongTermMemory, wantCombined) {
		t.Errorf("expected reconstructed LongTermMemory %v, got %v", wantCombined, reconstructed.Trajectory.LongTermMemory)
	}
}

func TestRecipe_RoundTripsIntentionAndTurnRouterProvenance(t *testing.T) {
	store := cognition.NewFileRecipeStore(t.TempDir())
	bundle := cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: "[FAST LOW-CONTEXT EXCHANGE]\nChat Advisor"},
		ContextStrategy: "short",
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "What is sync.Once?"},
		},
	}

	rec, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:     uuid.NewV7(),
		SubGraphName:     "main",
		Role:             "chat",
		Intention:        "quick_exchange",
		ModelFamily:      "gemini",
		Model:            "gemini-4-neon",
		Thinking:         "low",
		ContextStrategy:  "short",
		RouterMode:       "deterministic",
		RoutingReason:    "cold-cache standalone syntax query without workspace files",
		CacheAffinityHit: false,
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if err := store.SaveRecipe(rec); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	loaded, err := store.LoadRecipe(rec.ID.String())
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	if loaded.Intention != "quick_exchange" ||
		loaded.RouterMode != "deterministic" ||
		loaded.RoutingReason != "cold-cache standalone syntax query without workspace files" ||
		loaded.CacheAffinityHit {
		t.Errorf("unexpected persisted routing provenance: %+v", loaded)
	}
}