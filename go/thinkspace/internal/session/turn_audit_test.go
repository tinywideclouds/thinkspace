package session_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSummarizeDeliveryError_TruncatesLongMessagesOnUTF8RuneBoundaries(t *testing.T) {
	if got := session.SummarizeDeliveryError(nil); got != "" {
		t.Errorf("expected empty summary for nil error, got %q", got)
	}

	longErr := errors.New(strings.Repeat("x", 320))
	got := session.SummarizeDeliveryError(longErr)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != 281 {
		t.Errorf("expected 280 chars + ellipsis, got len=%d: %q", len([]rune(got)), got)
	}

	cuneiformErr := errors.New(strings.Repeat("𒀭𒉀𒍠𒊩", 85))
	gotUTF8 := session.SummarizeDeliveryError(cuneiformErr)
	if !utf8.ValidString(gotUTF8) || !strings.HasSuffix(gotUTF8, "…") || len([]rune(gotUTF8)) != 281 {
		t.Errorf("expected valid UTF-8 rune truncation on multi-byte error string, got len=%d valid=%v",
			len([]rune(gotUTF8)), utf8.ValidString(gotUTF8))
	}
}

func TestTurnAuditor_FailureModesTransitionPillTailDetectionAndFollowOnBadgeClear(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-audit"
	chatID := "chat-audit-1"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	chatSession, err := session.NewChatSession(ctx, logger, config.NewRegistry(), svcMgr, nil, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	auditor := chatSession.GetAuditor()
	mainAddr := chatSession.GetActiveAddress()
	sysAddr := chatSession.GetSystemAddress()
	svc := svcMgr.GetService(spaceID)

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

	// Trailing EventThinkStateTransition pill is a system/topology marker, NOT a conversational answer:
	// if the LLM fails right after scaffolding, p1 must still be recognized as unanswered!
	pillEv := thinkgraph.NewEvent(thinkgraph.EventThinkStateTransition, "Scaffolded typescript ThinkState")
	pillEv.GraphID = mainAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, mainAddr, pillEv); err != nil {
		t.Fatalf("AppendEvent(pillEv) failed: %v", err)
	}

	if !auditor.IsPromptStillTail(ctx, mainAddr, p1.ID) {
		t.Fatalf("expected p1 to remain unanswered tail across trailing EventBranchFork and EventThinkStateTransition")
	}

	auditor.RecordTurnFailure(ctx, mainAddr, p1.ID, errors.New("Error 503: high demand"), nil)

	nodes, _ := graphDB.GetNodes(ctx, mainAddr, []string{p1.ID.String()})
	if len(nodes) != 1 || nodes[0].Metadata["delivery_status"] != "failed" {
		t.Fatalf("expected p1 marked delivery_status='failed', got %+v", nodes)
	}

	auditor.ClearRecentFailedPrompts(ctx, mainAddr, nil)
	nodesAfterClear, _ := graphDB.GetNodes(ctx, mainAddr, []string{p1.ID.String()})
	if nodesAfterClear[0].Metadata["delivery_status"] != "" {
		t.Errorf("expected ClearRecentFailedPrompts to clear delivery_status on p1, got %+v", nodesAfterClear[0].Metadata)
	}

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Cancelled prompt")
	p2.GraphID = mainAddr.GraphID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, p2)

	auditor.RecordTurnFailure(ctx, mainAddr, p2.ID, context.Canceled, nil)
	p2Nodes, _ := graphDB.GetNodes(ctx, mainAddr, []string{p2.ID.String()})
	if p2Nodes[0].Metadata["delivery_status"] == "failed" {
		t.Errorf("expected context.Canceled not to stamp delivery_status='failed', got %+v", p2Nodes[0].Metadata)
	}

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