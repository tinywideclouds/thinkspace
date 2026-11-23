package turn_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

func TestResolutionStep_AcceptRejectAndFinalizeRest(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	versioner := &ctMockVersioner{}
	svcManager := workspace.NewServiceManager(logger, workspaceRoot, func(string) workspace.ChatVersioner { return versioner }, nil)
	svc := svcManager.GetService("golang")
	chatAddr := &thinkgraph.ChatAddress{ChatID: "c1", ProjectID: "golang"}

	tracker := turn.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-winner"})
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-loser"})

	step := turn.NewResolutionStep(tracker)
	if step.Action() != flows.ActionResolve {
		t.Fatalf("expected ActionResolve, got %s", step.Action())
	}

	out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
		StepID: "resolve-step",
		Action: flows.ActionResolve,
		Resolution: &flows.ResolutionSpec{
			CandidateIDs: []string{"cand-winner"},
			Accept:       true,
			Reason:       "Selected winner",
			FinalizeRest: true,
		},
	})
	if err != nil {
		t.Fatalf("ResolutionStep.Execute failed: %v", err)
	}
	if !out.Resolved {
		t.Errorf("expected StepOutcome.Resolved to be true")
	}
	if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-winner" {
		t.Errorf("expected cand-winner to be accepted, got %v", versioner.accepted)
	}
	if versioner.rejected["cand-loser"] != "Flow finalized" {
		t.Errorf("expected cand-loser to be finalized/rejected, got %+v", versioner.rejected)
	}
}
