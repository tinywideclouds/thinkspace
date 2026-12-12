package session_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type taNoopEngine struct{}

func (taNoopEngine) InitWorkbench(context.Context, string) error              { return nil }
func (taNoopEngine) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (taNoopEngine) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (taNoopEngine) PreviewCandidate(context.Context, string, string) error { return nil }
func (taNoopEngine) Accept(context.Context, string, string, string) error   { return nil }
func (taNoopEngine) Reject(context.Context, string, string, string) error   { return nil }
func (taNoopEngine) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "", nil
}

func TestSummarizeDeliveryError_TruncatesLongMessages(t *testing.T) {
	if got := session.SummarizeDeliveryError(nil); got != "" {
		t.Errorf("expected empty summary for nil error, got %q", got)
	}

	longErr := errors.New(strings.Repeat("x", 320))
	got := session.SummarizeDeliveryError(longErr)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != 281 {
		t.Errorf("expected 280 chars + ellipsis, got len=%d: %q", len([]rune(got)), got)
	}
}

func TestTurnAuditor_FailureModesConcurrentForkSkipCancelAndFollowOnBadgeClear(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-audit"
	chatID := "chat-audit-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return taNoopEngine{}
	}, graphDB)
	chatDir := filepath.Join(workspaceRoot, spaceID, "chats", chatID)
	if err := os.MkdirAll(chatDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	metaJSON := fmt.Sprintf(`{"id":%q,"name":%q,"active_branch":"main"}`, chatID, chatID)
	if err := os.WriteFile(filepath.Join(chatDir, "meta.json"), []byte(metaJSON), 0644); err != nil {
		t.Fatalf("WriteFile(meta.json) failed: %v", err)
	}

	chatSession, err := session.NewChatSession(ctx, logger, config.NewRegistry(), svcMgr, nil, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	auditor := chatSession.GetAuditor()
	mainAddr := chatSession.GetActiveAddress()
	sysAddr := chatSession.GetSystemAddress()
	svc := svcMgr.GetService(spaceID)

	// 1. Pre-chunk 503 failure (even with a concurrent EventBranchFork appended after p1)
	// still recognizes p1 as unanswered tail, marks delivery_status="failed", and logs system audit.
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "First unanswered prompt")
	p1.GraphID = mainAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, mainAddr, p1); err != nil {
		t.Fatalf("AppendEvent(p1) failed: %v", err)
	}
	if _, err := svc.AppendBranchFork(ctx, mainAddr, "Concurrent aside fork", thinkgraph.BranchFork{
		ForkedBranch: "aside-concurrent",
		ParentBranch: "main",
		Kind:         thinkgraph.BranchForkAside,
	}); err != nil {
		t.Fatalf("AppendBranchFork failed: %v", err)
	}
	if !auditor.IsPromptStillTail(ctx, mainAddr, p1.ID) {
		t.Fatalf("expected p1 to remain unanswered tail across trailing EventBranchFork")
	}

	auditor.RecordTurnFailure(ctx, mainAddr, p1.ID, errors.New("Error 503: high demand"), nil)

	nodes, _ := graphDB.GetNodes(ctx, mainAddr, []string{p1.ID.String()})
	if len(nodes) != 1 || nodes[0].Metadata["delivery_status"] != "failed" {
		t.Fatalf("expected p1 marked delivery_status='failed', got %+v", nodes)
	}

	// 2. Sending a follow-on message clears the failed badge on p1
	auditor.ClearRecentFailedPrompts(ctx, mainAddr, nil)
	nodesAfterClear, _ := graphDB.GetNodes(ctx, mainAddr, []string{p1.ID.String()})
	if nodesAfterClear[0].Metadata["delivery_status"] != "" {
		t.Errorf("expected ClearRecentFailedPrompts to clear delivery_status on p1, got %+v", nodesAfterClear[0].Metadata)
	}

	// 3. User-cancelled unanswered prompt logs system audit WITHOUT marking prompt as failed error
	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Cancelled prompt")
	p2.GraphID = mainAddr.GraphID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, p2)

	auditor.RecordTurnFailure(ctx, mainAddr, p2.ID, context.Canceled, nil)
	p2Nodes, _ := graphDB.GetNodes(ctx, mainAddr, []string{p2.ID.String()})
	if p2Nodes[0].Metadata["delivery_status"] == "failed" {
		t.Errorf("expected context.Canceled not to stamp delivery_status='failed', got %+v", p2Nodes[0].Metadata)
	}

	// 4. Interrupted turn AFTER partial model node was saved records partial_response="true" in system subgraph
	partialModel := thinkgraph.NewEvent(thinkgraph.EventModel, "Partial Hurrian hymn notes")
	partialModel.ID = uuid.NewV7()
	partialModel.GraphID = mainAddr.GraphID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, partialModel)

	auditor.RecordTurnFailure(ctx, mainAddr, p2.ID, context.DeadlineExceeded, nil)

	sysTimeline, err := graphDB.GetSubGraphTimeline(ctx, sysAddr, sysAddr.GraphID)
	if err != nil || len(sysTimeline) != 3 {
		t.Fatalf("expected 3 system audit events, got %d (err=%v)", len(sysTimeline), err)
	}
	lastSys := sysTimeline[len(sysTimeline)-1]
	if lastSys.Metadata["partial_response"] != "true" || !strings.Contains(lastSys.Content, "Turn interrupted after partial response") {
		t.Errorf("unexpected partial-interruption system audit node: %+v", lastSys)
	}
}
