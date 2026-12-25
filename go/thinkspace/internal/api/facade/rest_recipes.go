package facade

import (
	"sort"
	"time"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

func uuidsToStrings(ids []uuid.UUID) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil() {
			out = append(out, id.String())
		}
	}
	return out
}

func mapContextRecipeToProto(r cognition.ContextRecipe) *pb.ContextRecipe {
	var heads map[string]string
	if len(r.WorkbenchHeads) > 0 {
		heads = make(map[string]string, len(r.WorkbenchHeads))
		for k, v := range r.WorkbenchHeads {
			heads[k] = v
		}
	}

	var catID string
	if r.CatalystNodeID != uuid.Nil() {
		catID = r.CatalystNodeID.String()
	}

	return &pb.ContextRecipe{
		Id:               r.ID.String(),
		TargetNodeId:     r.TargetNodeID.String(),
		CatalystNodeId:   catID,
		SubGraphName:     r.SubGraphName,
		Role:             r.Role,
		Intention:        r.Intention,
		Model:            r.Model,
		Thinking:         r.Thinking,
		ContextStrategy:  r.ContextStrategy,
		RouterMode:       r.RouterMode,
		RoutingReason:    r.RoutingReason,
		CacheAffinityHit: r.CacheAffinityHit,
		ThinkState:       r.ThinkState,
		ConfigScope:      mapConfigScopeToProto(r.ConfigScope),
		ConfigBlobSha:    r.ConfigBlobSHA,
		Iteration:        int32(r.Iteration),
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339),
		WorkbenchHeads:   heads,
		PrimaryFocus:     append([]string(nil), r.PrimaryFocus...),
		RelatedContext:   append([]string(nil), r.RelatedContext...),
		DormantLenses:    append([]string(nil), r.DormantLenses...),
		DroppedDigestIds: uuidsToStrings(r.DroppedDigestIDs),
		DroppedNodeIds:   uuidsToStrings(r.DroppedNodeIDs),
		DroppedFilePaths: append([]string(nil), r.DroppedFilePaths...),
		TokenSummary: &pb.RecipeTokenSummary{
			RulesTokens:        int32(r.TokenSummary.RulesTokens),
			MapbookTokens:      int32(r.TokenSummary.MapbookTokens),
			StableMemoryTokens: int32(r.TokenSummary.StableMemoryTokens),
			RecalledTokens:     int32(r.TokenSummary.RecalledTokens),
			LongTermTokens:     int32(r.TokenSummary.LongTermTokens),
			WorkingMemTokens:   int32(r.TokenSummary.WorkingMemTokens),
			CatalystTokens:     int32(r.TokenSummary.CatalystTokens),
			InTurnTokens:       int32(r.TokenSummary.InTurnTokens),
			WorkbenchTokens:    int32(r.TokenSummary.WorkbenchTokens),
			TotalTokens:        int32(r.TokenSummary.TotalTokens),
			PromptTokens:       int32(r.TokenSummary.PromptTokens),
			CachedTokens:       int32(r.TokenSummary.CachedTokens),
			ThoughtsTokens:     int32(r.TokenSummary.ThoughtsTokens),
			OutputTokens:       int32(r.TokenSummary.OutputTokens),
		},
	}
}

