package turn_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type cancelSpySandbox struct {
	srMockSandbox
	tornDown     bool
	tearDownCtxE error
	teardownFail error
}

func (s *cancelSpySandbox) TearDown(ctx context.Context) error {
	s.tornDown = true
	s.tearDownCtxE = ctx.Err()
	return s.teardownFail
}

func TestSubAgentRunner_PropagatesContextCancellationWithoutDeliveringAndLogsTeardownErrors(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &srMockChatEngine{}
	}, graphDB)
	svc := svcMgr.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-cancel-sub",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(context.Background(), chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-cancel-sub",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	cancelClient := &teScriptedStreamClient{
		fn: func(streamCtx context.Context, yield func(llm.StreamChunk, error) bool) {
			cancelRun()
			<-streamCtx.Done()
			yield(llm.StreamChunk{}, streamCtx.Err())
		},
	}

	sb := &cancelSpySandbox{
		teardownFail: errors.New("worktree busy"),
	}
	turnExecutor := turn.NewTurnExecutor(logger, cancelClient, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, nil, nil)

	res := runner.Run(runCtx, turn.SubAgentRunRequest{
		ChatSession:     chatAddr,
		FlowAddress:     flowAddr,
		Space:           &srMockThinkSpace{},
		PrebuiltSandbox: sb,
		FlowContext: flows.FlowContext{
			FlowID:  flowAddr.SubGraph.Name,
			SpaceID: "golang",
		},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Cancelled task",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("expected SubAgentResult.Err to wrap context.Canceled, got: %v", res.Err)
	}
	if sb.delivered {
		t.Errorf("cancelled sub-agent must NOT deliver partial/empty sandbox for review")
	}
	if !sb.tornDown || sb.tearDownCtxE != nil {
		t.Errorf("expected TearDown called with live detached cleanup context, tornDown=%v ctxErr=%v", sb.tornDown, sb.tearDownCtxE)
	}
	if !strings.Contains(logBuf.String(), "failed to teardown sandbox") {
		t.Errorf("expected TearDown error to be logged, got:\n%s", logBuf.String())
	}
}