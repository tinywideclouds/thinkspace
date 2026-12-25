package facade_test

import (
	"testing"
	"time"

	"uuid"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

func TestRESTRecipesCodecs_SentComparisonListCachedMetricsAndRoutingProvenance(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	catalystID := uuid.NewV7()
	rec := cognition.ContextRecipe{
		ID:               uuid.NewV7(),
		TargetNodeID:     uuid.NewV7(),
		CatalystNodeID:   catalystID,
		SubGraphName:     "main",
		Role:             "manager",
		Intention:        "architect",
		Model:            "gemini-4-carbon",
		Thinking:         "high",
		ContextStrategy:  "long",
		RouterMode:       "deterministic",
		RoutingReason:    "warm workspace prefix active",
		CacheAffinityHit: true,
		ThinkState:       "golang",
		ConfigScope:      "space",
		DroppedDigestIDs: []uuid.UUID{uuid.NewV7()},
		CreatedAt:        time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
		TokenSummary: cognition.RecipeTokenSummary{
			StableMemoryTokens: 120,
			RecalledTokens:     240,
			LongTermTokens:     360,
			PromptTokens:       6100,
			CachedTokens:       4900,
			ThoughtsTokens:     180,
			OutputTokens:       90,
			TotalTokens:        950,
		},
	}

	bundle := cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: "Architect rules"},
		ContextStrategy: "long",
		Mapbook:         cognition.Mapbook{Maps: map[string]string{"Structural": "src/go.mod"}},
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky rule"},
			RecalledMemory: []string{"Tail recall"},
			Catalyst:       cognition.TrajectoryEvent{ID: catalystID, Role: "user", Content: "Build"},
		},
	}

	// 1. Sent mode (verifies cached token metrics + routing provenance + partitioned memory)
	sentBytes, err := facade.MarshalRESTRecipeSent(rec, bundle)
	if err != nil {
		t.Fatalf("MarshalRESTRecipeSent failed: %v", err)
	}
	var pbSent pb.RecipeInspectionResponse
	if err := strict.Unmarshal(sentBytes, &pbSent); err != nil {
		t.Fatalf("strict RecipeInspectionResponse(sent) decode failed: %v", err)
	}
	if pbSent.Mode != pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_SENT ||
		pbSent.GetRecipe().GetContextStrategy() != "long" ||
		pbSent.GetRecipe().GetThinking() != "high" ||
		pbSent.GetRecipe().GetIntention() != "architect" ||
		pbSent.GetRecipe().GetRouterMode() != "deterministic" ||
		pbSent.GetRecipe().GetRoutingReason() != "warm workspace prefix active" ||
		!pbSent.GetRecipe().GetCacheAffinityHit() ||
		pbSent.GetRecipe().GetTokenSummary().GetCachedTokens() != 4900 ||
		len(pbSent.GetRecipe().GetDroppedDigestIds()) != 1 ||
		len(pbSent.GetAsSent().GetStableMemory()) != 1 ||
		len(pbSent.GetAsSent().GetRecalledMemory()) != 1 {
		t.Errorf("unexpected serialized sent recipe/bundle fields: %+v", &pbSent)
	}

	// 2. Compare mode
	cmpBytes, err := facade.MarshalRESTRecipeComparison(
		rec,
		bundle,
		bundle,
		cognition.ContextDelta{
			Identical: false,
			FileDeltas: []cognition.FileContextDelta{
				{Path: "src/go.mod", Status: "modified", OldTokens: 10, NewTokens: 18},
			},
		},
		"space",
		"sha-1",
	)
	if err != nil {
		t.Fatalf("MarshalRESTRecipeComparison failed: %v", err)
	}
	var pbCmp pb.RecipeInspectionResponse
	if err := strict.Unmarshal(cmpBytes, &pbCmp); err != nil ||
		pbCmp.Mode != pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_COMPARE ||
		pbCmp.CurrentConfigScope != pb.ConfigScope_CONFIG_SCOPE_SPACE ||
		len(pbCmp.GetDelta().GetFileDeltas()) != 1 {
		t.Fatalf("strict RecipeInspectionResponse(compare) decode failed: %+v (err=%v)", &pbCmp, err)
	}

	// 3. Recipe list
	recListBytes, err := facade.MarshalRESTContextRecipeList([]cognition.ContextRecipe{rec})
	if err != nil {
		t.Fatalf("MarshalRESTContextRecipeList failed: %v", err)
	}
	var pbRecList pb.ContextRecipeList
	if err := strict.Unmarshal(recListBytes, &pbRecList); err != nil || len(pbRecList.Recipes) != 1 {
		t.Fatalf("strict ContextRecipeList decode failed: %+v (err=%v)", &pbRecList, err)
	}
}