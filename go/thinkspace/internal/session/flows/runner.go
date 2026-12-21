package flows

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// ExecutionContext carries the graph coordinates, optional isolated VCS BaseBranch,
// current FlowState snapshot, and observability hooks for a FlowRunner execution.
type ExecutionContext struct {
	ParentAddress       *thinkgraph.ChatAddress
	FlowAddress         *thinkgraph.ChatAddress
	BaseBranch          string
	TurnID              uuid.UUID
	CatalystID          uuid.UUID
	FlowContext         FlowContext
	State               FlowState
	Emitter             telemetry.Emitter
	EmitLifecycle       bool
	DeferLifecycleStart bool
}

// StepExecutor executes a single primitive FlowDirective action.
type StepExecutor interface {
	Action() FlowAction
	Execute(ctx context.Context, execCtx *ExecutionContext, directive FlowDirective) (StepOutcome, error)
}

// TopologyObserver receives graph-projection lifecycle callbacks as FlowRunner advances through steps.
type TopologyObserver interface {
	OnFlowStarted(ctx context.Context, execCtx *ExecutionContext) error
	OnStepCompleted(ctx context.Context, execCtx *ExecutionContext, directive FlowDirective, outcome StepOutcome) error
	OnFlowCompleted(ctx context.Context, execCtx *ExecutionContext, summary string) error
	OnFlowFailed(ctx context.Context, execCtx *ExecutionContext, summary string, errTrace string) error
}

// NoOpTopologyObserver is a safe default TopologyObserver that performs no graph projection.
type NoOpTopologyObserver struct{}

func (NoOpTopologyObserver) OnFlowStarted(ctx context.Context, execCtx *ExecutionContext) error {
	return nil
}
func (NoOpTopologyObserver) OnStepCompleted(ctx context.Context, execCtx *ExecutionContext, directive FlowDirective, outcome StepOutcome) error {
	return nil
}
func (NoOpTopologyObserver) OnFlowCompleted(ctx context.Context, execCtx *ExecutionContext, summary string) error {
	return nil
}
func (NoOpTopologyObserver) OnFlowFailed(ctx context.Context, execCtx *ExecutionContext, summary string, errTrace string) error {
	return nil
}

// FlowRunResult summarizes the terminal outcome and final FlowState of a FlowRunner execution.
type FlowRunResult struct {
	State   FlowState
	Summary string
	Steps   int
}

// FlowRunner is a stateless reducer interpreter that drives any Flow (hardened Go state machine
// or declarative YAML pipeline) by dispatching FlowDirectives to registered StepExecutors.
type FlowRunner struct {
	logger    *slog.Logger
	executors map[FlowAction]StepExecutor
	observer  TopologyObserver
}

func NewFlowRunner(logger *slog.Logger, observer TopologyObserver, executors ...StepExecutor) *FlowRunner {
	if observer == nil {
		observer = NoOpTopologyObserver{}
	}
	reg := make(map[FlowAction]StepExecutor, len(executors))
	for _, ex := range executors {
		if ex != nil {
			reg[ex.Action()] = ex
		}
	}
	return &FlowRunner{
		logger:    logger,
		executors: reg,
		observer:  observer,
	}
}

func (r *FlowRunner) notifyFlowFailed(ctx context.Context, execCtx *ExecutionContext, summary, trace string) {
	if execCtx == nil || !execCtx.EmitLifecycle || r.observer == nil {
		return
	}
	obsCtx := ctx
	if obsCtx == nil || obsCtx.Err() != nil {
		obsCtx = context.Background()
	}
	if err := r.observer.OnFlowFailed(obsCtx, execCtx, summary, trace); err != nil && r.logger != nil {
		r.logger.WarnContext(obsCtx, "failed recording flow failure on topology observer", "summary", summary, "error", err)
	}
}

func (r *FlowRunner) RegisterExecutor(executor StepExecutor) {
	if r == nil || executor == nil {
		return
	}
	if r.executors == nil {
		r.executors = make(map[FlowAction]StepExecutor)
	}
	r.executors[executor.Action()] = executor
}

