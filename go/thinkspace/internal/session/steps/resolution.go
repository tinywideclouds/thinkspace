package steps

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ResolutionStep executes ActionResolve directives against candidate.CandidateTracker,
// assembling multi-candidate waves or collaborative disjoint branches into a single branch commit.
type ResolutionStep struct {
	logger   *slog.Logger
	session  SessionState
	registry *config.Registry
	tracker  *candidate.CandidateTracker
	service  *thinkspace.Service
}

func NewResolutionStep(tracker *candidate.CandidateTracker) *ResolutionStep {
	return &ResolutionStep{tracker: tracker}
}

func NewResolutionStepWithService(tracker *candidate.CandidateTracker, service *thinkspace.Service) *ResolutionStep {
	return &ResolutionStep{tracker: tracker, service: service}
}

func NewResolutionStepWithLogger(logger *slog.Logger, tracker *candidate.CandidateTracker, service *thinkspace.Service) *ResolutionStep {
	return &ResolutionStep{logger: logger, tracker: tracker, service: service}
}

func NewResolutionStepWithDomain(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	tracker *candidate.CandidateTracker,
	service *thinkspace.Service,
) *ResolutionStep {
	return &ResolutionStep{
		logger:   logger,
		session:  session,
		registry: registry,
		tracker:  tracker,
		service:  service,
	}
}

func (s *ResolutionStep) Action() flows.FlowAction {
	return flows.ActionResolve
}

func (s *ResolutionStep) resolveBaseBranch(execCtx *flows.ExecutionContext) string {
	if execCtx != nil && strings.TrimSpace(execCtx.BaseBranch) != "" {
		return strings.TrimSpace(execCtx.BaseBranch)
	}
	if s.tracker != nil {
		return s.tracker.BaseBranch()
	}
	if s.service != nil {
		return s.service.DefaultBranch()
	}
	return "main"
}

func (s *ResolutionStep) resolveActiveSpace(parentAddr *thinkgraph.ChatAddress) thinkstate.ThinkState {
	if s.session == nil || s.registry == nil {
		return nil
	}
	activeTS := strings.TrimSpace(s.session.ActiveThinkState())
	if activeTS == "" {
		return nil
	}
	effectiveReg := bundle.ResolveEffectiveRegistry(s.registry, s.service, parentAddr)
	if effectiveReg == nil {
		return nil
	}
	space, ok := effectiveReg.GetThinkState(activeTS)
	if !ok {
		return nil
	}
	return space
}

func (s *ResolutionStep) matchCandidatesByID(candidateIDs []string, fallbackPool []flows.Candidate) ([]flows.Candidate, bool) {
	if len(candidateIDs) == 0 {
		return nil, false
	}
	byID := make(map[string]flows.Candidate)
	if s.tracker != nil {
		for _, c := range s.tracker.Candidates() {
			byID[candidate.NormalizeID(c.ID)] = c
		}
	}
	for _, c := range fallbackPool {
		norm := candidate.NormalizeID(c.ID)
		if _, exists := byID[norm]; !exists {
			byID[norm] = c
		}
	}

	matched := make([]flows.Candidate, 0, len(candidateIDs))
	for _, rawID := range candidateIDs {
		norm := candidate.NormalizeID(rawID)
		cand, ok := byID[norm]
		if !ok {
			return nil, false
		}
		matched = append(matched, cand)
	}
	return matched, true
}

func (s *ResolutionStep) canAssembleMultiCandidateWave(candidateIDs []string) ([]flows.Candidate, bool) {
	if s.tracker == nil || s.service == nil || len(candidateIDs) <= 1 {
		return nil, false
	}
	matched, ok := s.matchCandidatesByID(candidateIDs, nil)
	if !ok {
		return nil, false
	}
	for _, c := range matched {
		if len(c.Files) == 0 && strings.TrimSpace(c.Diff) == "" {
			return nil, false
		}
	}
	return matched, true
}

