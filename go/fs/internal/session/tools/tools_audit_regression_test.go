package tools_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type channelRecordingEmitter struct {
	channels []string
	events   []telemetry.Event
}

func (e *channelRecordingEmitter) Emit(channel string, event telemetry.Event) {
	e.channels = append(e.channels, channel)
	e.events = append(e.events, event)
}

func TestTools_PathTraversalGuardUTF8TruncationNilCommitterAndAsideTelemetry(t *testing.T) {
	ctx := context.Background()

	// 1. Path traversal in propose_change and propose_epic must be rejected
	proposeTool := tools.NewProposeChangeTool()
	if _, err := proposeTool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.Intention:   "Escape workspace",
			tools.Instruction: "Read secret",
			tools.TargetFiles: []any{"../../etc/passwd"},
		},
	}); err == nil {
		t.Errorf("expected propose_change to reject '../' path traversal in target_files")
	}

	epicTool := tools.NewProposeEpicTool()
	if _, err := epicTool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.EpicGoal:       "Escape epic",
			tools.EpicScopeFiles: []any{"../outside.go"},
		},
	}); err == nil {
		t.Errorf("expected propose_epic to reject '../' path traversal in scope_files")
	}

	// 2. Multi-byte cuneiform UTF-8 truncation in propose_change / propose_epic / propose_guided_epic
	longCuneiform := strings.Repeat("𒀭𒉀𒍠𒊩", 60)
	res, err := proposeTool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.Intention:   longCuneiform,
			tools.Instruction: "Translate",
		},
	})
	if err != nil {
		t.Fatalf("propose_change UTF-8 execute failed: %v", err)
	}
	if !utf8.ValidString(res.Content) || !strings.HasSuffix(res.Content, "...") {
		t.Errorf("expected valid truncated UTF-8 content on propose_change, got %q", res.Content)
	}

	guidedRes, err := tools.NewProposeGuidedEpicTool().Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{tools.EpicGoal: longCuneiform},
	})
	if err != nil || !utf8.ValidString(guidedRes.Content) {
		t.Errorf("expected valid truncated UTF-8 content on propose_guided_epic, err=%v content=%q", err, guidedRes.Content)
	}

	// 3. Nil DigestCommitter fails cleanly without panicking
	nilDigestTool := tools.NewCreateDigestTool(nil)
	if _, err := nilDigestTool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.TopicName:         "Topic",
			tools.DigestInstruction: "Summarize",
		},
	}); err == nil {
		t.Errorf("expected error when DigestCommitter is nil")
	}

	// 4. Aside subgraph address routes inspect_workspace & query_lens telemetry to "aside" channel
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-1",
		SubGraph:  thinkgraph.SubGraph{Name: "aside-0195"},
	}
	em := &channelRecordingEmitter{}

	_, err = tools.NewInspectWorkspaceTool(&stubWorkspaceInspector{reply: "ok"}, nil).Execute(ctx, tools.ExecutionContext{
		Address:      asideAddr,
		Bundle:       &cognition.ThinkBundle{},
		Emitter:      em,
		RawArguments: map[string]any{tools.InspectQuestion: "Where is main.go?"},
	})
	if err != nil {
		t.Fatalf("inspect_workspace on aside failed: %v", err)
	}

	_, err = tools.NewQueryLensTool(nil).Execute(ctx, tools.ExecutionContext{
		Address:      asideAddr,
		Bundle:       &cognition.ThinkBundle{},
		Emitter:      em,
		RawArguments: map[string]any{tools.Tag: "#auth"},
	})
	if err != nil {
		t.Fatalf("query_lens on aside failed: %v", err)
	}

	if len(em.channels) != 2 || em.channels[0] != "aside" || em.channels[1] != "aside" {
		t.Errorf("expected both read-only tools on aside lane to emit on 'aside' channel, got %v", em.channels)
	}
}
