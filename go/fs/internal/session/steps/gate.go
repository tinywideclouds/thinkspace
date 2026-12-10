package steps

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// GateStep executes blocking or policy-resolved checkpoints (strategy selection, manual review,
// plan approval/tuning, epic node recovery, and Guided Epic timed phase continuation).
type GateStep struct {
	logger     *slog.Logger
	action     flows.FlowAction
	session    SessionState
	tracker    *candidate.CandidateTracker
	diamond    *topology.DiamondObserver
	sink       gate.EventSink
	gatekeeper gate.Gatekeeper
}

func NewGateStep(
	action flows.FlowAction,
	session SessionState,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) *GateStep {
	return NewGateStepWithLogger(nil, action, session, tracker, diamond, sink, gatekeeper)
}

func NewGateStepWithLogger(
	logger *slog.Logger,
	action flows.FlowAction,
	session SessionState,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
) *GateStep {
	return &GateStep{
		logger:     logger,
		action:     action,
		session:    session,
		tracker:    tracker,
		diamond:    diamond,
		sink:       sink,
		gatekeeper: gatekeeper,
	}
}

func (s *GateStep) Action() flows.FlowAction {
	return s.action
}

func extractCandidateIDs(candidates []flows.Candidate) []string {
	if len(candidates) == 0 {
		return nil
	}
	ids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if norm := candidate.NormalizeID(c.ID); norm != "" {
			ids = append(ids, norm)
		}
	}
	return ids
}

