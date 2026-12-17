package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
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

type spyDetailedProvisioningGate struct {
	decision    tools.ScaffoldApprovalDecision
	capturedReq tools.ScaffoldApprovalRequest
}

func (g *spyDetailedProvisioningGate) ConfirmTransition(string, string) bool {
	return g.decision.Approved
}

func (g *spyDetailedProvisioningGate) ConfirmScaffoldWithDecision(req tools.ScaffoldApprovalRequest) tools.ScaffoldApprovalDecision {
	g.capturedReq = req
	return g.decision
}

func TestScaffoldThinkStateTool_Execute_ApprovedWithProvisioningDetailsAndRichDecision(t *testing.T) {
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "typescript", "concept"}, map[string]tools.ThinkStateProvisionSpec{
		"golang": {
			Runtime:             "container",
			Image:               "thinkspace/golang-plugin:latest",
			ScaffoldDirectories: []string{"src", "docs"},
		},
		"typescript": {
			Runtime:                "container",
			ScaffoldDirectories:    []string{"src", "docs"},
			ConfigTargetPath:       "/space/chats/configs/typescript.yaml",
			SupportsLocalSafeMode:  true,
			DefaultLocalSafeMode:   true,
			VerifyCommands:         []string{"npx tsc --noEmit", "npx vitest run"},
			SkippedInLocalSafeCmds: []string{"npx vitest run"},
			DefaultConfigYAML:      "typescript:\n  version: 2\n",
		},
	})
	if tool.Name() != tools.ScaffoldThinkState {
		t.Fatalf("expected tool name %q, got %q", tools.ScaffoldThinkState, tool.Name())
	}

	gate := &spyProvisioningGate{confirmResult: true}
	result, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "golang",
			tools.Reasoning:        "Initialize Go module and toolchain",
		},
		Gate: gate,
	})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	signal, ok := result.Signal.(*signals.SignalTransition)
	if !ok || signal.TargetThinkState != "golang" {
		t.Fatalf("expected SignalTransition(golang), got %+v", result.Signal)
	}
	if gate.capturedReq.Runtime != "container" || gate.capturedReq.Image != "thinkspace/golang-plugin:latest" {
		t.Errorf("expected ProvisioningGate to receive container spec, got %+v", gate.capturedReq)
	}

	detailedGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{
			Approved:         true,
			SelectedRuntime:  thinkstate.RuntimeLocal,
			LocalSafeMode:    true,
			CustomConfigYAML: "typescript:\n  version: 2\n  system_prompt: custom\n",
		},
	}
	richRes, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "typescript",
			tools.Reasoning:        "Setup TS locally in safe mode",
		},
		Gate: detailedGate,
	})
	if err != nil {
		t.Fatalf("Execute(typescript) failed: %v", err)
	}
	richSig, ok := richRes.Signal.(*signals.SignalTransition)
	if !ok {
		t.Fatalf("expected *signals.SignalTransition, got %T", richRes.Signal)
	}
	if richSig.SelectedRuntime != thinkstate.RuntimeLocal || !richSig.LocalSafeMode || !strings.Contains(richSig.CustomConfigYAML, "custom") {
		t.Errorf("expected rich scaffold decision fields propagated onto SignalTransition, got %+v", richSig)
	}
	if !detailedGate.capturedReq.SupportsLocalSafeMode || len(detailedGate.capturedReq.SkippedInLocalSafeCmds) != 1 {
		t.Errorf("expected local-safe metadata forwarded to DetailedProvisioningGate, got %+v", detailedGate.capturedReq)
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