func (r *FlowRunner) Run(ctx context.Context, flow Flow, execCtx *ExecutionContext, initialState FlowState) (FlowRunResult, error) {
	if flow == nil {
		return FlowRunResult{State: initialState}, fmt.Errorf("flow is nil")
	}
	if execCtx == nil {
		execCtx = &ExecutionContext{}
	}

	state := cloneFlowState(initialState)
	statefulFlow, hasStatefulHooks := flow.(StatefulFlow)

	maxSteps := flow.MaxSteps()
	if maxSteps <= 0 {
		maxSteps = 15
	}

	if execCtx.EmitLifecycle && !execCtx.DeferLifecycleStart {
		if err := r.observer.OnFlowStarted(ctx, execCtx); err != nil {
			return FlowRunResult{State: state}, fmt.Errorf("starting flow %q: %w", flow.Name(), err)
		}
	}

	for step := 0; step < maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			r.notifyFlowFailed(ctx, execCtx, "Flow cancelled.", err.Error())
			return FlowRunResult{State: state, Steps: step}, err
		}

		directive := flow.Next(state)
		if hasStatefulHooks {
			statefulFlow.ApplyDirective(&state, directive)
		} else {
			applyEpicDirective(&state, directive)
		}

		switch directive.Action {
		case ActionFinish:
			summary := strings.TrimSpace(directive.Summary)
			if summary == "" && state.LastStep != nil {
				summary = state.LastStep.Text
			}
			if execCtx.EmitLifecycle {
				if state.Aborted {
					abortSummary := summary
					if abortSummary == "" {
						abortSummary = "Flow cancelled."
					}
					r.notifyFlowFailed(ctx, execCtx, abortSummary, state.ApprovalReason)
				} else if err := r.observer.OnFlowCompleted(ctx, execCtx, summary); err != nil {
					return FlowRunResult{State: state, Summary: summary, Steps: step}, err
				}
			}
			return FlowRunResult{
				State:   state,
				Summary: summary,
				Steps:   step,
			}, nil

		case ActionError:
			flowErr := directive.Error
			if flowErr == nil {
				flowErr = fmt.Errorf("flow %q yielded ActionError without an error value", flow.Name())
			}
			r.notifyFlowFailed(ctx, execCtx, "Flow terminated with error.", flowErr.Error())
			return FlowRunResult{State: state, Steps: step}, flowErr

		case ActionSubFlow:
			if _, hasCustom := r.executors[ActionSubFlow]; !hasCustom {
				if directive.SubFlow == nil {
					err := fmt.Errorf("flow %q yielded ActionSubFlow with nil SubFlow", flow.Name())
					r.notifyFlowFailed(ctx, execCtx, "Sub-flow configuration error.", err.Error())
					return FlowRunResult{State: state, Steps: step}, err
				}

				subState := state
				if directive.SubFlowState != nil {
					subState = *directive.SubFlowState
				}
				subExec := *execCtx
				subExec.EmitLifecycle = false

				subRes, err := r.Run(ctx, directive.SubFlow, &subExec, subState)
				if err != nil {
					r.notifyFlowFailed(ctx, execCtx, "Sub-flow execution failed.", err.Error())
					return FlowRunResult{State: state, Steps: step}, err
				}

				outcome := StepOutcome{
					StepID:       directive.StepID,
					Text:         subRes.Summary,
					Candidates:   subRes.State.Candidates,
					AgentRecords: subRes.State.AgentRecords,
					JoinNodeID:   subRes.State.LastJoinNodeID,
					OptionsID:    subRes.State.LastOptionsNodeID,
					Strategy:     subRes.State.UserStrategy,
					AutoAccept:   subRes.State.AutoAccept,
					Approved:     subRes.State.PlanApproved,
					Reason:       subRes.State.ApprovalReason,
					Synthesized:  subRes.State.Synthesized,
					Resolved:     subRes.State.ResolutionDone,
					Aborted:      subRes.State.Aborted,
				}
				foldStepOutcome(&state, directive, outcome, statefulFlow)
				execCtx.State = state
				if err := r.observer.OnStepCompleted(ctx, execCtx, directive, outcome); err != nil {
					return FlowRunResult{State: state, Steps: step + 1}, err
				}
				if outcome.Aborted {
					abortSummary := strings.TrimSpace(outcome.Text)
					if abortSummary == "" {
						abortSummary = "Flow cancelled."
					}
					r.notifyFlowFailed(ctx, execCtx, abortSummary, outcome.Reason)
					return FlowRunResult{State: state, Summary: outcome.Text, Steps: step + 1}, nil
				}
				continue
			}
		}

		executor, exists := r.executors[directive.Action]
		if !exists {
			err := fmt.Errorf("no StepExecutor registered for flow action %q", directive.Action)
			r.notifyFlowFailed(ctx, execCtx, "Missing step executor.", err.Error())
			return FlowRunResult{State: state, Steps: step}, err
		}

		execCtx.State = state
		outcome, err := executor.Execute(ctx, execCtx, directive)
		if err != nil {
			r.notifyFlowFailed(ctx, execCtx, "Step execution failed.", err.Error())
			return FlowRunResult{State: state, Steps: step}, err
		}

		foldStepOutcome(&state, directive, outcome, statefulFlow)
		execCtx.State = state
		if err := r.observer.OnStepCompleted(ctx, execCtx, directive, outcome); err != nil {
			return FlowRunResult{State: state, Steps: step + 1}, err
		}
		if outcome.Aborted {
			abortSummary := strings.TrimSpace(outcome.Text)
			if abortSummary == "" {
				abortSummary = "Flow cancelled."
			}
			r.notifyFlowFailed(ctx, execCtx, abortSummary, outcome.Reason)
			return FlowRunResult{State: state, Summary: outcome.Text, Steps: step + 1}, nil
		}
	}

	limitErr := fmt.Errorf("flow %q exceeded its maximum execution limit of %d steps without resolving", flow.Name(), maxSteps)
	r.notifyFlowFailed(ctx, execCtx, "Flow step limit exceeded.", limitErr.Error())
	return FlowRunResult{State: state, Steps: maxSteps}, limitErr
}