func (s *GateStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if execCtx == nil {
		execCtx = &flows.ExecutionContext{}
	}

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	kind := flows.GateKindStrategy
	switch directive.Action {
	case flows.ActionRequestStrategy:
		kind = flows.GateKindStrategy
	case flows.ActionManualReview:
		kind = flows.GateKindCandidateReview
	case flows.ActionGate:
		if directive.Gate != nil && directive.Gate.Kind != "" {
			kind = directive.Gate.Kind
		}
	}

	switch kind {
	case flows.GateKindStrategy:
		candidates := execCtx.State.Candidates
		if len(candidates) == 0 && s.tracker != nil {
			candidates = s.tracker.Candidates()
		}

		var optionsID uuid.UUID
		if s.diamond != nil {
			var err error
			optionsID, err = s.diamond.PromptStrategy(ctx, execCtx.State.LastJoinNodeID, s.sink, extractCandidateIDs(candidates)...)
			if err != nil {
				return flows.StepOutcome{}, err
			}
			leanRecords := candidate.LeanAgentRecords(execCtx.State.AgentRecords)
			if setErr := s.diamond.LifecycleNode().SetRunning(
				ctx,
				"Awaiting Fan-In delegation strategy selection...",
				leanRecords,
				s.sink,
			); setErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed updating lifecycle node for strategy gate", "error", setErr)
			}
		}

		canChallenge := false
		if !execCtx.State.ChallengeDone && s.session != nil {
			if capProv, ok := s.session.(gate.ChallengeCapabilityProvider); ok {
				canChallenge = capProv.CanChallenge(execCtx.ParentAddress)
			}
		}

		strategy := flows.StrategySkip
		autoAccept := false
		challengeRetention := ""
		if effectiveGatekeeper != nil {
			if sgk, ok := effectiveGatekeeper.(gate.StrategyGatekeeper); ok {
				strategy, autoAccept, challengeRetention = sgk.ChooseNextStepWithOptions(canChallenge)
			} else {
				strategy, autoAccept = effectiveGatekeeper.ChooseNextStep()
			}
		}

		if s.diamond != nil {
			if err := s.diamond.RecordStrategyChoice(ctx, optionsID, strategy, autoAccept, s.sink); err != nil {
				return flows.StepOutcome{}, err
			}
		}

		return flows.StepOutcome{
			StepID:             directive.StepID,
			Strategy:           strategy,
			AutoAccept:         autoAccept,
			ChallengeRetention: challengeRetention,
			OptionsID:          optionsID,
		}, nil

	case flows.GateKindCandidateReview:
		candidates := execCtx.State.Candidates
		if len(candidates) == 0 && s.tracker != nil {
			candidates = s.tracker.Candidates()
		}

		leanRecords := candidate.LeanAgentRecords(execCtx.State.AgentRecords)
		if s.diamond != nil {
			if err := s.diamond.PromptManualReview(ctx, execCtx.State.LastJoinNodeID, s.sink, extractCandidateIDs(candidates)...); err != nil {
				return flows.StepOutcome{}, err
			}
			if setErr := s.diamond.LifecycleNode().SetRunning(
				ctx,
				"Awaiting candidate branch review...",
				leanRecords,
				s.sink,
			); setErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed updating lifecycle node for candidate review gate", "error", setErr)
			}
		}

		roster := gate.BuildCandidateReviewOptions(candidates, execCtx.State.AgentRecords)
		var sel gate.CandidateReviewSelection
		if effectiveGatekeeper != nil && len(roster) > 0 {
			sel = effectiveGatekeeper.ReviewCandidateRoster(
				"Select a candidate branch to merge into the timeline, or reject all.",
				roster,
			)
		}

		chosenID := ""
		if sel.Accepted && strings.TrimSpace(sel.SelectedBranch) != "" {
			chosenID = candidate.NormalizeID(sel.SelectedBranch)
		}

		acceptedCount := 0
		userReason := strings.TrimSpace(sel.Reason)
		for _, cand := range candidates {
			candNorm := candidate.NormalizeID(cand.ID)
			isWinner := chosenID != "" && candNorm == chosenID
			if isWinner {
				acceptedCount++
				reason := userReason
				if reason == "" {
					reason = "Accepted via roster review"
				}
				if s.tracker != nil {
					if err := s.tracker.ResolveCandidate(ctx, cand.ID, true, reason); err != nil {
						return flows.StepOutcome{}, fmt.Errorf("resolving candidate %s manually: %w", cand.ID, err)
					}
				}
			} else {
				reason := "Rejected via roster review"
				if !sel.Accepted && userReason != "" {
					reason = userReason
				}
				if s.tracker != nil {
					if err := s.tracker.ResolveCandidate(ctx, cand.ID, false, reason); err != nil {
						return flows.StepOutcome{}, fmt.Errorf("rejecting candidate %s manually: %w", cand.ID, err)
					}
				}
			}
		}

		var resolutionSummary string
		if acceptedCount > 0 {
			resolutionSummary = fmt.Sprintf("Accepted %d candidate branch(es) via manual review.", acceptedCount)
			if s.diamond != nil {
				if err := s.diamond.LifecycleNode().Complete(ctx, resolutionSummary, leanRecords, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		} else {
			resolutionSummary = "All candidate branches were rejected during manual review."
			if s.diamond != nil {
				if err := s.diamond.LifecycleNode().Fail(ctx, resolutionSummary, "", leanRecords, s.sink); err != nil {
					return flows.StepOutcome{}, err
				}
			}
		}

		return flows.StepOutcome{
			StepID:   directive.StepID,
			Text:     resolutionSummary,
			Resolved: true,
		}, nil

	case flows.GateKindApproval:
		approved := true
		reason := "Approved"
		if effectiveGatekeeper != nil {
			promptText := ""
			if directive.Gate != nil {
				promptText = directive.Gate.Prompt
			}
			approved = effectiveGatekeeper.ConfirmTransition("plan_approval", promptText)
			if !approved {
				reason = "Rejected at approval gate"
			}
		}
		return flows.StepOutcome{
			StepID:   directive.StepID,
			Approved: &approved,
			Reason:   reason,
		}, nil

	case flows.GateKindPlanReview:
		var plan *flows.EpicGraphPlan
		promptText := ""
		if directive.Gate != nil {
			plan = directive.Gate.Plan
			promptText = directive.Gate.Prompt
		}
		approved := true
		tunedPlan := plan
		reason := "Approved"
		if effectiveGatekeeper != nil {
			if prg, ok := effectiveGatekeeper.(gate.PlanReviewGatekeeper); ok {
				approved, tunedPlan, reason = prg.ReviewEpicPlan(plan)
			} else {
				approved = effectiveGatekeeper.ConfirmTransition("epic_plan_approval", promptText)
				if !approved {
					reason = "Rejected at epic plan review"
				}
			}
		}
		if tunedPlan != nil {
			if err := tunedPlan.ValidateAndNormalize(); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("invalid tuned epic plan: %w", err)
			}
		}
		return flows.StepOutcome{
			StepID:    directive.StepID,
			Approved:  &approved,
			TunedPlan: tunedPlan,
			Reason:    reason,
		}, nil

	case flows.GateKindNodeRecovery:
		var failed []flows.WorkPackage
		promptText := ""
		if directive.Gate != nil {
			failed = directive.Gate.FailedPackages
			promptText = directive.Gate.Prompt
		}
		decision := flows.NodeRecoveryDecision{Action: flows.RecoverySkip}
		if effectiveGatekeeper != nil {
			if nrg, ok := effectiveGatekeeper.(gate.NodeRecoveryGatekeeper); ok {
				decision = nrg.RecoverEpicNodes(failed, promptText)
			}
		}
		return flows.StepOutcome{
			StepID:   directive.StepID,
			Recovery: &decision,
		}, nil

	case flows.GateKindPhaseContinue:
		var phaseReq flows.PhaseGateRequest
		if directive.Gate != nil && directive.Gate.Phase != nil {
			phaseReq = *directive.Gate.Phase
		} else if directive.Gate != nil {
			phaseReq = flows.PhaseGateRequest{
				PhaseIndex: execCtx.State.WaveIndex,
				Prompt:     directive.Gate.Prompt,
			}
		}
		if phaseReq.SummaryNodeID == uuid.Nil() {
			phaseReq.SummaryNodeID = execCtx.State.LastMilestoneNodeID
		}

		autoSeconds := thinkspace.DefaultGuidedAutoContinueSeconds
		if pgk, ok := effectiveGatekeeper.(*gate.PolicyGatekeeper); ok && execCtx.ParentAddress != nil {
			autoSeconds = pgk.GuidedAutoContinueSeconds(execCtx.ParentAddress.ProjectID)
		}

		decision := flows.PhaseGateDecision{Action: flows.PhaseGateContinue}
		if effectiveGatekeeper != nil {
			if pg, ok := effectiveGatekeeper.(gate.PhaseGatekeeper); ok {
				decision = pg.AwaitPhaseGate(phaseReq, autoSeconds)
			} else if !effectiveGatekeeper.ConfirmTransition("guided_phase_continue", phaseReq.Prompt) {
				decision = flows.PhaseGateDecision{Action: flows.PhaseGateStop, Guidance: "Stopped by user"}
			}
		}

		var appendedSteerNodeID uuid.UUID
		if decision.Action == flows.PhaseGateSteer && strings.TrimSpace(decision.Guidance) != "" && execCtx.ParentAddress != nil && s.diamond != nil {
			steerEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, strings.TrimSpace(decision.Guidance))
			if phaseReq.SummaryNodeID != uuid.Nil() {
				steerEvent.Edges = map[string]string{"parent_id": phaseReq.SummaryNodeID.String()}
			}
			if broadcaster := s.diamond.Broadcaster(); broadcaster != nil {
				if err := broadcaster.AppendAndStream(ctx, execCtx.ParentAddress, steerEvent, s.sink); err != nil {
					return flows.StepOutcome{}, fmt.Errorf("appending phase steer prompt to main timeline: %w", err)
				}
				appendedSteerNodeID = steerEvent.ID
			}
		}

		return flows.StepOutcome{
			StepID:        directive.StepID,
			NodeID:        appendedSteerNodeID,
			PhaseDecision: &decision,
			Reason:        decision.Guidance,
		}, nil

	default:
		return flows.StepOutcome{}, fmt.Errorf("unsupported gate kind: %q", kind)
	}
}
