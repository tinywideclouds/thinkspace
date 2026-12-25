package gate_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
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

	fallbackCalls    int
	lastFallbackReq  gate.ModelFallbackRequest
	fallbackDecision gate.ModelFallbackDecision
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

func (s *spyGatekeeper) ResolveModelFallback(req gate.ModelFallbackRequest) gate.ModelFallbackDecision {
	s.fallbackCalls++
	s.lastFallbackReq = req
	return s.fallbackDecision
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

func TestPolicyGatekeeper_ModelFallbackPoliciesLeasesAndErrorLogging(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	svc := mgr.GetService("space-fb")

	spy := &spyGatekeeper{
		fallbackDecision: gate.ModelFallbackDecision{
			Action: gate.ModelFallbackUseFallback,
			Scope:  gate.FallbackScopeNextHour,
		},
	}
	gk := gate.NewPolicyGatekeeper(logger, mgr, svc, nil, nil, spy)

	req := gate.ModelFallbackRequest{
		SpaceID:       "space-fb",
		ChatID:        "chat-1",
		Role:          "manager",
		PrimaryModel:  "gemini-4-carbon",
		FallbackModel: "gemini-4-helium",
		Reason:        "503 Service Unavailable",
	}

	// 1. Default unset policy prompts inner gatekeeper and persists the chosen 1-hour lease
	dec1 := gk.ResolveModelFallback(req)
	if spy.fallbackCalls != 1 || dec1.Action != gate.ModelFallbackUseFallback {
		t.Fatalf("expected interactive ResolveModelFallback call, got calls=%d dec=%+v", spy.fallbackCalls, dec1)
	}

	saved, err := mgr.GetSpaceSettings("space-fb")
	if err != nil {
		t.Fatalf("GetSpaceSettings failed: %v", err)
	}
	if saved.LLMFallback.Policy != "lease" || saved.LLMFallback.Until == "" {
		t.Fatalf("expected persisted LLMFallback lease, got %+v", saved.LLMFallback)
	}

	// 2. Subsequent failure while lease is active auto-resolves WITHOUT prompting inner gatekeeper
	dec2 := gk.ResolveModelFallback(req)
	if spy.fallbackCalls != 1 {
		t.Fatalf("expected active lease to bypass inner gatekeeper, got calls=%d", spy.fallbackCalls)
	}
	if dec2.Action != gate.ModelFallbackUseFallback || !dec2.AutoResolved || !strings.HasPrefix(dec2.LeaseSummary, "until ") {
		t.Errorf("unexpected auto-resolved lease decision: %+v", dec2)
	}

	// 3. Expired lease automatically reverts to interactive prompt
	past := time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)
	if err := mgr.UpdateSpaceSettings("space-fb", func(s *thinkspace.SpaceSettings) {
		s.LLMFallback = thinkspace.LLMFallbackSettings{
			Policy: "lease",
			Until:  past,
		}
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings(expired) failed: %v", err)
	}

	spy.fallbackDecision = gate.ModelFallbackDecision{
		Action: gate.ModelFallbackRetryPrimary,
		Scope:  gate.FallbackScopeAsk,
	}
	dec3 := gk.ResolveModelFallback(req)
	if spy.fallbackCalls != 2 || dec3.Action != gate.ModelFallbackRetryPrimary {
		t.Fatalf("expected expired lease to prompt inner gatekeeper again, calls=%d dec=%+v", spy.fallbackCalls, dec3)
	}

	// 4. Disabled policy cancels fallback immediately without prompting
	if err := mgr.UpdateSpaceSettings("space-fb", func(s *thinkspace.SpaceSettings) {
		s.LLMFallback = thinkspace.LLMFallbackSettings{Disabled: true, Policy: "disabled"}
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings(disabled) failed: %v", err)
	}
	dec4 := gk.ResolveModelFallback(req)
	if spy.fallbackCalls != 2 || dec4.Action != gate.ModelFallbackCancel || !dec4.AutoResolved {
		t.Errorf("expected disabled fallback to auto-cancel without prompting, calls=%d dec=%+v", spy.fallbackCalls, dec4)
	}

	// 5. Corrupt settings.json logs warnings instead of silently swallowing errors
	corruptSpace := "space-corrupt"
	corruptDir := filepath.Join(baseRoot, corruptSpace)
	if err := os.MkdirAll(corruptDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "settings.json"), []byte("{not-json"), 0644); err != nil {
		t.Fatalf("WriteFile(corrupt settings.json) failed: %v", err)
	}

	logBuf.Reset()
	_ = gk.GuidedAutoContinueSeconds(corruptSpace)
	_ = gk.ResolveModelFallback(gate.ModelFallbackRequest{
		SpaceID:       corruptSpace,
		PrimaryModel:  "m1",
		FallbackModel: "m2",
	})
	logged := logBuf.String()
	if !strings.Contains(logged, "failed loading space settings for GuidedAutoContinueSeconds") {
		t.Errorf("expected warning log when GuidedAutoContinueSeconds encounters corrupt settings.json, got:\n%s", logged)
	}
	if !strings.Contains(logged, "failed loading space settings for model fallback gate") {
		t.Errorf("expected warning log when ResolveModelFallback encounters corrupt settings.json, got:\n%s", logged)
	}
}

func TestApplyContextGateTracked_PrunesFilesHistoryAndFailsClosedIfCatalystDropped(t *testing.T) {
	ev0 := uuid.NewV7()
	ev1 := uuid.NewV7()

	b := &cognition.ThinkBundle{
		Trajectory: cognition.Trajectory{
			WorkingMemory: []cognition.TrajectoryEvent{
				{ID: ev0, Role: "user", Content: "Keep me"},
				{ID: ev1, Role: "model", Content: "Drop me"},
			},
			Catalyst: cognition.TrajectoryEvent{
				ID:      uuid.NewV7(),
				Role:    "user",
				Content: "Active catalyst",
			},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "keep.go", Content: "package a"},
			{Path: "drop.go", Content: "package b"},
		},
	}

	spy := &spyGatekeeper{
		reviewDecision: gate.ContextApprovalDecision{
			Approved:               true,
			RetainedFilePaths:      []string{"keep.go"},
			RetainedHistoryIndices: []int{0, 2}, // retain WorkingMemory[0] and Catalyst (index 2)
		},
	}

	approved, droppedNodes, droppedFiles := gate.ApplyContextGateTracked(spy, gate.TurnContext{}, b)
	if !approved {
		t.Fatalf("expected approval when catalyst index 2 is retained")
	}
	if len(droppedNodes) != 1 || droppedNodes[0] != ev1 {
		t.Errorf("expected droppedNodes [%s], got %v", ev1, droppedNodes)
	}
	if len(droppedFiles) != 1 || droppedFiles[0] != "drop.go" {
		t.Errorf("expected droppedFiles ['drop.go'], got %v", droppedFiles)
	}
	if len(b.Workbench) != 1 || b.Workbench[0].Path != "keep.go" {
		t.Errorf("expected pruned workbench ['keep.go'], got %+v", b.Workbench)
	}
	if len(b.Trajectory.WorkingMemory) != 1 || b.Trajectory.WorkingMemory[0].ID != ev0 {
		t.Errorf("expected pruned working memory [%s], got %+v", ev0, b.Trajectory.WorkingMemory)
	}

	// Dropping the catalyst index must abort the turn safely rather than firing an empty prompt
	spyDropCatalyst := &spyGatekeeper{
		reviewDecision: gate.ContextApprovalDecision{
			Approved:               true,
			RetainedHistoryIndices: []int{0}, // catalyst index 1 omitted!
		},
	}
	approved2, _, _ := gate.ApplyContextGateTracked(spyDropCatalyst, gate.TurnContext{}, b)
	if approved2 {
		t.Errorf("expected ApplyContextGateTracked to return approved=false when catalyst index is dropped")
	}
}

