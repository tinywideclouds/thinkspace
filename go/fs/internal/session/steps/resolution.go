package steps

import (
	"context"
	"fmt"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// ResolutionStep executes ActionResolve directives against candidate.CandidateTracker,
// assembling multi-candidate waves into a single combined branch commit on the active BaseBranch.
type ResolutionStep struct {
	tracker *candidate.CandidateTracker
	service *thinkspace.Service
}

func NewResolutionStep(tracker *candidate.CandidateTracker) *ResolutionStep {
	return &ResolutionStep{tracker: tracker}
}

func NewResolutionStepWithService(tracker *candidate.CandidateTracker, service *thinkspace.Service) *ResolutionStep {
	return &ResolutionStep{tracker: tracker, service: service}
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

func (s *ResolutionStep) canAssembleMultiCandidateWave(candidateIDs []string) ([]flows.Candidate, bool) {
	if s.tracker == nil || s.service == nil || len(candidateIDs) <= 1 {
		return nil, false
	}
	all := s.tracker.Candidates()
	byID := make(map[string]flows.Candidate, len(all))
	for _, c := range all {
		byID[candidate.NormalizeID(c.ID)] = c
	}

	matched := make([]flows.Candidate, 0, len(candidateIDs))
	materializedCount := 0
	for _, rawID := range candidateIDs {
		norm := candidate.NormalizeID(rawID)
		cand, ok := byID[norm]
		if !ok {
			return nil, false
		}
		if len(cand.Files) > 0 {
			materializedCount++
		}
		matched = append(matched, cand)
	}
	return matched, materializedCount == len(candidateIDs)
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

	if spec.Accept && execCtx != nil && execCtx.State.EpicPlan != nil && s.service != nil && execCtx.ParentAddress != nil {
		checkpointReason := spec.Reason
		if checkpointReason == "" {
			checkpointReason = fmt.Sprintf("epic wave %d pre-merge checkpoint", execCtx.State.WaveIndex)
		}
		_, _ = s.service.CheckpointOnBranch(ctx, execCtx.ParentAddress, baseBranch, checkpointReason)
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
