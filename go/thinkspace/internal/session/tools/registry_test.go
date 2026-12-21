package tools_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

type stubCustomTool struct {
	name tools.ToolName
}

func (s stubCustomTool) Name() tools.ToolName       { return s.name }
func (s stubCustomTool) DefaultDescription() string { return "stub" }
func (s stubCustomTool) Execute(_ context.Context, _ tools.ExecutionContext) (tools.ToolResponse, error) {
	return tools.ToolResponse{}, nil
}

func TestRegistry_NilSafetyRegisterAndTypedGetters(t *testing.T) {
	var nilReg *tools.Registry
	nilReg.Register(tools.NewProposeChangeTool())
	if _, ok := nilReg.Get("propose_change"); ok {
		t.Errorf("expected nil Registry.Get to return false")
	}
	if _, ok := nilReg.GetScaffoldThinkState(); ok {
		t.Errorf("expected nil Registry.GetScaffoldThinkState to return false")
	}
	if _, ok := nilReg.GetEscalateToArchitect(); ok {
		t.Errorf("expected nil Registry.GetEscalateToArchitect to return false")
	}
	if _, ok := nilReg.GetProposeChange(); ok {
		t.Errorf("expected nil Registry.GetProposeChange to return false")
	}
	if _, ok := nilReg.GetProposeGuidedEpic(); ok {
		t.Errorf("expected nil Registry.GetProposeGuidedEpic to return false")
	}
	if _, ok := nilReg.GetProposeEpic(); ok {
		t.Errorf("expected nil Registry.GetProposeEpic to return false")
	}
	if _, ok := nilReg.GetInspectWorkspace(); ok {
		t.Errorf("expected nil Registry.GetInspectWorkspace to return false")
	}
	if _, ok := nilReg.GetQueryLens(); ok {
		t.Errorf("expected nil Registry.GetQueryLens to return false")
	}
	if _, ok := nilReg.GetCreateDigest(); ok {
		t.Errorf("expected nil Registry.GetCreateDigest to return false")
	}

	reg := tools.NewRegistry()
	reg.Register(nil)
	if _, ok := reg.Get("missing"); ok {
		t.Errorf("expected unknown tool lookup to return false")
	}

	scaffold := tools.NewScaffoldThinkStateTool([]string{"golang"})
	escalate := tools.NewEscalateToArchitectTool()
	propose := tools.NewProposeChangeTool()
	guidedEpic := tools.NewProposeGuidedEpicTool()
	epic := tools.NewProposeEpicTool()
	inspect := tools.NewInspectWorkspaceTool(nil, []string{"golang"})
	query := tools.NewQueryLensTool(nil)
	digest := tools.NewCreateDigestTool(nil)

	for _, tool := range []tools.Tool{scaffold, escalate, propose, guidedEpic, epic, inspect, query, digest} {
		reg.Register(tool)
	}

	if got, ok := reg.GetScaffoldThinkState(); !ok || got != scaffold {
		t.Errorf("GetScaffoldThinkState mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetEscalateToArchitect(); !ok || got != escalate {
		t.Errorf("GetEscalateToArchitect mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetProposeChange(); !ok || got != propose {
		t.Errorf("GetProposeChange mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetProposeGuidedEpic(); !ok || got != guidedEpic {
		t.Errorf("GetProposeGuidedEpic mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetProposeEpic(); !ok || got != epic {
		t.Errorf("GetProposeEpic mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetInspectWorkspace(); !ok || got != inspect {
		t.Errorf("GetInspectWorkspace mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetQueryLens(); !ok || got != query {
		t.Errorf("GetQueryLens mismatch: got=%v ok=%v", got, ok)
	}
	if got, ok := reg.GetCreateDigest(); !ok || got != digest {
		t.Errorf("GetCreateDigest mismatch: got=%v ok=%v", got, ok)
	}

	reg.Register(stubCustomTool{name: tools.ProposeChange})
	if raw, ok := reg.Get(string(tools.ProposeChange)); !ok || raw == nil {
		t.Errorf("expected generic Get(propose_change) to return replacement tool")
	}
	if typed, ok := reg.GetProposeChange(); ok || typed != nil {
		t.Errorf("expected GetProposeChange to return (nil, false) on concrete type mismatch, got (%v, %v)", typed, ok)
	}
}
