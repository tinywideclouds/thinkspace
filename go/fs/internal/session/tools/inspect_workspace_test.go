package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type stubWorkspaceInspector struct {
	lastState    string
	lastQuestion string
	lastPaths    []string
	reply        string
}

func (s *stubWorkspaceInspector) InspectWorkspace(
	_ context.Context,
	_ *thinkgraph.ChatAddress,
	thinkState string,
	question string,
	paths []string,
	_ telemetry.Emitter,
) (string, error) {
	s.lastState = thinkState
	s.lastQuestion = question
	s.lastPaths = paths
	return s.reply, nil
}

func TestInspectWorkspaceTool_InjectsGroundedScoutFindingsAndRoutesAsideTelemetry(t *testing.T) {
	ctx := context.Background()
	inspector := &stubWorkspaceInspector{
		reply: "src/cmd/server/main.go calls bare http.ListenAndServe(\":8080\", router) with no timeouts or signal handling.",
	}
	tool := tools.NewInspectWorkspaceTool(inspector, []string{"golang", "concept"})
	emitter := &mockToolEmitter{}
	bundle := &cognition.ThinkBundle{}

	res, err := tool.Execute(ctx, tools.ExecutionContext{
		Address: &thinkgraph.ChatAddress{ProjectID: "epic-nodes", ChatID: "basic-server"},
		Bundle:  bundle,
		Emitter: emitter,
		RawArguments: map[string]any{
			tools.InspectQuestion:   "Does cmd/server/main.go configure http.Server timeouts or graceful shutdown?",
			tools.InspectPaths:      []any{"src/cmd/server/main.go", "src/cmd/server/main.go"},
			tools.InspectThinkState: "golang",
		},
	})
	if err != nil {
		t.Fatalf("InspectWorkspaceTool.Execute failed: %v", err)
	}
	if res.Signal != nil {
		t.Errorf("expected nil Signal (in-turn continuation), got %T", res.Signal)
	}
	if inspector.lastState != "golang" || len(inspector.lastPaths) != 1 || inspector.lastPaths[0] != "src/cmd/server/main.go" {
		t.Errorf("unexpected inspector call args: state=%q paths=%v", inspector.lastState, inspector.lastPaths)
	}
	if len(bundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(bundle.Trajectory.WorkingMemory[0].Content, "bare http.ListenAndServe") {
		t.Errorf("expected scout answer injected into WorkingMemory, got %+v", bundle.Trajectory.WorkingMemory)
	}
	if len(emitter.channels) != 1 || emitter.channels[0] != "manager" {
		t.Errorf("expected main turn telemetry on 'manager' channel, got %v", emitter.channels)
	}

	// Regression: Aside subgraph address routes inspect_workspace telemetry to "aside" channel.
	asideEmitter := &mockToolEmitter{}
	_, err = tool.Execute(ctx, tools.ExecutionContext{
		Address: &thinkgraph.ChatAddress{
			ProjectID: "golang",
			ChatID:    "chat-1",
			SubGraph:  thinkgraph.SubGraph{Name: "aside-0195"},
		},
		Bundle:       &cognition.ThinkBundle{},
		Emitter:      asideEmitter,
		RawArguments: map[string]any{tools.InspectQuestion: "Where is main.go?"},
	})
	if err != nil {
		t.Fatalf("inspect_workspace on aside failed: %v", err)
	}
	if len(asideEmitter.channels) != 1 || asideEmitter.channels[0] != "aside" {
		t.Errorf("expected aside inspect_workspace telemetry on 'aside' channel, got %v", asideEmitter.channels)
	}

	// Unknown think_state self-corrects cleanly in WorkingMemory without crashing the turn.
	badBundle := &cognition.ThinkBundle{}
	if _, err := tool.Execute(ctx, tools.ExecutionContext{
		Bundle: badBundle,
		RawArguments: map[string]any{
			tools.InspectQuestion:   "Check rust",
			tools.InspectThinkState: "rust",
		},
	}); err != nil {
		t.Fatalf("expected graceful self-correction on invalid think_state, got %v", err)
	}
	if len(badBundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(badBundle.Trajectory.WorkingMemory[0].Content, "golang, concept") {
		t.Errorf("expected valid states guidance in WorkingMemory, got %+v", badBundle.Trajectory.WorkingMemory)
	}

	// Empty question returns validation error.
	if _, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{tools.InspectQuestion: "   "},
	}); err == nil {
		t.Errorf("expected error on empty question")
	}
}