func (s *ResolutionStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if directive.Resolution == nil {
		if s.tracker != nil {
			if err := s.tracker.Finalize(ctx, "Skipped by user"); err != nil {
				return flows.StepOutcome{}, err
			}
		}
		return flows.StepOutcome{StepID: directive.StepID, Resolved: true}, nil
	}

	spec := directive.Resolution
	baseBranch := s.resolveBaseBranch(execCtx)

	// Collaborative / StrategyMerge mechanical assembly: merge disjoint worker branches into one
	// combined candidate branch without running an LLM synthesis pass.
	if spec.AssembleNewBranch && len(spec.CandidateIDs) > 1 && execCtx != nil && execCtx.ParentAddress != nil && s.service != nil && s.tracker != nil {
		var fallbackPool []flows.Candidate
		fallbackPool = append(fallbackPool, execCtx.State.Candidates...)
		if execCtx.State.LastStep != nil {
			fallbackPool = append(fallbackPool, execCtx.State.LastStep.Candidates...)
		}
		matchedCands, foundAll := s.matchCandidatesByID(spec.CandidateIDs, fallbackPool)
		if foundAll && len(matchedCands) > 1 {
			conflicts, _, _ := candidate.DetectCandidateFileConflicts(matchedCands, execCtx.State.AgentRecords, spec.CandidateIDs)
			if len(conflicts) > 0 {
				return flows.StepOutcome{}, &candidate.CandidateCollisionError{Conflicts: conflicts}
			}

			selections := make([]flows.CandidateFileSelection, 0, len(matchedCands))
			for _, c := range matchedCands {
				selections = append(selections, flows.CandidateFileSelection{
					CandidateID: c.ID,
					Paths:       []string{"*"},
				})
			}

			shortID := uuid.NewV7().String()[:8]
			combinedID := fmt.Sprintf("%s-collab-%s", execCtx.ParentAddress.ChatID, shortID)
			reason := strings.TrimSpace(spec.Reason)
			if reason == "" {
				reason = fmt.Sprintf("Assembled %d collaborative worker outputs", len(matchedCands))
			}

			verifySpace := s.resolveActiveSpace(execCtx.ParentAddress)
			assembled, assembledRec, err := candidate.AssembleCandidatesIntoBranchOnRef(
				ctx,
				s.service,
				execCtx.ParentAddress,
				baseBranch,
				combinedID,
				"collaborative",
				matchedCands,
				selections,
				verifySpace,
				reason,
			)
			if err != nil {
				return flows.StepOutcome{}, fmt.Errorf("assembling collaborative worker branches: %w", err)
			}

			s.tracker.RegisterCandidate(assembled)
			for _, c := range matchedCands {
				if err := s.tracker.RetireMergedCandidate(ctx, c.ID, reason, nil); err != nil {
					return flows.StepOutcome{}, err
				}
			}

			// When AutoAccept (spec.Accept) is true AND verification passed, accept onto baseBranch immediately!
			// If verification failed on the combined tree, leave Resolved=false so FanOutFlow drops into ManualReview.
			if spec.Accept && assembled.Passed {
				if err := s.tracker.ResolveCandidate(ctx, assembled.ID, true, reason); err != nil {
					return flows.StepOutcome{}, fmt.Errorf("auto-accepting assembled branch %s: %w", assembled.ID, err)
				}
				if spec.FinalizeRest {
					if err := s.tracker.Finalize(ctx, "Flow finalized"); err != nil {
						return flows.StepOutcome{}, err
					}
				}
				return flows.StepOutcome{
					StepID:       directive.StepID,
					Text:         fmt.Sprintf("Mechanically merged and accepted %d candidate branches.", len(matchedCands)),
					Candidates:   []flows.Candidate{assembled},
					AgentRecords: []flows.AgentRecord{assembledRec},
					LeafNodeIDs:  []uuid.UUID{assembled.LeafNodeID},
					Synthesized:  &assembled,
					Resolved:     true,
				}, nil
			}

			if spec.FinalizeRest {
				// Retire any unselected/failed worker branches while keeping `assembled` live for ManualReview.
				for _, c := range s.tracker.Candidates() {
					if candidate.NormalizeID(c.ID) != candidate.NormalizeID(assembled.ID) {
						_ = s.tracker.ResolveCandidate(ctx, c.ID, false, "Superseded by mechanical merge")
					}
				}
			}

			return flows.StepOutcome{
				StepID:       directive.StepID,
				Candidates:   []flows.Candidate{assembled},
				AgentRecords: []flows.AgentRecord{assembledRec},
				LeafNodeIDs:  []uuid.UUID{assembled.LeafNodeID},
			}, nil
		}
	}

	// Do NOT snapshot onto an in-flight candidate/epic-stage-* staging branch before wave merge,
	// because that advances the staging branch off the candidate's fork point and breaks --ff-only.
	if spec.Accept && execCtx != nil && execCtx.State.EpicPlan != nil &&
		!strings.HasPrefix(baseBranch, "candidate/") &&
		s.service != nil && execCtx.ParentAddress != nil {
		checkpointReason := spec.Reason
		if checkpointReason == "" {
			checkpointReason = fmt.Sprintf("epic wave %d pre-merge checkpoint", execCtx.State.WaveIndex)
		}
		if _, cpErr := s.service.CheckpointOnBranch(ctx, execCtx.ParentAddress, baseBranch, checkpointReason); cpErr != nil && s.logger != nil {
			s.logger.WarnContext(ctx, "pre-merge checkpoint on epic staging branch skipped or failed",
				"branch", baseBranch,
				"wave_index", execCtx.State.WaveIndex,
				"error", cpErr,
			)
		}
	}

	if spec.Accept && execCtx != nil && execCtx.ParentAddress != nil {
		if matchedCands, ok := s.canAssembleMultiCandidateWave(spec.CandidateIDs); ok {
			selections := make([]flows.CandidateFileSelection, 0, len(matchedCands))
			for _, c := range matchedCands {
				selections = append(selections, flows.CandidateFileSelection{
					CandidateID: c.ID,
					Paths:       []string{"*"},
				})
			}

			shortID := uuid.NewV7().String()[:8]
			combinedID := fmt.Sprintf("%s-wave-%d-%s", execCtx.ParentAddress.ChatID, execCtx.State.WaveIndex+1, shortID)
			reason := strings.TrimSpace(spec.Reason)
			if reason == "" {
				reason = fmt.Sprintf("Merged %d wave candidates", len(matchedCands))
			}

			assembled, _, err := candidate.AssembleCandidatesIntoBranchOnRef(
				ctx,
				s.service,
				execCtx.ParentAddress,
				baseBranch,
				combinedID,
				"wave_merge",
				matchedCands,
				selections,
				nil,
				reason,
			)
			if err != nil {
				return flows.StepOutcome{}, fmt.Errorf("assembling multi-candidate wave: %w", err)
			}

			if err := s.service.ResolveCandidateOutcomeOnBranch(ctx, execCtx.ParentAddress, baseBranch, assembled.ID, assembled.Passed, true, reason); err != nil {
				return flows.StepOutcome{}, fmt.Errorf("accepting assembled wave branch %s: %w", assembled.ID, err)
			}

			for _, c := range matchedCands {
				if err := s.tracker.RetireMergedCandidate(ctx, c.ID, reason, nil); err != nil {
					return flows.StepOutcome{}, err
				}
			}
			if spec.FinalizeRest {
				if err := s.tracker.Finalize(ctx, "Flow finalized"); err != nil {
					return flows.StepOutcome{}, err
				}
			}

			return flows.StepOutcome{
				StepID:   directive.StepID,
				Resolved: true,
			}, nil
		}
	}

	if s.tracker != nil {
		for _, id := range spec.CandidateIDs {
			if err := s.tracker.ResolveCandidate(ctx, id, spec.Accept, spec.Reason); err != nil {
				return flows.StepOutcome{}, err
			}
		}
		if spec.FinalizeRest {
			if err := s.tracker.Finalize(ctx, "Flow finalized"); err != nil {
				return flows.StepOutcome{}, err
			}
		}
	}

	return flows.StepOutcome{
		StepID:   directive.StepID,
		Resolved: true,
	}, nil
}
