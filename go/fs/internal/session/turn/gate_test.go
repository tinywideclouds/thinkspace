package turn_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

func TestGateStep_StrategyApprovalAndCandidateReview(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	versioner := &ctMockVersioner{}
	svcManager := workspace.NewServiceManager(logger, workspaceRoot, func(string) workspace.ChatVersioner { return versioner }, graphDB)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-gate",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-gate",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Gate test"}, nil)

	t.Run("Strategy Gate Records Options Node And Strategy Choice", func(t *testing.T) {
		spy := &spyGatekeeper{strategy: flows.StrategyRefine, autoAccept: true}
		step := turn.NewGateStep(flows.ActionRequestStrategy, nil, nil, diamond, nil, spy)

		out, err := step.Execute(ctx, &flows.ExecutionContext{
			State: flows.FlowState{LastJoinNodeID: uuid.NewV7()},
		}, flows.FlowDirective{
			StepID: "strategy-step",
			Action: flows.ActionRequestStrategy,
		})
		if err != nil {
			t.Fatalf("GateStep(Strategy) failed: %v", err)
		}
		if out.Strategy != flows.StrategyRefine || !out.AutoAccept || out.OptionsID == uuid.Nil() {
			t.Errorf("unexpected strategy outcome: %+v", out)
		}
	})

	t.Run("Approval Gate Evaluates Plan Confirmation", func(t *testing.T) {
		spy := &spyGatekeeper{transitionAccept: false}
		step := turn.NewGateStep(flows.ActionGate, nil, nil, diamond, nil, spy)

		out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
			StepID: "approve-step",
			Action: flows.ActionGate,
			Gate:   &flows.GateSpec{Kind: flows.GateKindApproval, Prompt: "Draft plan"},
		})
		if err != nil {
			t.Fatalf("GateStep(Approval) failed: %v", err)
		}
		if out.Approved == nil || *out.Approved {
			t.Errorf("expected Approved=false when denied, got %+v", out.Approved)
		}
	})

	t.Run("Candidate Review Gate Resolves Tracked Branches", func(t *testing.T) {
		tracker := turn.NewCandidateTracker(svc, parentAddr)
		cand := flows.Candidate{ID: "cand-manual-1", AgentID: "agent-1"}
		tracker.RegisterCandidate(cand)

		spy := &spyGatekeeper{candidateAccept: true, candidateReason: "LGTM"}
		step := turn.NewGateStep(flows.ActionManualReview, nil, tracker, diamond, nil, spy)

		out, err := step.Execute(ctx, &flows.ExecutionContext{
			State: flows.FlowState{
				LastJoinNodeID: uuid.NewV7(),
				Candidates:     []flows.Candidate{cand},
			},
		}, flows.FlowDirective{
			StepID: "review-step",
			Action: flows.ActionManualReview,
		})
		if err != nil {
			t.Fatalf("GateStep(ManualReview) failed: %v", err)
		}
		if !out.Resolved {
			t.Errorf("expected Resolved=true")
		}
		if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-manual-1" {
			t.Errorf("expected cand-manual-1 to be accepted, got %v", versioner.accepted)
		}
	})
}
