package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func TestProposeEpicTool_Execute(t *testing.T) {
	tool := tools.NewProposeEpicTool()
	emitter := &mockToolEmitter{}

	rawArgs := map[string]any{
		tools.EpicGoal:       "Implement wave-scheduled Epic orchestration",
		tools.AssignedTags:   []any{"Epic", "#orchestration", "epic"},
		tools.EpicInvariants: "Keep domain ThinkStates decoupled from flow orchestration.",
		tools.EpicScopeFiles: []any{"internal/session/flows/flow.go"},
	}

	res, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: rawArgs,
		Bundle:       &cognition.ThinkBundle{},
		Gate:         &mockTransitionGate{confirmResult: true},
		Emitter:      emitter,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sig, ok := res.Signal.(*signals.SignalDispatchFlow)
	if !ok {
		t.Fatalf("expected *signals.SignalDispatchFlow, got %T", res.Signal)
	}
	if sig.FlowName != "epic" {
		t.Errorf("expected TargetFlowName 'epic', got %q", sig.FlowName)
	}
	if sig.Goal != "Implement wave-scheduled Epic orchestration" {
		t.Errorf("unexpected Goal: %q", sig.Goal)
	}
	if sig.Invariants != "Keep domain ThinkStates decoupled from flow orchestration." {
		t.Errorf("unexpected Invariants: %q", sig.Invariants)
	}
	if len(sig.Tags) != 2 || sig.Tags[0] != "epic" || sig.Tags[1] != "orchestration" {
		t.Errorf("expected normalized tags [epic orchestration], got %v", sig.Tags)
	}
	if len(sig.Tasks) != 1 || sig.Tasks[0].AgentID != "planner" || len(sig.Tasks[0].TargetFiles) != 1 {
		t.Errorf("unexpected seed planner task: %+v", sig.Tasks)
	}
	if !strings.Contains(res.Content, "Planning Epic:") {
		t.Errorf("unexpected response content: %q", res.Content)
	}
}

func TestProposeEpicTool_EmptyGoalErrors(t *testing.T) {
	tool := tools.NewProposeEpicTool()
	emitter := &mockToolEmitter{}

	_, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{tools.EpicGoal: "   "},
		Emitter:      emitter,
	})
	if err == nil {
		t.Fatalf("expected error on empty epic goal")
	}
}
