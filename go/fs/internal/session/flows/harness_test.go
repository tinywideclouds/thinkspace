package flows_test

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

type stubStepExecutor struct {
	action flows.FlowAction
	execFn func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error)
}

func (e *stubStepExecutor) Action() flows.FlowAction {
	return e.action
}

func (e *stubStepExecutor) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	return e.execFn(ctx, execCtx, directive)
}

type recordingTopologyObserver struct {
	startedCount   int
	completedSteps []flows.FlowAction
	completedSum   string
	failedSum      string
	failedTrace    string
}

func (o *recordingTopologyObserver) OnFlowStarted(context.Context, *flows.ExecutionContext) error {
	o.startedCount++
	return nil
}

func (o *recordingTopologyObserver) OnStepCompleted(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective, _ flows.StepOutcome) error {
	o.completedSteps = append(o.completedSteps, directive.Action)
	return nil
}

func (o *recordingTopologyObserver) OnFlowCompleted(_ context.Context, _ *flows.ExecutionContext, summary string) error {
	o.completedSum = summary
	return nil
}

func (o *recordingTopologyObserver) OnFlowFailed(_ context.Context, _ *flows.ExecutionContext, summary string, errTrace string) error {
	o.failedSum = summary
	o.failedTrace = errTrace
	return nil
}

type planAndExecuteTestFlow struct{}

func (f *planAndExecuteTestFlow) Name() string  { return "PlanAndExecute" }
func (f *planAndExecuteTestFlow) MaxSteps() int { return 10 }
func (f *planAndExecuteTestFlow) Next(state flows.FlowState) flows.FlowDirective {
	if !state.CompletedSteps["plan"] {
		return flows.FlowDirective{
			StepID: "plan",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:   "manager",
				Prompt: "Draft implementation plan",
			},
		}
	}
	if state.PlanApproved == nil {
		return flows.FlowDirective{
			StepID: "approve_plan",
			Action: flows.ActionGate,
			Gate: &flows.GateSpec{
				Kind:   flows.GateKindApproval,
				Prompt: state.StepOutputs["plan"].Text,
			},
		}
	}
	if !*state.PlanApproved {
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Summary: "Plan rejected: " + state.ApprovalReason,
		}
	}
	if len(state.Candidates) == 0 {
		return flows.FlowDirective{
			StepID: "execute",
			Action: flows.ActionSpawnAgents,
			Tasks: []flows.SubAgentTask{
				{AgentID: "agent-1", Instruction: state.StepOutputs["plan"].Text},
			},
		}
	}
	if !state.ResolutionDone {
		return flows.FlowDirective{
			StepID: "resolve",
			Action: flows.ActionResolve,
			Resolution: &flows.ResolutionSpec{
				CandidateIDs: []string{state.Candidates[0].ID},
				Accept:       true,
				Reason:       "Approved plan executed",
			},
		}
	}
	return flows.FlowDirective{
		Action:  flows.ActionFinish,
		Summary: "Completed approved plan",
	}
}
