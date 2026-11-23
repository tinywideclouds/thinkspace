package turn

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

// ResolutionStep executes ActionResolve directives against CandidateTracker.
type ResolutionStep struct {
	tracker *CandidateTracker
}

func NewResolutionStep(tracker *CandidateTracker) *ResolutionStep {
	return &ResolutionStep{tracker: tracker}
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
