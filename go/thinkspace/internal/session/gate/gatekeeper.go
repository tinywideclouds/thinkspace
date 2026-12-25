package gate

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// PolicyGatekeeper wraps an interactive Gatekeeper (such as WebSocket ChatBroker or CLI TerminalUI)
// and resolves context-review and model-fallback checkpoints automatically when space policies
// allow proceeding without human interruption.
type PolicyGatekeeper struct {
	next                 Gatekeeper
	logger               *slog.Logger
	workspaceManager     *thinkspace.ServiceManager
	workspaceService     *thinkspace.Service
	managerContextPolicy ContextReviewPolicy
	workerContextPolicy  ContextReviewPolicy
	staticWorkerSettings *thinkspace.ReviewPolicySettings
}

func NewPolicyGatekeeper(
	logger *slog.Logger,
	workspaceManager *thinkspace.ServiceManager,
	workspaceService *thinkspace.Service,
	managerPolicy ContextReviewPolicy,
	workerPolicy ContextReviewPolicy,
	next Gatekeeper,
) *PolicyGatekeeper {
	if managerPolicy == nil {
		managerPolicy = NewTokenThresholdPolicy()
	}
	if workerPolicy == nil {
		workerPolicy = NewTokenThresholdPolicy()
	}
	return &PolicyGatekeeper{
		next:                 next,
		logger:               logger,
		workspaceManager:     workspaceManager,
		workspaceService:     workspaceService,
		managerContextPolicy: managerPolicy,
		workerContextPolicy:  workerPolicy,
	}
}

func NewStaticPolicyGatekeeper(
	logger *slog.Logger,
	workspaceService *thinkspace.Service,
	workerPolicy ContextReviewPolicy,
	workerSettings thinkspace.ReviewPolicySettings,
	next Gatekeeper,
) *PolicyGatekeeper {
	if workerPolicy == nil {
		workerPolicy = NewTokenThresholdPolicy()
	}
	settingsCopy := workerSettings
	return &PolicyGatekeeper{
		next:                 next,
		logger:               logger,
		workspaceService:     workspaceService,
		managerContextPolicy: NewTokenThresholdPolicy(),
		workerContextPolicy:  workerPolicy,
		staticWorkerSettings: &settingsCopy,
	}
}

func (p *PolicyGatekeeper) ReviewContext(turnContext TurnContext) ContextApprovalDecision {
	var policySettings thinkspace.ReviewPolicySettings
	var policy ContextReviewPolicy
	hasPolicy := false

	if p.workspaceManager != nil && turnContext.SpaceID != "" {
		settings, err := p.workspaceManager.GetSpaceSettings(turnContext.SpaceID)
		if err != nil {
			if p.logger != nil {
				p.logger.Error("failed loading space settings for context gate", "space_id", turnContext.SpaceID, "error", err)
			}
			return ContextApprovalDecision{Approved: false}
		}
		hasPolicy = true
		if turnContext.Stage == ContextStageWorker {
			policySettings = settings.WorkerReviewPolicy
			policy = p.workerContextPolicy
		} else {
			policySettings = settings.ReviewPolicy
			policy = p.managerContextPolicy
		}
	} else if p.staticWorkerSettings != nil && turnContext.Stage == ContextStageWorker {
		hasPolicy = true
		policySettings = *p.staticWorkerSettings
		policy = p.workerContextPolicy
	}

	if hasPolicy {
		if policy == nil {
			policy = NewTokenThresholdPolicy()
		}
		if !policy.ShouldReview(policySettings, turnContext) {
			return ContextApprovalDecision{Approved: true}
		}
	}

	if p.next == nil {
		return ContextApprovalDecision{Approved: false}
	}

	if p.workspaceService != nil && turnContext.PreviewMarkdown != "" && turnContext.PreviewID == "" && turnContext.SpaceID != "" && turnContext.ChatID != "" {
		addr := &thinkgraph.ChatAddress{
			ProjectID: turnContext.SpaceID,
			ChatID:    turnContext.ChatID,
		}
		if previewID, err := p.workspaceService.SaveContextPreview(context.Background(), addr, turnContext.PreviewMarkdown); err != nil {
			if p.logger != nil {
				p.logger.Warn("failed saving context preview before gate review", "error", err)
			}
		} else {
			turnContext.PreviewID = previewID
		}
	}

	return p.next.ReviewContext(turnContext)
}

