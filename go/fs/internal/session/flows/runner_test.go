package flows_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"uuid"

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

func (o *recordingTopologyObserver) OnFlowStarted(ctx context.Context, execCtx *flows.ExecutionContext) error {
	o.startedCount++
	return nil
}

func (o *recordingTopologyObserver) OnStepCompleted(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective, outcome flows.StepOutcome) error {
	o.completedSteps = append(o.completedSteps, directive.Action)
	return nil
}

func (o *recordingTopologyObserver) OnFlowCompleted(ctx context.Context, execCtx *flows.ExecutionContext, summary string) error {
	o.completedSum = summary
	return nil
}

func (o *recordingTopologyObserver) OnFlowFailed(ctx context.Context, execCtx *flows.ExecutionContext, summary string, errTrace string) error {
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

func TestFlowRunner_ExecutesMultiStepFlowAndFoldsState(t *testing.T) {
	ctx := context.Background()
	observer := &recordingTopologyObserver{}

	approved := true
	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Text:   "1. Add auth middleware\n2. Add tests",
				NodeID: uuid.NewV7(),
			}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if !strings.Contains(directive.Gate.Prompt, "Add auth middleware") {
				t.Errorf("expected GateSpec.Prompt to receive prior LLM plan output, got %q", directive.Gate.Prompt)
			}
			return flows.StepOutcome{
				Approved: &approved,
				Reason:   "LGTM",
			}, nil
		},
	}
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{
					{ID: "cand-plan-1", AgentID: "agent-1", Passed: true},
				},
			}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if len(directive.Resolution.CandidateIDs) != 1 || directive.Resolution.CandidateIDs[0] != "cand-plan-1" {
				t.Errorf("unexpected candidate IDs in resolution directive: %v", directive.Resolution.CandidateIDs)
			}
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, observer, llmExec, gateExec, workersExec, resolveExec)
	execCtx := &flows.ExecutionContext{EmitLifecycle: true}

	res, err := runner.Run(ctx, &planAndExecuteTestFlow{}, execCtx, flows.FlowState{Prompt: "Secure the API"})
	if err != nil {
		t.Fatalf("FlowRunner.Run failed: %v", err)
	}

	if res.Summary != "Completed approved plan" {
		t.Errorf("expected summary 'Completed approved plan', got %q", res.Summary)
	}
	if res.Steps != 4 {
		t.Errorf("expected 4 executed steps, got %d", res.Steps)
	}
	if observer.startedCount != 1 || observer.completedSum != "Completed approved plan" {
		t.Errorf("unexpected observer lifecycle callbacks: started=%d completed=%q", observer.startedCount, observer.completedSum)
	}
	if len(observer.completedSteps) != 4 {
		t.Errorf("expected 4 OnStepCompleted callbacks, got %v", observer.completedSteps)
	}
}

func TestFlowRunner_NestedSubFlowExecution(t *testing.T) {
	ctx := context.Background()
	observer := &recordingTopologyObserver{}

	childFlow := flows.NewFanOutFlow(nil, flows.FanOutConfig{MaxSteps: 5})
	parentFlow := &parentDelegatingFlow{child: childFlow}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-sub-1", AgentID: "agent-1", Passed: true}},
			}, nil
		},
	}
	strategyExec := &stubStepExecutor{
		action: flows.ActionRequestStrategy,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Strategy: flows.StrategySkip}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, observer, workersExec, strategyExec)
	execCtx := &flows.ExecutionContext{EmitLifecycle: true}

	res, err := runner.Run(ctx, parentFlow, execCtx, flows.FlowState{
		InitialTasks: []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Draft"}},
	})
	if err != nil {
		t.Fatalf("nested sub-flow Run failed: %v", err)
	}
	if observer.startedCount != 1 {
		t.Errorf("expected only outer flow to emit OnFlowStarted once, got %d", observer.startedCount)
	}
	if len(res.State.Candidates) != 1 || res.State.Candidates[0].ID != "cand-sub-1" {
		t.Errorf("expected child flow candidates to fold back into parent FlowState, got %+v", res.State.Candidates)
	}
}

type parentDelegatingFlow struct {
	child flows.Flow
}

func (f *parentDelegatingFlow) Name() string  { return "ParentDelegating" }
func (f *parentDelegatingFlow) MaxSteps() int { return 5 }
func (f *parentDelegatingFlow) Next(state flows.FlowState) flows.FlowDirective {
	if !state.CompletedSteps["delegate"] {
		return flows.FlowDirective{
			StepID:  "delegate",
			Action:  flows.ActionSubFlow,
			SubFlow: f.child,
		}
	}
	return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Parent finished"}
}

type infiniteLoopFlow struct{}

func (f *infiniteLoopFlow) Name() string  { return "InfiniteLoop" }
func (f *infiniteLoopFlow) MaxSteps() int { return 3 }
func (f *infiniteLoopFlow) Next(state flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionRunLLM}
}

func TestFlowRunner_ErrorMissingExecutorAndMaxSteps(t *testing.T) {
	ctx := context.Background()

	t.Run("Missing Executor Notifies Failure", func(t *testing.T) {
		observer := &recordingTopologyObserver{}
		runner := flows.NewFlowRunner(nil, observer)
		_, err := runner.Run(ctx, &infiniteLoopFlow{}, &flows.ExecutionContext{EmitLifecycle: true}, flows.FlowState{})
		if err == nil || !strings.Contains(err.Error(), "no StepExecutor registered") {
			t.Fatalf("expected missing StepExecutor error, got: %v", err)
		}
		if observer.failedSum != "Missing step executor." {
			t.Errorf("expected OnFlowFailed with 'Missing step executor.', got %q", observer.failedSum)
		}
	})

	t.Run("Executor Error Propagates", func(t *testing.T) {
		observer := &recordingTopologyObserver{}
		failingExec := &stubStepExecutor{
			action: flows.ActionRunLLM,
			execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{}, errors.New("upstream model timeout")
			},
		}
		runner := flows.NewFlowRunner(nil, observer, failingExec)
		_, err := runner.Run(ctx, &infiniteLoopFlow{}, &flows.ExecutionContext{EmitLifecycle: true}, flows.FlowState{})
		if err == nil || !strings.Contains(err.Error(), "upstream model timeout") {
			t.Fatalf("expected executor error to propagate, got: %v", err)
		}
		if observer.failedTrace != "upstream model timeout" {
			t.Errorf("expected OnFlowFailed trace 'upstream model timeout', got %q", observer.failedTrace)
		}
	})

	t.Run("Enforces MaxSteps Bound", func(t *testing.T) {
		observer := &recordingTopologyObserver{}
		noopLLM := &stubStepExecutor{
			action: flows.ActionRunLLM,
			execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Text: "tick"}, nil
			},
		}
		runner := flows.NewFlowRunner(nil, observer, noopLLM)
		_, err := runner.Run(ctx, &infiniteLoopFlow{}, &flows.ExecutionContext{EmitLifecycle: true}, flows.FlowState{})
		if err == nil || !strings.Contains(err.Error(), "exceeded its maximum execution limit of 3 steps") {
			t.Fatalf("expected MaxSteps error, got: %v", err)
		}
		if observer.failedSum != "Flow step limit exceeded." {
			t.Errorf("expected OnFlowFailed 'Flow step limit exceeded.', got %q", observer.failedSum)
		}
	})
}
