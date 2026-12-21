package flows_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestEpicFinalResolutionFlow_Transitions(t *testing.T) {
	flow := flows.NewEpicFinalResolutionFlow(flows.EpicFinalResolutionConfig{
		CandidateID:          "cand-epic-final",
		Summary:              "Epic completed (3 package(s) merged).",
		ContextDigest:        "Epic Goal: Modularize session",
		AssistedReviewPrompt: "Review staged epic candidate.",
	})

	// 1. Auto-challenge runs before strategy request
	autoDir := flow.Next(flows.FlowState{
		AutoChallengeBeforeReview: true,
		ChallengeRetention:        "ephemeral",
	})
	if autoDir.Action != flows.ActionChallenge || autoDir.Challenge == nil || autoDir.Challenge.CandidateID != "cand-epic-final" {
		t.Fatalf("expected ActionChallenge on cand-epic-final, got %+v", autoDir)
	}

	// 2. Assisted Review runs milestone_summary then manual review
	revStep1 := flow.Next(flows.FlowState{
		ChallengeDone:  true,
		UserStrategy:   flows.StrategyReview,
		CompletedSteps: map[string]bool{},
	})
	if revStep1.Action != flows.ActionRunLLM || revStep1.Cognition == nil || revStep1.Cognition.Role != "milestone_summary" {
		t.Fatalf("expected milestone_summary LLM step for StrategyReview, got %+v", revStep1)
	}

	revStep2 := flow.Next(flows.FlowState{
		ChallengeDone:  true,
		UserStrategy:   flows.StrategyReview,
		CompletedSteps: map[string]bool{"epic_assisted_review": true},
	})
	if revStep2.Action != flows.ActionManualReview {
		t.Fatalf("expected ActionManualReview after assisted summary, got %+v", revStep2)
	}

	// 3. Skip explicitly rejects squashed candidate before finishing
	skipStep1 := flow.Next(flows.FlowState{
		UserStrategy: flows.StrategySkip,
	})
	if skipStep1.Action != flows.ActionResolve || skipStep1.Resolution == nil || skipStep1.Resolution.Accept {
		t.Fatalf("expected explicit reject ActionResolve on StrategySkip, got %+v", skipStep1)
	}

	skipStep2 := flow.Next(flows.FlowState{
		UserStrategy:   flows.StrategySkip,
		ResolutionDone: true,
	})
	if skipStep2.Action != flows.ActionFinish {
		t.Fatalf("expected ActionFinish after cancel resolution, got %+v", skipStep2)
	}
}
