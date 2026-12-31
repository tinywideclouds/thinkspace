package tools_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestUpdateFocusTagsTool_SeparatesPinnedEpochAndFastTiersInPlace(t *testing.T) {
	ctx := context.Background()
	var captured tools.FocusTagsUpdate

	tool := tools.NewUpdateFocusTagsTool([]string{"film"}, func(_ context.Context, _ *thinkgraph.ChatAddress, up tools.FocusTagsUpdate) error {
		captured = up
		return nil
	})

	bundle := &cognition.ThinkBundle{
		ActiveTags:    []string{"film", "in-a-lonely-place", "humphrey-bogart", "noir"},
		AutoStampTags: []string{"film"},
	}
	emitter := &mockToolEmitter{}

	res, err := tool.Execute(ctx, tools.ExecutionContext{
		Address: &thinkgraph.ChatAddress{ProjectID: "movies", ChatID: "noir"},
		Bundle:  bundle,
		Emitter: emitter,
		RawArguments: map[string]any{
			tools.FocusEpochTags: []any{"[Sinners]", "#Southern Gothic"},
			tools.FocusFastTags:  []any{"crossroads-scene", "blues"},
			tools.FocusDropTags:  []any{"noir", "in-a-lonely-place", "humphrey-bogart"},
			tools.Reasoning:      "Pivoted from 1950 Bogart noir to Sinners crossroads blues scene.",
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if res.Signal != nil || res.Payload != nil || res.Content != "" {
		t.Fatalf("expected non-yielding in-turn ToolResponse{}, got %+v", res)
	}

	wantActive := []string{"film", "sinners", "southern-gothic", "crossroads-scene", "blues"}
	wantStamp := []string{"film", "sinners", "southern-gothic"}
	if !slices.Equal(bundle.ActiveTags, wantActive) {
		t.Errorf("expected ActiveTags %v (including fast_tags), got %v", wantActive, bundle.ActiveTags)
	}
	if !slices.Equal(bundle.AutoStampTags, wantStamp) {
		t.Errorf("expected AutoStampTags %v (excluding transient fast_tags), got %v", wantStamp, bundle.AutoStampTags)
	}
	if !captured.ReplaceEpoch ||
		!slices.Equal(captured.PinnedTags, []string{"film"}) ||
		!slices.Equal(captured.EpochTags, []string{"sinners", "southern-gothic"}) ||
		!slices.Equal(captured.FastTags, []string{"crossroads-scene", "blues"}) {
		t.Errorf("unexpected FocusTagsUpdate tiers: %+v", captured)
	}
	if len(bundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(bundle.Trajectory.WorkingMemory[0].Content, "crossroads-scene") {
		t.Errorf("expected confirmation injected into WorkingMemory, got %+v", bundle.Trajectory.WorkingMemory)
	}
	if len(emitter.events) != 1 || emitter.events[0].Type != "tool_status" {
		t.Errorf("expected tool_status telemetry, got %+v", emitter.events)
	}

	if _, err := tool.Execute(ctx, tools.ExecutionContext{RawArguments: map[string]any{}}); err == nil {
		t.Errorf("expected error when epoch_tags, fast_tags, and drop_tags are all empty")
	}
}