func TestApplyContextGateWithDigests_PrunesPartitionedDigestsAndTracksDroppedDigestIDs(t *testing.T) {
	stickyID := uuid.NewV7()
	d1ID := uuid.NewV7()
	d2ID := uuid.NewV7()

	b := &cognition.ThinkBundle{
		ContextStrategy: "medium",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky rule"},
			RecalledMemory: []string{"[CONTEXT HORIZON METADATA]\n", "Digest 1 summary", "Digest 2 summary"},
			Catalyst:       cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "Question"},
		},
	}

	activeDigests := []thinkgraph.DigestMeta{
		{ID: stickyID, Summary: "Sticky rule", IsSticky: true},
		{ID: d1ID, Summary: "Digest 1 summary"},
		{ID: d2ID, Summary: "Digest 2 summary"},
	}

	// CombinedLongTermMemory indices: 0="Sticky rule", 1="[CONTEXT HORIZON METADATA]\n", 2="Digest 1 summary", 3="Digest 2 summary"
	// Retain index 0 (Sticky) and index 3 (Digest 2), dropping index 1 and index 2 (Digest 1).
	spy := &spyGatekeeper{
		reviewDecision: gate.ContextApprovalDecision{
			Approved:              true,
			RetainedDigestIndices: []int{0, 3},
		},
	}

	tc := gate.ProjectTurnContext("sp", "ch", uuid.NewV7(), gate.ContextStageManager, b, thinkgraph.AttentionFocus{})
	if len(tc.LongTermMemory) != 4 {
		t.Fatalf("expected 4 projected LongTermMemory items, got %d", len(tc.LongTermMemory))
	}

	approved, droppedDigests, _, _ := gate.ApplyContextGateWithDigests(spy, tc, b, activeDigests)
	if !approved {
		t.Fatalf("expected approval")
	}
	if len(droppedDigests) != 1 || droppedDigests[0] != d1ID {
		t.Errorf("expected droppedDigestIDs [%s], got %v", d1ID, droppedDigests)
	}
	if len(b.Trajectory.StableMemory) != 1 || b.Trajectory.StableMemory[0] != "Sticky rule" {
		t.Errorf("expected StableMemory ['Sticky rule'] preserved, got %v", b.Trajectory.StableMemory)
	}
	if len(b.Trajectory.RecalledMemory) != 1 || b.Trajectory.RecalledMemory[0] != "Digest 2 summary" {
		t.Errorf("expected RecalledMemory ['Digest 2 summary'] preserved, got %v", b.Trajectory.RecalledMemory)
	}
	if len(b.Trajectory.LongTermMemory) != 2 {
		t.Errorf("expected synchronized LongTermMemory len 2, got %v", b.Trajectory.LongTermMemory)
	}
}