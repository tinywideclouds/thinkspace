package gate_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type spyGatekeeper struct {
	reviewCalled     bool
	lastTurnContext  gate.TurnContext
	reviewDecision   gate.ContextApprovalDecision
	strategy         flows.FlowStrategy
	autoAccept       bool
	selectedBranch   string
	candidateAccept  bool
	candidateReason  string
	lastRosterPrompt string
	lastRoster       []gate.CandidateReviewOption
	transitionAccept bool
}

func (s *spyGatekeeper) ReviewContext(turnContext gate.TurnContext) gate.ContextApprovalDecision {
	s.reviewCalled = true
	s.lastTurnContext = turnContext
	return s.reviewDecision
}

func (s *spyGatekeeper) ChooseNextStep() (flows.FlowStrategy, bool) {
	return s.strategy, s.autoAccept
}

func (s *spyGatekeeper) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	s.lastRosterPrompt = prompt
	s.lastRoster = append([]gate.CandidateReviewOption(nil), options...)

	selected := ""
	if s.candidateAccept {
		if s.selectedBranch != "" {
			selected = s.selectedBranch
		} else if len(options) > 0 {
			selected = options[0].BranchRef
		}
	}
	return gate.CandidateReviewSelection{
		SelectedBranch: selected,
		Accepted:       s.candidateAccept,
		Reason:         s.candidateReason,
	}
}

func (s *spyGatekeeper) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return s.transitionAccept
}

func TestPolicyGatekeeper_ThresholdBypassAndPreviewSave(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	svc := mgr.GetService("space-gk")

	if err := mgr.UpdateSpaceSettings("space-gk", func(s *thinkspace.SpaceSettings) {
		s.ReviewPolicy.Active = true
		s.ReviewPolicy.MinTokens = 5000
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	spy := &spyGatekeeper{
		reviewDecision:   gate.ContextApprovalDecision{Approved: false},
		strategy:         flows.StrategyRefine,
		autoAccept:       true,
		selectedBranch:   "candidate/cand-2",
		candidateAccept:  true,
		candidateReason:  "looks clean",
		transitionAccept: true,
	}
	gk := gate.NewPolicyGatekeeper(logger, mgr, svc, nil, nil, spy)

	decision := gk.ReviewContext(gate.TurnContext{
		SpaceID:         "space-gk",
		ChatID:          "chat-1",
		Stage:           gate.ContextStageManager,
		RecentHistory:   []string{"short prompt"},
		PreviewMarkdown: "# Preview",
	})
	if !decision.Approved {
		t.Errorf("expected PolicyGatekeeper to auto-approve below token threshold")
	}
	if spy.reviewCalled {
		t.Errorf("expected inner Gatekeeper not to be called when below threshold")
	}

	if err := mgr.UpdateSpaceSettings("space-gk", func(s *thinkspace.SpaceSettings) {
		s.ReviewPolicy.MinTokens = 1
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	spy.reviewDecision = gate.ContextApprovalDecision{Approved: true}
	decision = gk.ReviewContext(gate.TurnContext{
		SpaceID:         "space-gk",
		ChatID:          "chat-1",
		Stage:           gate.ContextStageManager,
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

	nilNextGK := gate.NewPolicyGatekeeper(logger, mgr, svc, nil, nil, nil)
	if dec := nilNextGK.ReviewContext(gate.TurnContext{
		SpaceID:       "space-gk",
		ChatID:        "chat-1",
		Stage:         gate.ContextStageManager,
		RecentHistory: []string{"short prompt"},
	}); dec.Approved {
		t.Errorf("expected fail-closed Approved=false when review is required and next Gatekeeper is nil")
	}
	if nilSel := nilNextGK.ReviewCandidateRoster("Pick", []gate.CandidateReviewOption{{CandidateID: "x", BranchRef: "candidate/x"}}); nilSel.Accepted {
		t.Errorf("expected Accepted=false when next Gatekeeper is nil")
	}

	if strat, auto := gk.ChooseNextStep(); strat != flows.StrategyRefine || !auto {
		t.Errorf("unexpected ChooseNextStep result: %v, %v", strat, auto)
	}
	sel := gk.ReviewCandidateRoster("Pick winner", []gate.CandidateReviewOption{
		{CandidateID: "cand-1", BranchRef: "candidate/cand-1", Passed: true},
		{CandidateID: "cand-2", BranchRef: "candidate/cand-2", Passed: true},
	})
	if !sel.Accepted || sel.SelectedBranch != "candidate/cand-2" || sel.Reason != "looks clean" {
		t.Errorf("unexpected ReviewCandidateRoster result: %+v", sel)
	}
	if !gk.ConfirmTransition("golang", "code") {
		t.Errorf("expected ConfirmTransition to forward true")
	}
}
