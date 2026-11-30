package flows

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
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
	BaseBranch          string // Optional target Git branch override (e.g. "candidate/epic-stage-<uuid>")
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
			if execCtx.EmitLifecycle {
				_ = r.observer.OnFlowFailed(ctx, execCtx, "Flow cancelled.", err.Error())
			}
			return FlowRunResult{State: state, Steps: step}, err
		}

		directive := flow.Next(state)
		applyDirectiveState(&state, directive)

		switch directive.Action {
		case ActionFinish:
			summary := strings.TrimSpace(directive.Summary)
			if summary == "" && state.LastStep != nil {
				summary = state.LastStep.Text
			}
			if execCtx.EmitLifecycle && !state.Aborted {
				if err := r.observer.OnFlowCompleted(ctx, execCtx, summary); err != nil {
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
			if execCtx.EmitLifecycle {
				_ = r.observer.OnFlowFailed(ctx, execCtx, "Flow terminated with error.", flowErr.Error())
			}
			return FlowRunResult{State: state, Steps: step}, flowErr

		case ActionSubFlow:
			if _, hasCustom := r.executors[ActionSubFlow]; !hasCustom {
				if directive.SubFlow == nil {
					err := fmt.Errorf("flow %q yielded ActionSubFlow with nil SubFlow", flow.Name())
					if execCtx.EmitLifecycle {
						_ = r.observer.OnFlowFailed(ctx, execCtx, "Sub-flow configuration error.", err.Error())
					}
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
					if execCtx.EmitLifecycle {
						_ = r.observer.OnFlowFailed(ctx, execCtx, "Sub-flow execution failed.", err.Error())
					}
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
				foldStepOutcome(&state, directive, outcome)
				execCtx.State = state
				if err := r.observer.OnStepCompleted(ctx, execCtx, directive, outcome); err != nil {
					return FlowRunResult{State: state, Steps: step + 1}, err
				}
				if outcome.Aborted {
					return FlowRunResult{State: state, Summary: outcome.Text, Steps: step + 1}, nil
				}
				continue
			}
		}

		executor, exists := r.executors[directive.Action]
		if !exists {
			err := fmt.Errorf("no StepExecutor registered for flow action %q", directive.Action)
			if execCtx.EmitLifecycle {
				_ = r.observer.OnFlowFailed(ctx, execCtx, "Missing step executor.", err.Error())
			}
			return FlowRunResult{State: state, Steps: step}, err
		}

		execCtx.State = state
		outcome, err := executor.Execute(ctx, execCtx, directive)
		if err != nil {
			if execCtx.EmitLifecycle {
				_ = r.observer.OnFlowFailed(ctx, execCtx, "Step execution failed.", err.Error())
			}
			return FlowRunResult{State: state, Steps: step}, err
		}

		foldStepOutcome(&state, directive, outcome)
		execCtx.State = state
		if err := r.observer.OnStepCompleted(ctx, execCtx, directive, outcome); err != nil {
			return FlowRunResult{State: state, Steps: step + 1}, err
		}
		if outcome.Aborted {
			return FlowRunResult{State: state, Summary: outcome.Text, Steps: step + 1}, nil
		}
	}

	limitErr := fmt.Errorf("flow %q exceeded its maximum execution limit of %d steps without resolving", flow.Name(), maxSteps)
	if execCtx.EmitLifecycle {
		_ = r.observer.OnFlowFailed(ctx, execCtx, "Flow step limit exceeded.", limitErr.Error())
	}
	return FlowRunResult{State: state, Steps: maxSteps}, limitErr
}

func applyDirectiveState(state *FlowState, directive FlowDirective) {
	if directive.Plan != nil {
		state.EpicPlan = directive.Plan.Clone()
		if state.PlanNodeID == uuid.Nil() && state.LastStep != nil && state.LastStep.NodeID != uuid.Nil() {
			state.PlanNodeID = state.LastStep.NodeID
		}
	}
	if len(directive.TargetPackageIDs) > 0 {
		state.ActivePackageIDs = append([]string(nil), directive.TargetPackageIDs...)
		state.RecoveryDecision = nil
		state.PhaseDecision = nil
		if state.EpicPlan != nil {
			for _, id := range directive.TargetPackageIDs {
				if wp, ok := state.EpicPlan.FindPackage(id); ok {
					wp.Status = WorkPackageRunning
				}
			}
		}
	}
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
		out.InitialTasks = append([]SubAgentTask(nil), in.InitialTasks...)
	}
	if in.Candidates != nil {
		out.Candidates = append([]Candidate(nil), in.Candidates...)
	}
	if in.AgentRecords != nil {
		out.AgentRecords = append([]AgentRecord(nil), in.AgentRecords...)
	}
	if in.StepHistory != nil {
		out.StepHistory = append([]StepResult(nil), in.StepHistory...)
	}
	if in.EpicPlan != nil {
		out.EpicPlan = in.EpicPlan.Clone()
	}
	if in.ActivePackageIDs != nil {
		out.ActivePackageIDs = append([]string(nil), in.ActivePackageIDs...)
	}
	if in.LastCompletedWaveIDs != nil {
		out.LastCompletedWaveIDs = append([]string(nil), in.LastCompletedWaveIDs...)
	}
	if in.PendingWaveReviewIDs != nil {
		out.PendingWaveReviewIDs = append([]string(nil), in.PendingWaveReviewIDs...)
	}
	if in.PendingWaveAcceptIDs != nil {
		out.PendingWaveAcceptIDs = append([]string(nil), in.PendingWaveAcceptIDs...)
	}
	if in.RecoveryDecision != nil {
		recCopy := *in.RecoveryDecision
		if recCopy.TargetPackageIDs != nil {
			recCopy.TargetPackageIDs = append([]string(nil), recCopy.TargetPackageIDs...)
		}
		out.RecoveryDecision = &recCopy
	}
	if in.PhaseDecision != nil {
		phaseCopy := *in.PhaseDecision
		out.PhaseDecision = &phaseCopy
	}
	return out
}

func foldStepOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome) {
	stepID := strings.TrimSpace(outcome.StepID)
	if stepID == "" {
		stepID = strings.TrimSpace(directive.StepID)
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
		if stepID == "plan" || stepID == "plan_retry" {
			state.PlanParseAttempts++
		}
		if (strings.HasPrefix(stepID, "milestone_wave_") ||
			strings.HasPrefix(stepID, "review_wave_") ||
			strings.HasPrefix(stepID, "phase_gate_")) && outcome.NodeID != uuid.Nil() {
			state.LastMilestoneNodeID = outcome.NodeID
		}
	}

	if len(outcome.Candidates) > 0 {
		state.Candidates = append([]Candidate(nil), outcome.Candidates...)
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
			// Return to the strategy gate so the user can review/merge the audited or repaired candidate
			state.UserStrategy = ""
		}
	}
	if outcome.TunedPlan != nil {
		state.EpicPlan = outcome.TunedPlan.Clone()
	}
	if outcome.Recovery != nil {
		recCopy := *outcome.Recovery
		if recCopy.TargetPackageIDs != nil {
			recCopy.TargetPackageIDs = append([]string(nil), recCopy.TargetPackageIDs...)
		}
		state.RecoveryDecision = &recCopy
	}
	if outcome.PhaseDecision != nil {
		phaseCopy := *outcome.PhaseDecision
		state.PhaseDecision = &phaseCopy
	}
	if outcome.Approved != nil &&
		!strings.HasPrefix(directive.StepID, "wave_gate_") &&
		!strings.HasPrefix(directive.StepID, "node_gate_") &&
		directive.StepID != "final_epic_review" {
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

	if state.EpicPlan != nil {
		foldEpicWaveOutcome(state, directive, outcome)
	}
}

func foldEpicWaveOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome) {
	if state.PendingWaveGate && directive.StepID == fmt.Sprintf("wave_gate_%d", state.WaveIndex) && outcome.Approved != nil {
		state.PendingWaveGate = false
		state.PendingGatePackageID = ""
		if !*outcome.Approved {
			reason := strings.TrimSpace(outcome.Reason)
			if reason == "" {
				reason = "Rejected at pre-merge wave gate"
			}
			for _, pkgID := range state.LastCompletedWaveIDs {
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
					wp.Status = WorkPackageFailed
					wp.FailureTrace = reason
				}
			}
			state.PendingWaveAcceptIDs = nil
			state.LastCompletedWaveIDs = nil
			state.EpicPlan.PropagateBlocks()
		}
		return
	}

	if state.PendingGatePackageID != "" && directive.StepID == "node_gate_"+state.PendingGatePackageID && outcome.Approved != nil {
		pkgID := state.PendingGatePackageID
		state.PendingGatePackageID = ""
		if !*outcome.Approved {
			if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
				wp.Status = WorkPackageFailed
				wp.FailureTrace = strings.TrimSpace(outcome.Reason)
				if wp.FailureTrace == "" {
					wp.FailureTrace = "Rejected at node gate"
				}
			}
			state.EpicPlan.PropagateBlocks()
		}
		return
	}

	if directive.Action == ActionReviewWave {
		reworkedSet := make(map[string]bool)
		if outcome.WaveReview != nil {
			state.PendingWaveSummary = strings.TrimSpace(outcome.WaveReview.MilestoneSummary)
			for _, rw := range outcome.WaveReview.ReworkPackages {
				pkgID := strings.TrimSpace(rw.PackageID)
				if pkgID == "" {
					continue
				}
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
					reworkedSet[pkgID] = true
					wp.Status = WorkPackagePending
					wp.FailureTrace = ""
					if strings.TrimSpace(rw.Critique) != "" {
						wp.RecoveryGuidance = strings.TrimSpace(rw.Critique)
					}
					if rw.AgentCount > 0 {
						wp.AgentCount = rw.AgentCount
					}
				}
			}
			if outcome.WaveReview.RequireHumanGate {
				state.PendingWaveGate = true
			}
		}

		var survivingCompleted []string
		for _, pkgID := range state.LastCompletedWaveIDs {
			if !reworkedSet[pkgID] {
				survivingCompleted = append(survivingCompleted, pkgID)
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok && wp.RequireGate {
					state.PendingWaveGate = true
				}
			}
		}
		state.LastCompletedWaveIDs = survivingCompleted
		state.PendingGatePackageID = ""

		if outcome.AssembledCandidate != nil && outcome.AssembledCandidate.ID != "" {
			if !outcome.AssembledCandidate.Passed && len(reworkedSet) == 0 {
				for _, pkgID := range survivingCompleted {
					if wp, ok := state.EpicPlan.FindPackage(pkgID); ok {
						wp.Status = WorkPackageFailed
						wp.FailureTrace = outcome.AssembledCandidate.Trace
					}
				}
				state.LastCompletedWaveIDs = nil
				state.PendingWaveAcceptIDs = nil
				state.PendingWaveGate = false
			} else if len(survivingCompleted) > 0 {
				state.PendingWaveAcceptIDs = []string{outcome.AssembledCandidate.ID}
			} else {
				state.PendingWaveAcceptIDs = nil
				state.PendingWaveGate = false
			}
		} else if len(reworkedSet) > 0 {
			var keepCands []string
			for _, pkgID := range survivingCompleted {
				if wp, ok := state.EpicPlan.FindPackage(pkgID); ok && wp.CandidateID != "" {
					keepCands = append(keepCands, wp.CandidateID)
				}
			}
			state.PendingWaveAcceptIDs = keepCands
		} else {
			state.PendingWaveAcceptIDs = append([]string(nil), state.PendingWaveReviewIDs...)
		}

		state.PendingWaveReviewIDs = nil
		state.EpicPlan.ClearBlocks()

		if len(state.PendingWaveAcceptIDs) == 0 {
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionResolve {
		state.RecoveryDecision = nil
		if len(state.PendingWaveAcceptIDs) > 0 || len(state.PendingWaveReviewIDs) > 0 || strings.HasPrefix(directive.StepID, "force_accept_wave_") {
			state.PendingWaveReviewIDs = nil
			state.PendingWaveAcceptIDs = nil
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionSpawnAgents && len(state.ActivePackageIDs) > 0 {
		candByAgent := make(map[string]Candidate, len(outcome.Candidates))
		for _, c := range outcome.Candidates {
			candByAgent[c.AgentID] = c
		}

		var reviewIDs []string
		var completedPkgIDs []string
		for _, pkgID := range state.ActivePackageIDs {
			wp, ok := state.EpicPlan.FindPackage(pkgID)
			if !ok {
				continue
			}
			wp.Attempt++
			cand, hasCand := candByAgent[pkgID]
			if hasCand && cand.Passed {
				wp.Status = WorkPackageCompleted
				wp.CandidateID = cand.ID
				wp.LeafNodeID = cand.LeafNodeID
				wp.FailureTrace = ""
				reviewIDs = append(reviewIDs, cand.ID)
				completedPkgIDs = append(completedPkgIDs, wp.ID)
				if wp.RequireGate && state.PendingGatePackageID == "" {
					state.PendingGatePackageID = wp.ID
				}
			} else {
				wp.Status = WorkPackageFailed
				if hasCand {
					wp.CandidateID = cand.ID
					wp.LeafNodeID = cand.LeafNodeID
					wp.FailureTrace = cand.Trace
				} else {
					wp.FailureTrace = "No candidate produced for work package"
				}
			}
		}

		state.ActivePackageIDs = nil
		state.LastCompletedWaveIDs = completedPkgIDs
		state.EpicPlan.PropagateBlocks()
		if len(reviewIDs) > 0 {
			state.PendingWaveReviewIDs = reviewIDs
		} else {
			state.WaveIndex++
		}
		return
	}

	if directive.Action == ActionSubFlow && len(state.ActivePackageIDs) == 1 {
		pkgID := state.ActivePackageIDs[0]
		state.ActivePackageIDs = nil

		wp, ok := state.EpicPlan.FindPackage(pkgID)
		if !ok {
			return
		}
		wp.Attempt++
		if outcome.SubFlowID != "" {
			wp.SubFlowID = outcome.SubFlowID
		}

		var winner *Candidate
		if outcome.Synthesized != nil && outcome.Synthesized.Passed {
			winner = outcome.Synthesized
		} else {
			for i := range outcome.Candidates {
				if outcome.Candidates[i].Passed {
					winner = &outcome.Candidates[i]
					break
				}
			}
		}

		if !outcome.Aborted && winner != nil {
			wp.Status = WorkPackageCompleted
			wp.CandidateID = winner.ID
			wp.LeafNodeID = winner.LeafNodeID
			wp.FailureTrace = ""
			state.LastCompletedWaveIDs = []string{wp.ID}
			if wp.RequireGate && state.PendingGatePackageID == "" {
				state.PendingGatePackageID = wp.ID
			}
		} else {
			wp.Status = WorkPackageFailed
			state.LastCompletedWaveIDs = nil
			if winner != nil {
				wp.CandidateID = winner.ID
				wp.LeafNodeID = winner.LeafNodeID
			}
			wp.FailureTrace = strings.TrimSpace(outcome.Text)
			if wp.FailureTrace == "" {
				wp.FailureTrace = "Competitive sub-flow failed to produce a verified candidate"
			}
		}

		state.EpicPlan.PropagateBlocks()
		state.WaveIndex++
		return
	}

	if strings.HasPrefix(directive.StepID, "replan_wave_") {
		state.PhaseDecision = nil
	}

	if directive.StepID == "final_epic_review" && outcome.Approved != nil {
		if *outcome.Approved {
			state.FinalSignOffDone = true
		} else {
			state.Aborted = true
			state.ApprovalReason = outcome.Reason
		}
	}
}
