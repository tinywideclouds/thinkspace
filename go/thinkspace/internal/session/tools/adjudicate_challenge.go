package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

const AdjudicateChallenge ToolName = "adjudicate_challenge"

const (
	ChallengeVerdictField     = "verdict"
	ChallengeRationaleField   = "rationale"
	ChallengeBugCritiqueField = "bug_critique"
	ChallengeSummaryField     = "summary"
)

type AdjudicateChallengeRequest struct {
	Verdict     string `json:"verdict"`
	Rationale   string `json:"rationale"`
	BugCritique string `json:"bug_critique,omitempty"`
	Summary     string `json:"summary"`
}

// AdjudicateChallengeTool allows the arbitrator role to inspect a failing black-box adversarial
// test alongside the implementation and classify it as either a genuine bug ("real_bug") that
// requires a locked-test repair pass or a false positive from underspecified edge cases ("spec_ambiguity").
type AdjudicateChallengeTool struct{}

func NewAdjudicateChallengeTool() *AdjudicateChallengeTool {
	return &AdjudicateChallengeTool{}
}

func (t *AdjudicateChallengeTool) Name() ToolName {
	return AdjudicateChallenge
}

func (t *AdjudicateChallengeTool) DefaultDescription() string {
	return "Classify a failing adversarial black-box test run as either 'real_bug' (triggering an automated repair pass) or 'spec_ambiguity' (discarding the over-opinionated test)."
}

func (t *AdjudicateChallengeTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling adjudicate_challenge arguments: %w", err)
	}

	var req AdjudicateChallengeRequest
	if err := json.Unmarshal(argumentBytes, &req); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid adjudicate_challenge schema: %w", err)
	}

	var verdict flows.ChallengeVerdict
	switch strings.ToLower(strings.TrimSpace(req.Verdict)) {
	case string(flows.ChallengeVerdictRealBug):
		verdict = flows.ChallengeVerdictRealBug
	case string(flows.ChallengeVerdictSpecAmbiguity):
		verdict = flows.ChallengeVerdictSpecAmbiguity
	default:
		return ToolResponse{}, fmt.Errorf("adjudicate_challenge verdict must be 'real_bug' or 'spec_ambiguity', got %q", req.Verdict)
	}

	rationale := strings.TrimSpace(req.Rationale)
	summary := strings.TrimSpace(req.Summary)
	critique := strings.TrimSpace(req.BugCritique)

	if rationale == "" && summary == "" {
		if ec.Emitter != nil {
			ec.Emitter.Emit(telemetryChannelForAddress(ec.Address), telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Challenge arbitrator provided empty rationale and summary.",
			})
		}
		return ToolResponse{}, fmt.Errorf("adjudicate_challenge requires a non-empty rationale or summary")
	}
	if rationale == "" {
		rationale = summary
	}
	if summary == "" {
		summary = rationale
	}
	if verdict == flows.ChallengeVerdictRealBug && critique == "" {
		critique = rationale
	}

	decision := flows.ChallengeDecision{
		Verdict:     verdict,
		Rationale:   rationale,
		BugCritique: critique,
		Summary:     summary,
	}

	return ToolResponse{
		Signal:  &signals.SignalAdjudicateChallenge{Decision: decision},
		Content: summary,
	}, nil
}
