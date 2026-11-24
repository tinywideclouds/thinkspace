package turn

import (
	"context"
	"fmt"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// ResolutionStep executes ActionResolve directives against CandidateTracker,
// recording a pre-merge VCS checkpoint when merging waves during an EpicFlow.
type ResolutionStep struct {
	tracker *CandidateTracker
	service *thinkspace.Service
}

func NewResolutionStep(tracker *CandidateTracker) *ResolutionStep {
	return &ResolutionStep{tracker: tracker}
}

func NewResolutionStepWithService(tracker *CandidateTracker, service *thinkspace.Service) *ResolutionStep {
	return &ResolutionStep{tracker: tracker, service: service}
}

func (s *ResolutionStep) Action() flows.FlowAction {
	return flows.ActionResolve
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
	if spec.Accept && execCtx != nil && execCtx.State.EpicPlan != nil && s.service != nil && execCtx.ParentAddress != nil {
		checkpointReason := spec.Reason
		if checkpointReason == "" {
			checkpointReason = fmt.Sprintf("epic wave %d pre-merge checkpoint", execCtx.State.WaveIndex)
		}
		_, _ = s.service.Checkpoint(ctx, execCtx.ParentAddress, checkpointReason)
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
