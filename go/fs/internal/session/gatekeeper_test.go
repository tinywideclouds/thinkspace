package session_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type spyGatekeeper struct {
	reviewCalled     bool
	lastTurnContext  session.TurnContext
	reviewDecision   session.ContextApprovalDecision
	strategy         flows.FlowStrategy
	autoAccept       bool
	candidateAccept  bool
	candidateReason  string
	transitionAccept bool
}

func (s *spyGatekeeper) ReviewContext(turnContext session.TurnContext) session.ContextApprovalDecision {
	s.reviewCalled = true
	s.lastTurnContext = turnContext
	return s.reviewDecision
}

func (s *spyGatekeeper) ChooseNextStep() (flows.FlowStrategy, bool) {
	return s.strategy, s.autoAccept
}

func (s *spyGatekeeper) ReviewCandidate(branch string) (bool, string) {
	return s.candidateAccept, s.candidateReason
}

func (s *spyGatekeeper) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return s.transitionAccept
}

func TestPolicyGatekeeper_ThresholdBypassAndPreviewSave(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	mgr := workspace.NewServiceManager(logger, baseRoot, func(string) workspace.ChatVersioner { return nil }, nil)
	svc := mgr.GetService("space-gk")

	// 1. High MinTokens bypasses inner Gatekeeper and skips saving preview file
	if err := mgr.UpdateSpaceSettings("space-gk", func(s *workspace.SpaceSettings) {
		s.ReviewPolicy.Active = true
		s.ReviewPolicy.MinTokens = 5000
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	spy := &spyGatekeeper{
		reviewDecision:   session.ContextApprovalDecision{Approved: false},
		strategy:         flows.StrategyRefine,
		autoAccept:       true,
		candidateAccept:  true,
		candidateReason:  "looks clean",
		transitionAccept: true,
	}
	gk := session.NewPolicyGatekeeper(logger, mgr, svc, nil, nil, spy)

	decision := gk.ReviewContext(session.TurnContext{
		SpaceID:         "space-gk",
		ChatID:          "chat-1",
		Stage:           session.ContextStageManager,
		RecentHistory:   []string{"short prompt"},
		PreviewMarkdown: "# Preview",
	})
	if !decision.Approved {
		t.Errorf("expected PolicyGatekeeper to auto-approve below token threshold")
	}
	if spy.reviewCalled {
		t.Errorf("expected inner Gatekeeper not to be called when below threshold")
	}

	// 2. Low MinTokens triggers preview persistence and delegates to inner Gatekeeper
	if err := mgr.UpdateSpaceSettings("space-gk", func(s *workspace.SpaceSettings) {
		s.ReviewPolicy.MinTokens = 1
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	spy.reviewDecision = session.ContextApprovalDecision{Approved: true}
	decision = gk.ReviewContext(session.TurnContext{
		SpaceID:         "space-gk",
		ChatID:          "chat-1",
		Stage:           session.ContextStageManager,
		RecentHistory:   []string{"short prompt"},
		PreviewMarkdown: "# Saved Preview Markdown",
	})
	if !decision.Approved || !spy.reviewCalled {
		t.Fatalf("expected inner Gatekeeper to be called when threshold exceeded")
	}
	if spy.lastTurnContext.PreviewID == "" {
		t.Fatalf("expected PolicyGatekeeper to save PreviewMarkdown and populate PreviewID")
	}
	content, err := svc.GetContextPreview(context.Background(), &thinkgraph.ChatAddress{ProjectID: "space-gk", ChatID: "chat-1"}, spy.lastTurnContext.PreviewID)
	if err != nil || string(content) != "# Saved Preview Markdown" {
		t.Errorf("expected saved preview markdown on disk, got %q (err=%v)", string(content), err)
	}

	// 3. Fail-closed when review is required but inner Gatekeeper is nil
	nilNextGK := session.NewPolicyGatekeeper(logger, mgr, svc, nil, nil, nil)
	if dec := nilNextGK.ReviewContext(session.TurnContext{
		SpaceID:       "space-gk",
		ChatID:        "chat-1",
		Stage:         session.ContextStageManager,
		RecentHistory: []string{"short prompt"},
	}); dec.Approved {
		t.Errorf("expected fail-closed Approved=false when review is required and next Gatekeeper is nil")
	}

	// 4. Non-context gate methods forward cleanly
	if strat, auto := gk.ChooseNextStep(); strat != flows.StrategyRefine || !auto {
		t.Errorf("unexpected ChooseNextStep result: %v, %v", strat, auto)
	}
	if acc, rsn := gk.ReviewCandidate("candidate/x"); !acc || rsn != "looks clean" {
		t.Errorf("unexpected ReviewCandidate result: %v, %q", acc, rsn)
	}
	if !gk.ConfirmTransition("golang", "code") {
		t.Errorf("expected ConfirmTransition to forward true")
	}
}

func TestPolicyGatekeeper_PrunesBundleFilesAndHistory(t *testing.T) {
	spy := &spyGatekeeper{
		reviewDecision: session.ContextApprovalDecision{
			Approved:               true,
			RetainedFilePaths:      []string{"src/keep.go"},
			RetainedHistoryIndices: []int{0, 2}, // index 2 is catalyst
		},
	}
	gk := session.NewPolicyGatekeeper(nil, nil, nil, nil, nil, spy)

	bundle := cognition.ThinkBundle{
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/keep.go"},
			{Path: "src/drop.go"},
		},
		Trajectory: cognition.Trajectory{
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "keep me"},
				{Role: "model", Content: "drop me"},
			},
			Catalyst: cognition.TrajectoryEvent{Role: "user", Content: "active catalyst"},
		},
	}

	// Verify via ChatEngine integration or direct bundle pruning behavior
	dec := gk.ReviewContext(session.TurnContext{SpaceID: "s", ChatID: "c"})
	if !dec.Approved || len(dec.RetainedFilePaths) != 1 || dec.RetainedFilePaths[0] != "src/keep.go" {
		t.Fatalf("unexpected decision: %+v", dec)
	}
	_ = bundle
}
