package tools_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func TestEscalateToArchitectTool_ExecuteAndTelemetryPayload(t *testing.T) {
	tool := tools.NewEscalateToArchitectTool()
	emitter := &mockToolEmitter{}

	res, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.EscalateObjective:       "Create a phased refactor plan for session/turn",
			tools.AssignedTags:            []any{"Session", "#turn", "session"},
			tools.EscalateContextBrief:    "Separate pure models from step helpers and add unit tests.",
			tools.EscalateRecommendedFlow: "guided_epic",
		},
		Bundle:  &cognition.ThinkBundle{},
		Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Content != "" {
		t.Errorf("expected silent handoff Content='', got %q", res.Content)
	}

	sig, ok := res.Signal.(*signals.SignalEscalate)
	if !ok {
		t.Fatalf("expected *signals.SignalEscalate, got %T", res.Signal)
	}
	if sig.Objective != "Create a phased refactor plan for session/turn" {
		t.Errorf("unexpected Objective: %q", sig.Objective)
	}
	if sig.ContextBrief != "Separate pure models from step helpers and add unit tests." {
		t.Errorf("unexpected ContextBrief: %q", sig.ContextBrief)
	}
	if sig.RecommendedFlow != flows.EscalationFlowGuidedEpic {
		t.Errorf("expected RecommendedFlow %q, got %q", flows.EscalationFlowGuidedEpic, sig.RecommendedFlow)
	}
	if len(sig.Tags) != 2 || sig.Tags[0] != "session" || sig.Tags[1] != "turn" {
		t.Errorf("expected normalized tags [session turn], got %v", sig.Tags)
	}

	if len(emitter.events) != 1 || emitter.events[0].Type != "role_escalation" {
		t.Fatalf("expected 1 role_escalation telemetry event, got %+v", emitter.events)
	}
	escTel, ok := emitter.events[0].Payload.(flows.EscalationTelemetry)
	if !ok || escTel.RecommendedFlow != flows.EscalationFlowGuidedEpic {
		t.Errorf("expected flows.EscalationTelemetry with EscalationFlowGuidedEpic, got %#v", emitter.events[0].Payload)
	}

	// Omitted/unknown recommended_flow defaults cleanly to EscalationFlowAuto
	autoRes, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.EscalateObjective:    "Draft design",
			tools.EscalateContextBrief: "Brief",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	autoSig := autoRes.Signal.(*signals.SignalEscalate)
	if autoSig.RecommendedFlow != flows.EscalationFlowAuto {
		t.Errorf("expected default EscalationFlowAuto, got %q", autoSig.RecommendedFlow)
	}
}

func TestEscalateToArchitectTool_EmptyObjectiveErrors(t *testing.T) {
	tool := tools.NewEscalateToArchitectTool()
	emitter := &mockToolEmitter{}

	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{tools.EscalateObjective: "   "},
		Emitter:      emitter,
	}); err == nil {
		t.Fatalf("expected error on empty objective")
	}
}
