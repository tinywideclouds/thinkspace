package flows_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestFlowRunner_ExecutesMultiStepFlowAndFoldsState(t *testing.T) {
	ctx := context.Background()
	observer := &recordingTopologyObserver{}

	approved := true
	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Text:   "1. Add auth middleware\n2. Add tests",
				NodeID: uuid.NewV7(),
			}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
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
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{
					{ID: "cand-plan-1", AgentID: "agent-1", Passed: true},
				},
			}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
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

func TestFlowRunner_NestedSubFlowExecution(t *testing.T) {
	ctx := context.Background()
	observer := &recordingTopologyObserver{}

	childFlow := flows.NewFanOutFlow(nil, flows.FanOutConfig{MaxSteps: 5})
	parentFlow := &parentDelegatingFlow{child: childFlow}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-sub-1", AgentID: "agent-1", Passed: true}},
			}, nil
		},
	}
	manualReviewExec := &stubStepExecutor{
		action: flows.ActionManualReview,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, observer, workersExec, manualReviewExec)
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

type infiniteLoopFlow struct{}

func (f *infiniteLoopFlow) Name() string  { return "InfiniteLoop" }
func (f *infiniteLoopFlow) MaxSteps() int { return 3 }
func (f *infiniteLoopFlow) Next(flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionRunLLM}
}

func TestFlowRunner_ErrorAbortMissingExecutorAndMaxSteps(t *testing.T) {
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
			execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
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

	t.Run("Aborted Step Notifies OnFlowFailed So Lifecycle Never Hangs In RUNNING", func(t *testing.T) {
		observer := &recordingTopologyObserver{}
		abortingLLM := &stubStepExecutor{
			action: flows.ActionRunLLM,
			execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Aborted: true, Text: "Context review cancelled", Reason: "User aborted"}, nil
			},
		}
		runner := flows.NewFlowRunner(nil, observer, abortingLLM)
		_, err := runner.Run(ctx, &planAndExecuteTestFlow{}, &flows.ExecutionContext{EmitLifecycle: true}, flows.FlowState{})
		if err != nil {
			t.Fatalf("unexpected error on clean abort: %v", err)
		}
		if observer.failedSum != "Context review cancelled" {
			t.Errorf("expected OnFlowFailed called on aborted lifecycle flow, got failedSum=%q", observer.failedSum)
		}
	})

	t.Run("Enforces MaxSteps Bound", func(t *testing.T) {
		observer := &recordingTopologyObserver{}
		noopLLM := &stubStepExecutor{
			action: flows.ActionRunLLM,
			execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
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