func (p *PolicyGatekeeper) ResolveModelFallback(req ModelFallbackRequest) ModelFallbackDecision {
	now := time.Now()

	if p.workspaceManager != nil && req.SpaceID != "" {
		settings, err := p.workspaceManager.GetSpaceSettings(req.SpaceID)
		if err != nil {
			if p.logger != nil && !errors.Is(err, os.ErrNotExist) {
				p.logger.Warn("failed loading space settings for model fallback gate", "space_id", req.SpaceID, "error", err)
			}
		} else if autoDecision, handled := EvaluateFallbackSettings(settings.LLMFallback, req.FallbackModel, now); handled {
			return autoDecision
		}
	}

	if p.next != nil {
		if mfg, ok := p.next.(ModelFallbackGatekeeper); ok {
			decision := mfg.ResolveModelFallback(req)
			if p.workspaceManager != nil && req.SpaceID != "" {
				if updatedFallback, shouldSave := BuildFallbackSettings(decision.Scope, time.Now()); shouldSave {
					if saveErr := p.workspaceManager.UpdateSpaceSettings(req.SpaceID, func(s *thinkspace.SpaceSettings) {
						s.LLMFallback = updatedFallback
					}); saveErr != nil && p.logger != nil {
						p.logger.Warn("failed persisting model fallback lease to space settings",
							"space_id", req.SpaceID,
							"scope", decision.Scope,
							"error", saveErr,
						)
					}
				}
			}
			return decision
		}
	}

	if req.FallbackModel != "" {
		return ModelFallbackDecision{
			Action:       ModelFallbackUseFallback,
			AutoResolved: true,
		}
	}
	return ModelFallbackDecision{Action: ModelFallbackCancel}
}

func (p *PolicyGatekeeper) ChooseNextStep() (flows.FlowStrategy, bool) {
	if p.next == nil {
		return flows.StrategySkip, false
	}
	return p.next.ChooseNextStep()
}

func (p *PolicyGatekeeper) ChooseNextStepWithOptions(canChallenge bool) (flows.FlowStrategy, bool, string) {
	return p.ChooseNextStepWithCapabilities(canChallenge, false)
}

func (p *PolicyGatekeeper) ChooseNextStepWithCapabilities(canChallenge bool, canMerge bool) (flows.FlowStrategy, bool, string) {
	if p.next == nil {
		return flows.StrategySkip, false, ""
	}
	if scgk, ok := p.next.(StrategyCapabilitiesGatekeeper); ok {
		return scgk.ChooseNextStepWithCapabilities(canChallenge, canMerge)
	}
	if sgk, ok := p.next.(StrategyGatekeeper); ok {
		return sgk.ChooseNextStepWithOptions(canChallenge)
	}
	strat, auto := p.next.ChooseNextStep()
	return strat, auto, ""
}

func (p *PolicyGatekeeper) ReviewCandidateRoster(prompt string, options []CandidateReviewOption) CandidateReviewSelection {
	if p.next == nil {
		return CandidateReviewSelection{Accepted: false}
	}
	return p.next.ReviewCandidateRoster(prompt, options)
}

func (p *PolicyGatekeeper) ConfirmTransition(targetThinkState string, reasoning string) bool {
	if p.next == nil {
		return false
	}
	return p.next.ConfirmTransition(targetThinkState, reasoning)
}

func (p *PolicyGatekeeper) ConfirmScaffold(req tools.ScaffoldApprovalRequest) bool {
	return p.ConfirmScaffoldWithDecision(req).Approved
}

