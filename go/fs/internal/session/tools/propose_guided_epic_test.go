package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func TestProposeGuidedEpicTool_Execute(t *testing.T) {
	tool := tools.NewProposeGuidedEpicTool()
	emitter := &mockToolEmitter{}

	res, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.EpicGoal:       "Audit and expand unit tests across internal/session",
			tools.AssignedTags:   []any{"testing", "#session"},
			tools.EpicInvariants: "Additive tests only; never delete existing assertions.",
			tools.EpicScopeFiles: []any{"internal/session/turn/helpers.go"},
		},
		Bundle:  &cognition.ThinkBundle{},
		Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sig, ok := res.Signal.(*signals.SignalDispatchFlow)
	if !ok {
		t.Fatalf("expected *signals.SignalDispatchFlow, got %T", res.Signal)
	}
	if sig.FlowName != "guided_epic" {
		t.Errorf("expected TargetFlowName 'guided_epic', got %q", sig.FlowName)
	}
	if !strings.Contains(res.Content, "Planning Guided Epic:") {
		t.Errorf("unexpected response content: %q", res.Content)
	}
}

func TestProposeGuidedEpicTool_EmptyGoalErrors(t *testing.T) {
	tool := tools.NewProposeGuidedEpicTool()
	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{tools.EpicGoal: "  "},
	}); err == nil {
		t.Fatalf("expected error on empty guided epic goal")
	}
}