func isParentMilestoneDirective(directive FlowDirective) bool {
	if directive.Action == ActionReviewWave {
		return true
	}
	if directive.Action == ActionGate && directive.Gate != nil && directive.Gate.Kind == GateKindPhaseContinue {
		return true
	}
	if directive.Action == ActionRunLLM && directive.Cognition != nil {
		role := strings.ToLower(strings.TrimSpace(directive.Cognition.Role))
		return (role == "milestone_summary" || role == "milestone_receipt") && directive.Cognition.TargetSubGraph != "flow"
	}
	return false
}

func isPlanApprovalDirective(state *FlowState, directive FlowDirective) bool {
	if directive.Gate == nil {
		return state.EpicPlan == nil
	}
	if directive.Gate.Kind == GateKindPlanReview {
		return true
	}
	return state.EpicPlan == nil && directive.Gate.Kind == GateKindApproval
}

func cloneFlowState(in FlowState) FlowState {
	out := in
	if in.StepOutputs != nil {
		out.StepOutputs = maps.Clone(in.StepOutputs)
	} else {
		out.StepOutputs = make(map[string]StepResult)
	}
	if in.CompletedSteps != nil {
		out.CompletedSteps = maps.Clone(in.CompletedSteps)
	} else {
		out.CompletedSteps = make(map[string]bool)
	}
	if in.InitialTasks != nil {
		out.InitialTasks = make([]SubAgentTask, len(in.InitialTasks))
		for i, t := range in.InitialTasks {
			t.TargetFiles = slices.Clone(t.TargetFiles)
			t.ParentNodeIDs = slices.Clone(t.ParentNodeIDs)
			out.InitialTasks[i] = t
		}
	}
	if in.Candidates != nil {
		out.Candidates = make([]Candidate, len(in.Candidates))
		for i, c := range in.Candidates {
			if c.Files != nil {
				c.Files = maps.Clone(c.Files)
			}
			out.Candidates[i] = c
		}
	}
	if in.AgentRecords != nil {
		out.AgentRecords = make([]AgentRecord, len(in.AgentRecords))
		for i, r := range in.AgentRecords {
			r.Files = slices.Clone(r.Files)
			out.AgentRecords[i] = r
		}
	}
	if in.StepHistory != nil {
		out.StepHistory = slices.Clone(in.StepHistory)
	}
	if in.EpicPlan != nil {
		out.EpicPlan = in.EpicPlan.Clone()
	}
	out.ActivePackageIDs = slices.Clone(in.ActivePackageIDs)
	out.LastCompletedWaveIDs = slices.Clone(in.LastCompletedWaveIDs)
	out.PendingWaveReviewIDs = slices.Clone(in.PendingWaveReviewIDs)
	out.PendingWaveAcceptIDs = slices.Clone(in.PendingWaveAcceptIDs)
	if in.RecoveryDecision != nil {
		recCopy := *in.RecoveryDecision
		recCopy.TargetPackageIDs = slices.Clone(recCopy.TargetPackageIDs)
		out.RecoveryDecision = &recCopy
	}
	if in.PhaseDecision != nil {
		phaseCopy := *in.PhaseDecision
		out.PhaseDecision = &phaseCopy
	}
	return out
}

func foldStepOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome, stateful StatefulFlow) {
	stepID := strings.TrimSpace(outcome.StepID)
	if stepID == "" {
		stepID = strings.TrimSpace(directive.StepID)
	}
	if directive.Action == ActionSpawnAgents {
		state.SpawnAttempts++
		state.LastFailureTrace = strings.TrimSpace(outcome.FailureTrace)
		if len(outcome.Candidates) == 0 {
			state.Candidates = nil
		}
	}

	res := StepResult{
		StepID:            stepID,
		Action:            directive.Action,
		Text:              outcome.Text,
		NodeID:            outcome.NodeID,
		SubFlowID:         outcome.SubFlowID,
		ToolYielded:       outcome.ToolYielded,
		YieldedKind:       outcome.YieldedKind,
		YieldedData:       outcome.YieldedData,
		Candidates:        outcome.Candidates,
		AgentRecords:      outcome.AgentRecords,
		JoinNodeID:        outcome.JoinNodeID,
		OptionsID:         outcome.OptionsID,
		Reason:            outcome.Reason,
		Strategy:          outcome.Strategy,
		AutoAccept:        outcome.AutoAccept,
		PhaseDecision:     outcome.PhaseDecision,
		WaveReview:        outcome.WaveReview,
		ChallengeDecision: outcome.ChallengeDecision,
		Aborted:           outcome.Aborted,
	}
	if outcome.Approved != nil {
		res.Approved = *outcome.Approved
	}

	state.StepHistory = append(state.StepHistory, res)
	state.LastStep = &res
	if stepID != "" {
		state.StepOutputs[stepID] = res
		state.CompletedSteps[stepID] = true
	}

	if directive.Action == ActionRunLLM && directive.Cognition != nil && directive.Cognition.Role == "planner" && state.EpicPlan == nil {
		state.PlanParseAttempts++
	}
	if outcome.NodeID != uuid.Nil() && isParentMilestoneDirective(directive) {
		state.LastMilestoneNodeID = outcome.NodeID
	}

	if len(outcome.Candidates) > 0 {
		state.Candidates = append([]Candidate(nil), outcome.Candidates...)
		if directive.Action == ActionResolve && directive.Resolution != nil && directive.Resolution.AssembleNewBranch {
			state.CollaborativeAssembled = true
		}
	}
	if len(outcome.AgentRecords) > 0 {
		state.AgentRecords = append([]AgentRecord(nil), outcome.AgentRecords...)
	}
	if outcome.JoinNodeID != uuid.Nil() {
		state.LastJoinNodeID = outcome.JoinNodeID
	}
	if outcome.OptionsID != uuid.Nil() {
		state.LastOptionsNodeID = outcome.OptionsID
	}
	if outcome.Synthesized != nil {
		candCopy := *outcome.Synthesized
		state.Synthesized = &candCopy
		state.SynthesisDone = true
	}
	if outcome.Strategy != "" {
		state.UserStrategy = outcome.Strategy
		state.AutoAccept = outcome.AutoAccept
	}
	if outcome.ChallengeRetention != "" {
		state.ChallengeRetention = outcome.ChallengeRetention
	}
	if directive.Action == ActionChallenge || outcome.ChallengeDone {
		state.ChallengeDone = true
		if state.UserStrategy == StrategyChallenge {
			state.UserStrategy = ""
		}
	}
	if outcome.TunedPlan != nil {
		state.EpicPlan = outcome.TunedPlan.Clone()
	}
	if outcome.Recovery != nil {
		recCopy := *outcome.Recovery
		recCopy.TargetPackageIDs = slices.Clone(recCopy.TargetPackageIDs)
		state.RecoveryDecision = &recCopy
	}
	if outcome.PhaseDecision != nil {
		phaseCopy := *outcome.PhaseDecision
		state.PhaseDecision = &phaseCopy
	}
	if outcome.Approved != nil && isPlanApprovalDirective(state, directive) {
		approvedCopy := *outcome.Approved
		state.PlanApproved = &approvedCopy
		state.ApprovalReason = outcome.Reason
	}
	if outcome.Resolved {
		state.ResolutionDone = true
	}
	if outcome.Aborted {
		state.Aborted = true
	}

	if stateful != nil {
		stateful.ReduceOutcome(state, directive, outcome)
	} else {
		foldEpicWaveOutcome(state, directive, outcome)
	}
}
