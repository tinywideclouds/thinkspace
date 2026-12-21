package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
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

func TestScaffoldThinkStateTool_Execute_LazilyResolvesUnifiedScaffoldSpecAndPropagatesDecision(t *testing.T) {
	providerCalls := 0
	tool := tools.NewScaffoldThinkStateTool([]string{"golang", "typescript", "concept"}, func(_ context.Context, state string) thinkspace.ScaffoldSpec {
		providerCalls++
		switch state {
		case "golang":
			return thinkspace.ScaffoldSpec{
				ThinkState:             "golang",
				HasToolchain:           true,
				RecommendedRuntime:     thinkstate.RuntimeContainer,
				RecommendedLocalVerify: thinkstate.VerifyLevelSafe,
				Container: thinkspace.ContainerRuntimeProfile{
					Supported: true,
					Image:     "thinkspace/golang-plugin:latest",
				},
			}
		default:
			return thinkspace.ScaffoldSpec{
				ThinkState:             state,
				HasToolchain:           true,
				RecommendedRuntime:     thinkstate.RuntimeLocal,
				RecommendedLocalVerify: thinkstate.VerifyLevelSafe,
				DefaultConfigYAML:      "typescript:\n  version: 3\n",
			}
		}
	})

	if providerCalls != 0 {
		t.Fatalf("expected lazy ScaffoldSpecProvider not to run before Execute(), got %d calls", providerCalls)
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
	if providerCalls != 1 {
		t.Errorf("expected exactly 1 lazy provider call for target state, got %d", providerCalls)
	}
	signal, ok := result.Signal.(*signals.SignalTransition)
	if !ok || signal.TargetThinkState != "golang" {
		t.Fatalf("expected SignalTransition(golang), got %+v", result.Signal)
	}
	if gate.capturedReq.Spec.RecommendedRuntime != thinkstate.RuntimeContainer ||
		gate.capturedReq.Spec.Container.Image != "thinkspace/golang-plugin:latest" {
		t.Errorf("expected ProvisioningGate to receive unified ScaffoldSpec, got %+v", gate.capturedReq)
	}

	detailedGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{
			Approved:         true,
			SelectedRuntime:  thinkstate.RuntimeLocal,
			LocalVerify:      thinkstate.VerifyLevelNone,
			CustomConfigYAML: "typescript:\n  version: 3\n  system_prompt: custom\n",
		},
	}
	richRes, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TargetThinkState: "typescript",
			tools.Reasoning:        "Draft TS without local compiler",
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
	if richSig.SelectedRuntime != thinkstate.RuntimeLocal ||
		richSig.LocalVerify != thinkstate.VerifyLevelNone ||
		!strings.Contains(richSig.CustomConfigYAML, "custom") {
		t.Errorf("expected rich scaffold decision fields propagated onto SignalTransition, got %+v", richSig)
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