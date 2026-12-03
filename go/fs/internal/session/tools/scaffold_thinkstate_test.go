package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

type spyProvisioningGate struct {
	confirmResult bool
	capturedReq   tools.ScaffoldApprovalRequest
}

func (g *spyProvisioningGate) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return g.confirmResult
}

func (g *spyProvisioningGate) ConfirmScaffold(req tools.ScaffoldApprovalRequest) bool {
	g.capturedReq = req
	return g.confirmResult
}

func TestScaffoldThinkStateTool_Execute_ApprovedWithProvisioningDetails(t *testing.T) {
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "concept"}, map[string]tools.ThinkStateProvisionSpec{
		"golang": {
			Runtime:             "container",
			Image:               "thinkspace/golang-plugin:latest",
			ScaffoldDirectories: []string{"src", "docs"},
		},
	})
	if tool.Name() != tools.ScaffoldThinkState {
		t.Fatalf("expected tool name %q, got %q", tools.ScaffoldThinkState, tool.Name())
	}

	gate := &spyProvisioningGate{confirmResult: true}
	ec := tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "golang",
			tools.Reasoning:        "Initialize Go module and toolchain",
		},
		Gate: gate,
	}

	result, err := tool.Execute(context.Background(), ec)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	signal, ok := result.Signal.(*signals.SignalTransition)
	if !ok {
		t.Fatalf("expected SignalTransition, got %T", result.Signal)
	}
	if signal.TargetThinkState != "golang" {
		t.Errorf("expected 'golang', got %q", signal.TargetThinkState)
	}
	if gate.capturedReq.Runtime != "container" || gate.capturedReq.Image != "thinkspace/golang-plugin:latest" {
		t.Errorf("expected ProvisioningGate to receive container spec, got %+v", gate.capturedReq)
	}
	if result.Content != "" {
		t.Errorf("expected silent content on the main timeline, got %q", result.Content)
	}
}

func TestScaffoldThinkStateTool_Execute_Denied(t *testing.T) {
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "concept"})
	emitter := &mockToolEmitter{}

	bundle := &cognition.ThinkBundle{}
	ec := tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "golang",
			tools.Reasoning:        "Need code",
		},
		Gate:    &mockTransitionGate{confirmResult: false},
		Bundle:  bundle,
		Emitter: emitter,
	}

	result, err := tool.Execute(context.Background(), ec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Signal != nil {
		t.Errorf("expected nil signal on denied scaffold (LLM must self-correct)")
	}
	if len(bundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(bundle.Trajectory.WorkingMemory[0].Content, "denied by user") {
		t.Fatalf("expected denial message in WorkingMemory, got %+v", bundle.Trajectory.WorkingMemory)
	}

	foundIntercept := false
	for _, e := range emitter.events {
		if e.Type == "system_intercept" {
			foundIntercept = true
		}
	}
	if !foundIntercept {
		t.Errorf("expected system_intercept telemetry event to be fired")
	}
}

func TestScaffoldThinkStateTool_InvalidStateInterceptsForSelfCorrection(t *testing.T) {
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "concept"})
	emitter := &mockToolEmitter{}
	bundle := &cognition.ThinkBundle{}

	result, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "rust",
			tools.Reasoning:        "Write Rust",
		},
		Gate:    &mockTransitionGate{confirmResult: true},
		Bundle:  bundle,
		Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("expected self-correction intercept rather than fatal error, got: %v", err)
	}
	if result.Signal != nil {
		t.Errorf("expected nil signal for unknown target state, got %T", result.Signal)
	}
	if len(bundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(bundle.Trajectory.WorkingMemory[0].Content, "golang, concept") {
		t.Errorf("expected valid states guidance in WorkingMemory, got %+v", bundle.Trajectory.WorkingMemory)
	}
}

func TestScaffoldThinkStateTool_EmptyTarget(t *testing.T) {
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "concept"})

	result, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "",
			tools.Reasoning:        "Empty test",
		},
	})
	if err == nil {
		t.Fatalf("expected error on empty target")
	}
	if result.Signal != nil {
		t.Errorf("expected nil signal on error")
	}
}
