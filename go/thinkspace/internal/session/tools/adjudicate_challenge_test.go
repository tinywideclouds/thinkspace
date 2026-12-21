package tools_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func TestAdjudicateChallengeTool_ExecuteAndValidation(t *testing.T) {
	tool := tools.NewAdjudicateChallengeTool()

	res, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.ChallengeVerdictField:     "real_bug",
			tools.ChallengeRationaleField:   "Concurrent calls to VerifyToken mutate shared map without lock.",
			tools.ChallengeBugCritiqueField: "Protect cache map with sync.RWMutex and add a unit test in token_test.go.",
			tools.ChallengeSummaryField:     "Adversarial race test caught unprotected map access in VerifyToken.",
		},
	})
	if err != nil {
		t.Fatalf("AdjudicateChallengeTool.Execute failed: %v", err)
	}

	sig, ok := res.Signal.(*signals.SignalAdjudicateChallenge)
	if !ok {
		t.Fatalf("expected *signals.SignalAdjudicateChallenge, got %T", res.Signal)
	}
	if sig.Decision.Verdict != flows.ChallengeVerdictRealBug {
		t.Errorf("expected Verdict=%q, got %q", flows.ChallengeVerdictRealBug, sig.Decision.Verdict)
	}
	if sig.Decision.BugCritique == "" {
		t.Errorf("expected non-empty BugCritique")
	}

	ambigRes, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.ChallengeVerdictField:   "spec_ambiguity",
			tools.ChallengeRationaleField: "Spec allowed 400; test demanded 422.",
			tools.ChallengeSummaryField:   "Discarded false-positive HTTP status assertion.",
		},
	})
	if err != nil {
		t.Fatalf("spec_ambiguity Execute failed: %v", err)
	}
	ambigSig := ambigRes.Signal.(*signals.SignalAdjudicateChallenge)
	if ambigSig.Decision.Verdict != flows.ChallengeVerdictSpecAmbiguity {
		t.Errorf("expected spec_ambiguity verdict, got %q", ambigSig.Decision.Verdict)
	}

	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{tools.ChallengeVerdictField: "unknown", tools.ChallengeRationaleField: "x"},
	}); err == nil {
		t.Errorf("expected error on unknown verdict")
	}

	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{tools.ChallengeVerdictField: "real_bug"},
	}); err == nil {
		t.Errorf("expected error when rationale and summary are both empty")
	}
}