func (p *PolicyGatekeeper) ConfirmScaffoldWithDecision(req tools.ScaffoldApprovalRequest) tools.ScaffoldApprovalDecision {
	if p.next == nil {
		return tools.ScaffoldApprovalDecision{Approved: false}
	}
	return tools.ConfirmThinkStateScaffoldWithDecision(p.next, req)
}

func (p *PolicyGatekeeper) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	if p.next == nil {
		return false, nil, "No gatekeeper configured"
	}
	if prg, ok := p.next.(PlanReviewGatekeeper); ok {
		return prg.ReviewEpicPlan(plan)
	}
	summary := ""
	if plan != nil {
		summary = plan.SummaryMarkdown()
	}
	approved := p.next.ConfirmTransition("epic_plan_approval", summary)
	if approved {
		return true, plan, "Approved"
	}
	return false, nil, "Rejected at epic plan review"
}

func (p *PolicyGatekeeper) RecoverEpicNodes(failedPackages []flows.WorkPackage, prompt string) flows.NodeRecoveryDecision {
	if p.next != nil {
		if nrg, ok := p.next.(NodeRecoveryGatekeeper); ok {
			return nrg.RecoverEpicNodes(failedPackages, prompt)
		}
	}
	return flows.NodeRecoveryDecision{Action: flows.RecoverySkip}
}

func (p *PolicyGatekeeper) GuidedAutoContinueSeconds(spaceID string) int {
	if p != nil && p.workspaceManager != nil && spaceID != "" {
		settings, err := p.workspaceManager.GetSpaceSettings(spaceID)
		if err == nil {
			return settings.GuidedAutoContinueSeconds
		}
		if p.logger != nil && !errors.Is(err, os.ErrNotExist) {
			p.logger.Warn("failed loading space settings for GuidedAutoContinueSeconds", "space_id", spaceID, "error", err)
		}
	}
	return thinkspace.DefaultGuidedAutoContinueSeconds
}

func (p *PolicyGatekeeper) AwaitPhaseGate(req flows.PhaseGateRequest, autoContinueSeconds int) flows.PhaseGateDecision {
	if autoContinueSeconds < 0 {
		autoContinueSeconds = thinkspace.DefaultGuidedAutoContinueSeconds
	}
	if p.next != nil {
		if pg, ok := p.next.(PhaseGatekeeper); ok {
			return pg.AwaitPhaseGate(req, autoContinueSeconds)
		}
		if p.next.ConfirmTransition("guided_phase_continue", req.Prompt) {
			return flows.PhaseGateDecision{Action: flows.PhaseGateContinue}
		}
		return flows.PhaseGateDecision{Action: flows.PhaseGateStop, Guidance: "Stopped at phase gate"}
	}
	return flows.PhaseGateDecision{Action: flows.PhaseGateContinue}
}

func ApplyContextGate(gatekeeper Gatekeeper, turnContext TurnContext, bundle *cognition.ThinkBundle) bool {
	approved, _, _ := ApplyContextGateTracked(gatekeeper, turnContext, bundle)
	return approved
}

func ApplyContextGateTracked(
	gatekeeper Gatekeeper,
	turnContext TurnContext,
	bundle *cognition.ThinkBundle,
) (approved bool, droppedNodeIDs []uuid.UUID, droppedFilePaths []string) {
	ok, _, droppedNodes, droppedFiles := ApplyContextGateWithDigests(gatekeeper, turnContext, bundle, nil)
	return ok, droppedNodes, droppedFiles
}