func mapCompiledBundleToProto(b cognition.ThinkBundle) *pb.CompiledBundle {
	layerNames := make([]string, 0, len(b.Mapbook.Maps))
	for k := range b.Mapbook.Maps {
		layerNames = append(layerNames, k)
	}
	sort.Strings(layerNames)

	layers := make([]*pb.MapbookLayerEntry, 0, len(layerNames))
	for _, name := range layerNames {
		layers = append(layers, &pb.MapbookLayerEntry{
			Layer:   name,
			Content: b.Mapbook.Maps[name],
		})
	}

	working := make([]*pb.RecipeTrajectoryEvent, 0, len(b.Trajectory.WorkingMemory))
	for _, ev := range b.Trajectory.WorkingMemory {
		var idStr string
		if ev.ID != uuid.Nil() {
			idStr = ev.ID.String()
		}
		working = append(working, &pb.RecipeTrajectoryEvent{
			Id:      idStr,
			Role:    ev.Role,
			Content: ev.Content,
		})
	}

	var catID string
	if b.Trajectory.Catalyst.ID != uuid.Nil() {
		catID = b.Trajectory.Catalyst.ID.String()
	}

	wb := make([]*pb.WorkbenchItem, 0, len(b.Workbench))
	for _, item := range b.Workbench {
		tok := item.TokenCount
		if tok <= 0 && item.Content != "" {
			tok = cognition.EstimateTextTokens(item.Content)
		}
		wb = append(wb, &pb.WorkbenchItem{
			Path:       item.Path,
			Content:    item.Content,
			TokenCount: int32(tok),
		})
	}

	return &pb.CompiledBundle{
		Persona:               b.Rules.Persona,
		FormattingConstraints: b.Rules.FormattingConstraints,
		MapbookLayers:         layers,
		LongTermMemory:        append([]string(nil), b.Trajectory.CombinedLongTermMemory()...),
		StableMemory:          append([]string(nil), b.Trajectory.StableMemory...),
		RecalledMemory:        append([]string(nil), b.Trajectory.RecalledMemory...),
		WorkingMemory:         working,
		Catalyst: &pb.RecipeTrajectoryEvent{
			Id:      catID,
			Role:    b.Trajectory.Catalyst.Role,
			Content: b.Trajectory.Catalyst.Content,
		},
		Workbench:       wb,
		ActiveTags:      append([]string(nil), b.ActiveTags...),
		ContextStrategy: b.ContextStrategy,
	}
}

func mapContextDeltaToProto(d cognition.ContextDelta) *pb.ContextDelta {
	fileDeltas := make([]*pb.FileContextDelta, 0, len(d.FileDeltas))
	for _, fd := range d.FileDeltas {
		fileDeltas = append(fileDeltas, &pb.FileContextDelta{
			Path:      fd.Path,
			Status:    mapFileContextDeltaStatusToProto(fd.Status),
			OldTokens: int32(fd.OldTokens),
			NewTokens: int32(fd.NewTokens),
		})
	}
	return &pb.ContextDelta{
		Identical:             d.Identical,
		ConfigChanged:         d.ConfigChanged,
		OldConfigScope:        mapConfigScopeToProto(d.OldConfigScope),
		NewConfigScope:        mapConfigScopeToProto(d.NewConfigScope),
		PersonaChanged:        d.PersonaChanged,
		FormattingChanged:     d.FormattingChanged,
		ChangedMapbookLayers:  append([]string(nil), d.ChangedMapbookLayers...),
		AddedLongTermCount:    int32(d.AddedLongTermCount),
		RemovedLongTermCount:  int32(d.RemovedLongTermCount),
		WorkingMemoryOldCount: int32(d.WorkingMemoryOldCount),
		WorkingMemoryNewCount: int32(d.WorkingMemoryNewCount),
		WorkingMemoryChanged:  d.WorkingMemoryChanged,
		CatalystChanged:       d.CatalystChanged,
		FileDeltas:            fileDeltas,
		TokenDelta:            int32(d.TokenDelta),
	}
}

func MarshalRESTRecipeSent(recipe cognition.ContextRecipe, sent cognition.ThinkBundle) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.RecipeInspectionResponse{
		Mode:   pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_SENT,
		Recipe: mapContextRecipeToProto(recipe),
		AsSent: mapCompiledBundleToProto(sent),
	})
}

func MarshalRESTRecipeComparison(
	recipe cognition.ContextRecipe,
	sent cognition.ThinkBundle,
	now cognition.ThinkBundle,
	delta cognition.ContextDelta,
	currentScope string,
	currentSHA string,
) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.RecipeInspectionResponse{
		Mode:               pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_COMPARE,
		Recipe:             mapContextRecipeToProto(recipe),
		AsSent:             mapCompiledBundleToProto(sent),
		AsNow:              mapCompiledBundleToProto(now),
		CurrentConfigScope: mapConfigScopeToProto(currentScope),
		CurrentConfigSha:   currentSHA,
		Delta:              mapContextDeltaToProto(delta),
	})
}

func MarshalRESTContextRecipeList(recipes []cognition.ContextRecipe) ([]byte, error) {
	pbList := make([]*pb.ContextRecipe, 0, len(recipes))
	for _, rec := range recipes {
		pbList = append(pbList, mapContextRecipeToProto(rec))
	}
	return protoMarshaler.Marshal(&pb.ContextRecipeList{
		Recipes: pbList,
	})
}