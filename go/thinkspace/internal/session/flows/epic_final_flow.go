package flows

import "strings"

// EpicFinalResolutionConfig configures the terminal resolution state machine for a staged Epic branch.
type EpicFinalResolutionConfig struct {
	CandidateID          string
	Summary              string
	ContextDigest        string
	AssistedReviewPrompt string
}

// EpicFinalResolutionFlow drives the terminal Epic gate ([Manual Review] [Assisted Review]
// [Adversarial Audit] [Refine] [Cancel]) against the parent base branch (e.g., "main") after
// all Epic waves have been staged and squashed into a single deliverable candidate branch.
type EpicFinalResolutionFlow struct {
	cfg EpicFinalResolutionConfig
}

func NewEpicFinalResolutionFlow(cfg EpicFinalResolutionConfig) *EpicFinalResolutionFlow {
	return &EpicFinalResolutionFlow{cfg: cfg}
}

func (f *EpicFinalResolutionFlow) Name() string  { return "EpicFinalResolutionFlow" }
func (f *EpicFinalResolutionFlow) MaxSteps() int { return 10 }

func (f *EpicFinalResolutionFlow) activeCandidateID(state FlowState) string {
	if len(state.Candidates) > 0 && strings.TrimSpace(state.Candidates[0].ID) != "" {
		return state.Candidates[0].ID
	}
	return f.cfg.CandidateID
}

func (f *EpicFinalResolutionFlow) Next(state FlowState) FlowDirective {
	activeCandID := f.activeCandidateID(state)

	if state.AutoChallengeBeforeReview && !state.ChallengeDone && state.UserStrategy == "" {
		return FlowDirective{
			StepID: "epic_auto_challenge",
			Action: ActionChallenge,
			Challenge: &ChallengeSpec{
				CandidateID: activeCandID,
				Retention:   state.ChallengeRetention,
			},
		}
	}

	if state.UserStrategy == "" {
		return FlowDirective{
			StepID: "epic_final_strategy",
			Action: ActionRequestStrategy,
		}
	}

	switch state.UserStrategy {
	case StrategyChallenge:
		if !state.ChallengeDone {
			return FlowDirective{
				StepID: "epic_final_challenge",
				Action: ActionChallenge,
				Challenge: &ChallengeSpec{
					CandidateID: activeCandID,
					Retention:   state.ChallengeRetention,
				},
			}
		}
		return FlowDirective{
			StepID: "epic_final_strategy_post_challenge",
			Action: ActionRequestStrategy,
		}

	case StrategySkip:
		if !state.ResolutionDone {
			return FlowDirective{
				StepID: "epic_final_cancel",
				Action: ActionResolve,
				Resolution: &ResolutionSpec{
					CandidateIDs: []string{activeCandID},
					Accept:       false,
					Reason:       "Epic cancelled at final review",
					FinalizeRest: true,
				},
			}
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: "Epic cancelled; base branch left untouched.",
		}

	case StrategyReview:
		if !state.CompletedSteps["epic_assisted_review"] {
			return FlowDirective{
				StepID: "epic_assisted_review",
				Action: ActionRunLLM,
				Cognition: &CognitionSpec{
					Role:               "milestone_summary",
					Prompt:             f.cfg.AssistedReviewPrompt,
					ContextDigest:      f.cfg.ContextDigest,
					TargetSubGraph:     "parent",
					ParentNodeID:       state.LastOptionsNodeID,
					AnticipateResponse: true,
					AllowTools:         false,
				},
			}
		}
		if !state.ResolutionDone {
			return FlowDirective{
				StepID: "epic_final_manual",
				Action: ActionManualReview,
			}
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: f.cfg.Summary,
		}

	case StrategyManual:
		if !state.ResolutionDone {
			return FlowDirective{
				StepID: "epic_final_manual",
				Action: ActionManualReview,
			}
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: f.cfg.Summary,
		}

	case StrategyRefine:
		if !state.ResolutionDone && !state.SynthesisDone && !state.Aborted {
			return FlowDirective{
				StepID:     "epic_final_refine",
				Action:     ActionSynthesize,
				AutoAccept: state.AutoAccept,
			}
		}
		summary := f.cfg.Summary
		if state.LastStep != nil && strings.TrimSpace(state.LastStep.Text) != "" {
			summary = state.LastStep.Text
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: summary,
		}

	default:
		return FlowDirective{
			Action:  ActionFinish,
			Summary: f.cfg.Summary,
		}
	}
}