// ApplyContextGateWithDigests evaluates gatekeeper.ReviewContext and prunes bundle's Workbench,
// WorkingMemory, and LongTermMemory (preserving StableMemory vs RecalledMemory partitioning)
// according to the user's retained selections.
func ApplyContextGateWithDigests(
	gatekeeper Gatekeeper,
	turnContext TurnContext,
	bundle *cognition.ThinkBundle,
	activeDigests []thinkgraph.DigestMeta,
) (approved bool, droppedDigestIDs []uuid.UUID, droppedNodeIDs []uuid.UUID, droppedFilePaths []string) {
	if gatekeeper == nil {
		return true, nil, nil, nil
	}

	decision := gatekeeper.ReviewContext(turnContext)
	if !decision.Approved {
		return false, nil, nil, nil
	}

	if bundle == nil {
		return true, nil, nil, nil
	}

	if decision.RetainedFilePaths != nil {
		retainedPaths := make(map[string]bool, len(decision.RetainedFilePaths))
		for _, p := range decision.RetainedFilePaths {
			retainedPaths[p] = true
		}
		var prunedWorkbench []cognition.WorkbenchItem
		for _, item := range bundle.Workbench {
			if retainedPaths[item.Path] {
				prunedWorkbench = append(prunedWorkbench, item)
			} else {
				droppedFilePaths = append(droppedFilePaths, item.Path)
			}
		}
		bundle.Workbench = prunedWorkbench
	}

	if decision.RetainedDigestIndices != nil {
		retainedDigestIdx := make(map[int]bool, len(decision.RetainedDigestIndices))
		for _, idx := range decision.RetainedDigestIndices {
			retainedDigestIdx[idx] = true
		}

		digestIDBySummary := make(map[string][]uuid.UUID, len(activeDigests))
		for _, d := range activeDigests {
			if d.Summary != "" && d.ID != uuid.Nil() {
				digestIDBySummary[d.Summary] = append(digestIDBySummary[d.Summary], d.ID)
			}
		}
		recordDroppedSummary := func(summary string) {
			if ids := digestIDBySummary[summary]; len(ids) > 0 {
				droppedDigestIDs = append(droppedDigestIDs, ids[0])
				digestIDBySummary[summary] = ids[1:]
			}
		}

		if bundle.Trajectory.HasPartitionedMemory() {
			stableLen := len(bundle.Trajectory.StableMemory)
			var nextStable []string
			for i, item := range bundle.Trajectory.StableMemory {
				if retainedDigestIdx[i] {
					nextStable = append(nextStable, item)
				} else {
					recordDroppedSummary(item)
				}
			}
			var nextRecalled []string
			for j, item := range bundle.Trajectory.RecalledMemory {
				if retainedDigestIdx[stableLen+j] {
					nextRecalled = append(nextRecalled, item)
				} else {
					recordDroppedSummary(item)
				}
			}
			bundle.Trajectory.StableMemory = nextStable
			bundle.Trajectory.RecalledMemory = nextRecalled
			combined := make([]string, 0, len(nextStable)+len(nextRecalled))
			combined = append(combined, nextStable...)
			combined = append(combined, nextRecalled...)
			bundle.Trajectory.LongTermMemory = combined
		} else {
			var nextLTM []string
			for i, item := range bundle.Trajectory.LongTermMemory {
				if retainedDigestIdx[i] {
					nextLTM = append(nextLTM, item)
				} else {
					recordDroppedSummary(item)
				}
			}
			bundle.Trajectory.LongTermMemory = nextLTM
		}
	}

	if decision.RetainedHistoryIndices != nil {
		retainedIndices := make(map[int]bool, len(decision.RetainedHistoryIndices))
		retainedCatalyst := false
		catalystIndex := len(bundle.Trajectory.WorkingMemory)

		for _, idx := range decision.RetainedHistoryIndices {
			retainedIndices[idx] = true
			if idx == catalystIndex {
				retainedCatalyst = true
			}
		}

		if bundle.Trajectory.Catalyst.Content != "" && !retainedCatalyst {
			return false, nil, nil, nil
		}

		var prunedMemory []cognition.TrajectoryEvent
		for i, item := range bundle.Trajectory.WorkingMemory {
			if retainedIndices[i] {
				prunedMemory = append(prunedMemory, item)
			} else if item.ID != uuid.Nil() {
				droppedNodeIDs = append(droppedNodeIDs, item.ID)
			}
		}
		bundle.Trajectory.WorkingMemory = prunedMemory
	}

	return true, droppedDigestIDs, droppedNodeIDs, droppedFilePaths
}
