package tools_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type mockWorkspace struct {
	graph thinkgraph.GraphRepository
}

func (m *mockWorkspace) Graph() thinkgraph.GraphRepository { return m.graph }
func (m *mockWorkspace) WorkspaceRoot() string             { return "/mock" }

type mockGraphRepo struct {
	thinkgraph.GraphRepository
	digests []thinkgraph.DigestMeta
}

func (m *mockGraphRepo) GetLenses(_ context.Context, _ *thinkgraph.ChatAddress, tag string) (thinkgraph.LensResult, error) {
	if tag == "digest-only" {
		return thinkgraph.LensResult{Digests: m.digests}, nil
	}
	return thinkgraph.LensResult{
		Nodes: []thinkgraph.Node{
			{
				Event: thinkgraph.Event{
					Type:      thinkgraph.EventPrompt,
					Content:   "Historical context about " + tag,
					Timestamp: time.Now(),
				},
			},
		},
	}, nil
}

func TestQueryLensTool_ExecuteAndAsideTelemetryRouting(t *testing.T) {
	ctx := context.Background()
	ws := &mockWorkspace{
		graph: &mockGraphRepo{
			digests: []thinkgraph.DigestMeta{{Summary: "Archived security digest"}},
		},
	}
	tool := tools.NewQueryLensTool(ws)
	emitter := &mockToolEmitter{}
	bundle := &cognition.ThinkBundle{}

	result, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.Tag:       "security",
			tools.Reasoning: "Need to check auth history",
		},
		Bundle:  bundle,
		Gate:    &mockTransitionGate{confirmResult: true},
		Emitter: emitter,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Signal != nil {
		t.Errorf("expected tool to return a nil signal (continue turn)")
	}
	if len(bundle.Trajectory.WorkingMemory) != 1 {
		t.Fatalf("expected 1 event injected into working memory, got %d", len(bundle.Trajectory.WorkingMemory))
	}
	injected := bundle.Trajectory.WorkingMemory[0]
	if injected.Role != "user" || !strings.Contains(injected.Content, "Historical context about security") {
		t.Errorf("unexpected injected WorkingMemory event: %+v", injected)
	}
	if len(emitter.events) == 0 || emitter.events[0].Type != "tool_status" || emitter.channels[0] != "manager" {
		t.Errorf("expected tool_status event on 'manager' channel, got events=%+v channels=%v", emitter.events, emitter.channels)
	}

	// Verify digest-only lens hits render into WorkingMemory.
	digestBundle := &cognition.ThinkBundle{}
	if _, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{tools.Tag: "digest-only"},
		Bundle:       digestBundle,
		Gate:         &mockTransitionGate{confirmResult: true},
	}); err != nil {
		t.Fatalf("digest-only query_lens failed: %v", err)
	}
	if len(digestBundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(digestBundle.Trajectory.WorkingMemory[0].Content, "Archived security digest") {
		t.Errorf("expected digest summary in WorkingMemory, got %+v", digestBundle.Trajectory.WorkingMemory)
	}

	// Regression: Aside subgraph address routes query_lens telemetry to "aside" channel.
	asideEmitter := &mockToolEmitter{}
	if _, err := tools.NewQueryLensTool(nil).Execute(ctx, tools.ExecutionContext{
		Address: &thinkgraph.ChatAddress{
			ProjectID: "golang",
			ChatID:    "chat-1",
			SubGraph:  thinkgraph.SubGraph{Name: "aside-0195"},
		},
		Bundle:       &cognition.ThinkBundle{},
		Emitter:      asideEmitter,
		RawArguments: map[string]any{tools.Tag: "#auth"},
	}); err != nil {
		t.Fatalf("query_lens on aside failed: %v", err)
	}
	if len(asideEmitter.channels) != 1 || asideEmitter.channels[0] != "aside" {
		t.Errorf("expected aside query_lens telemetry on 'aside' channel, got %v", asideEmitter.channels)
	}

	// Empty tag must fail validation.
	if _, err := tool.Execute(ctx, tools.ExecutionContext{RawArguments: map[string]any{tools.Tag: "  "}}); err == nil {
		t.Errorf("expected error for empty query_lens tag")
	}
}
