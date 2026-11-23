package turn_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

func TestSubFlowStep_CreatesScopedSubGraphAndEvictsOnExit(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	versioner := &ctMockVersioner{}
	svcManager := workspace.NewServiceManager(logger, workspaceRoot, func(string) workspace.ChatVersioner { return versioner }, nil)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-subflow",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	childFlow := flows.NewFanOutFlow(logger, flows.FanOutConfig{MaxSteps: 5})

	var capturedFlowAddr *thinkgraph.ChatAddress
	step := turn.NewSubFlowStep(logger, sess, svc, nil, func(pAddr, fAddr *thinkgraph.ChatAddress, tr *turn.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
		capturedFlowAddr = fAddr
		tr.RegisterCandidate(flows.Candidate{ID: "cand-unmerged"})
		return flows.NewFlowRunner(logger, dm,
			&inlineExecutor{action: flows.ActionSpawnAgents, fn: func(ctx context.Context, execCtx *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Candidates: []flows.Candidate{{ID: "cand-unmerged", Passed: true}}}, nil
			}},
			&inlineExecutor{action: flows.ActionRequestStrategy, fn: func(ctx context.Context, execCtx *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Strategy: flows.StrategySkip}, nil
			}},
		)
	})

	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		TurnID:        uuid.NewV7(),
	}, flows.FlowDirective{
		StepID:  "delegate",
		Action:  flows.ActionSubFlow,
		Summary: "Sub-flow execution",
		SubFlow: childFlow,
		SubFlowState: &flows.FlowState{
			InitialTasks: []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Task"}},
		},
	})
	if err != nil {
		t.Fatalf("SubFlowStep.Execute failed: %v", err)
	}
	if capturedFlowAddr == nil || !thinkgraph.IsFlowSubGraph(capturedFlowAddr.SubGraph.Name) {
		t.Fatalf("expected isolated flow-<uuid> subgraph address, got %+v", capturedFlowAddr)
	}
	if len(sess.evicted) != 1 || sess.evicted[0] != capturedFlowAddr.SubGraph.Name {
		t.Errorf("expected ephemeral flow subgraph to be evicted on exit, got %v", sess.evicted)
	}
	if versioner.rejected["cand-unmerged"] != "Superseded by synthesis" {
		t.Errorf("expected unresolved candidate to be finalized/rejected on SubFlowStep exit, got %+v", versioner.rejected)
	}
	if out.Strategy != flows.StrategySkip {
		t.Errorf("expected child flow strategy to propagate to SubFlowStep outcome, got %v", out.Strategy)
	}
}

type inlineExecutor struct {
	action flows.FlowAction
	fn     func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error)
}

func (e *inlineExecutor) Action() flows.FlowAction { return e.action }
func (e *inlineExecutor) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	return e.fn(ctx, execCtx, directive)
}
