package flows

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"text/template"
)

const defaultMaxFanOutAutoRetries = 1

type FanOutConfig struct {
	MaxSteps       int    `yaml:"max_steps"`
	MaxAutoRetries *int   `yaml:"max_auto_retries,omitempty"`
	RetryPrompt    string `yaml:"retry_prompt"`
	ReviewPrompt   string `yaml:"review_prompt"`
	RefinePrompt   string `yaml:"refine_prompt"`
}

type fanOutReviewBranchView struct {
	CandidateID string
	BareID      string
	AgentID     string
	Passed      bool
	Trace       string
	Diff        string
	Instruction string
}

type fanOutReviewTemplateData struct {
	Prompt   string
	Branches []fanOutReviewBranchView
}

type FanOutFlow struct {
	logger *slog.Logger
	config FanOutConfig
}

func NewFanOutFlow(logger *slog.Logger, config FanOutConfig) *FanOutFlow {
	return &FanOutFlow{
		logger: logger,
		config: config,
	}
}

func (f *FanOutFlow) Name() string {
	return "FanOutFlow"
}

func (f *FanOutFlow) MaxSteps() int {
	if f.config.MaxSteps <= 0 {
		return 20
	}
	return f.config.MaxSteps
}

func (f *FanOutFlow) effectiveMaxAutoRetries(state FlowState) int {
	if state.MaxAutoRetries > 0 {
		return state.MaxAutoRetries
	}
	if f.config.MaxAutoRetries != nil {
		if *f.config.MaxAutoRetries < 0 {
			return 0
		}
		return *f.config.MaxAutoRetries
	}
	return defaultMaxFanOutAutoRetries
}

// ApplyDirective implements StatefulFlow so FanOutFlow tracks auto-retries and user recovery retries cleanly.
func (f *FanOutFlow) ApplyDirective(state *FlowState, directive FlowDirective) {
	if directive.Action == ActionSpawnAgents {
		if state.SpawnAttempts > 0 && state.RecoveryDecision == nil {
			state.AutoRetryCount++
		}
		if state.RecoveryDecision != nil {
			guidance := strings.TrimSpace(state.RecoveryDecision.Guidance)
			if guidance != "" {
				for i := range state.InitialTasks {
					state.InitialTasks[i].Instruction = strings.TrimSpace(state.InitialTasks[i].Instruction) + "\n\nRecovery Guidance:\n" + guidance
				}
			}
			state.RecoveryDecision = nil
		}
	}
}

// ReduceOutcome implements StatefulFlow.
func (f *FanOutFlow) ReduceOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome) {
	if directive.Action == ActionGate && directive.Gate != nil && directive.Gate.Kind == GateKindNodeRecovery {
		if outcome.Recovery == nil || outcome.Recovery.Action != RecoveryRetry {
			state.Aborted = true
			if outcome.Recovery != nil && strings.TrimSpace(outcome.Recovery.Guidance) != "" {
				state.ApprovalReason = strings.TrimSpace(outcome.Recovery.Guidance)
			} else if state.LastFailureTrace != "" {
				state.ApprovalReason = state.LastFailureTrace
			}
		}
	}
}

func (f *FanOutFlow) cloneSpawnTasks(initial []SubAgentTask, extraGuidance string) []SubAgentTask {
	tasks := make([]SubAgentTask, len(initial))
	guidance := strings.TrimSpace(extraGuidance)
	for i, t := range initial {
		tCopy := t
		if t.TargetFiles != nil {
			tCopy.TargetFiles = append([]string(nil), t.TargetFiles...)
		}
		if t.ParentNodeIDs != nil {
			tCopy.ParentNodeIDs = append(tCopy.ParentNodeIDs[:0:0], t.ParentNodeIDs...)
		}
		if guidance != "" {
			tCopy.Instruction = strings.TrimSpace(tCopy.Instruction) + "\n\nRecovery Guidance:\n" + guidance
		}
		tCopy.RetryPrompt = f.config.RetryPrompt
		tasks[i] = tCopy
	}
	return tasks
}

func buildFailedPackagesSummary(tasks []SubAgentTask, records []AgentRecord, fallbackTrace string) []WorkPackage {
	recByAgent := make(map[string]AgentRecord, len(records))
	for _, r := range records {
		if r.AgentID != "" {
			recByAgent[r.AgentID] = r
		}
	}
	pkgs := make([]WorkPackage, 0, len(tasks))
	for i, t := range tasks {
		id := strings.TrimSpace(t.AgentID)
		if id == "" {
			id = fmt.Sprintf("agent-%d", i+1)
		}
		trace := fallbackTrace
		if rec, ok := recByAgent[id]; ok && strings.TrimSpace(rec.VerificationTrace) != "" {
			trace = strings.TrimSpace(rec.VerificationTrace)
		}
		pkgs = append(pkgs, WorkPackage{
			ID:           id,
			Title:        id,
			Instruction:  t.Instruction,
			TargetFiles:  append([]string(nil), t.TargetFiles...),
			AgentCount:   1,
			Status:       WorkPackageFailed,
			FailureTrace: trace,
		})
	}
	return pkgs
}

func (f *FanOutFlow) renderAssistedReviewPrompt(state FlowState) string {
	raw := strings.TrimSpace(f.config.ReviewPrompt)
	if raw == "" {
		return ""
	}

	branches := make([]fanOutReviewBranchView, 0, len(state.Candidates))
	var branchIDs []string
	for _, c := range state.Candidates {
		branches = append(branches, fanOutReviewBranchView{
			CandidateID: c.BranchRef(),
			BareID:      c.ID,
			AgentID:     c.AgentID,
			Passed:      c.Passed,
			Trace:       c.Trace,
			Diff:        c.Diff,
			Instruction: c.Instruction,
		})
		branchIDs = append(branchIDs, c.BranchRef())
	}

	tmpl, err := template.New("fanout_review").Parse(raw)
	if err != nil {
		if f.logger != nil {
			f.logger.Warn("failed parsing fanout review_prompt template; using fallback summary prompt", "error", err)
		}
		return fmt.Sprintf("Compare and review candidate branches [%s] for request: %s", strings.Join(branchIDs, ", "), state.Prompt)
	}
	var buf bytes.Buffer
	if execErr := tmpl.Execute(&buf, fanOutReviewTemplateData{
		Prompt:   state.Prompt,
		Branches: branches,
	}); execErr != nil {
		if f.logger != nil {
			f.logger.Warn("failed executing fanout review_prompt template; using fallback summary prompt", "error", execErr)
		}
		return fmt.Sprintf("Compare and review candidate branches [%s] for request: %s", strings.Join(branchIDs, ", "), state.Prompt)
	}
	if rendered := strings.TrimSpace(buf.String()); rendered != "" {
		return rendered
	}
	return fmt.Sprintf("Compare and review candidate branches [%s] for request: %s", strings.Join(branchIDs, ", "), state.Prompt)
}

func resolveEffectiveFanOutMode(state FlowState) ExecutionMode {
	if norm := NormalizeExecutionMode(string(state.ExecutionMode)); norm != ExecutionModeDefault {
		if norm == ExecutionModeCompetitive && len(state.InitialTasks) <= 1 && len(state.Candidates) <= 1 {
			return ExecutionModeDirect
		}
		return norm
	}
	if len(state.InitialTasks) == 1 && len(state.Candidates) == 1 {
		return ExecutionModeDirect
	}
	return ExecutionModeCompetitive
}

func collectPassedCandidateIDs(candidates []Candidate) []string {
	var ids []string
	for _, c := range candidates {
		if c.Passed && strings.TrimSpace(c.ID) != "" {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

func collectMergeableCandidateIDs(candidates []Candidate) []string {
	if passed := collectPassedCandidateIDs(candidates); len(passed) > 0 {
		return passed
	}
	var all []string
	for _, c := range candidates {
		if strings.TrimSpace(c.ID) != "" {
			all = append(all, c.ID)
		}
	}
	return all
}

func (f *FanOutFlow) Next(state FlowState) FlowDirective {
	if state.ResolutionDone || state.SynthesisDone || state.Aborted {
		summary := ""
		if state.LastStep != nil {
			summary = state.LastStep.Text
		}
		if state.Aborted && summary == "" {
			summary = "Flow cancelled after recovery failure."
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: summary,
		}
	}

	if len(state.Candidates) == 0 && state.UserStrategy == "" {
		if len(state.InitialTasks) == 0 {
			return FlowDirective{
				Action: ActionError,
				Error:  fmt.Errorf("supervisor provided no valid agent_tasks to execute"),
			}
		}

		// First attempt
		if state.SpawnAttempts == 0 {
			return FlowDirective{
				StepID: "spawn_initial",
				Action: ActionSpawnAgents,
				Tasks:  f.cloneSpawnTasks(state.InitialTasks, ""),
			}
		}

		// User explicitly chose RecoveryRetry at the after-the-fact recovery gate
		if state.RecoveryDecision != nil && state.RecoveryDecision.Action == RecoveryRetry {
			return FlowDirective{
				StepID:  fmt.Sprintf("spawn_manual_recovery_%d", state.SpawnAttempts),
				Action:  ActionSpawnAgents,
				Summary: "Retrying flow tasks after user recovery confirmation...",
				Tasks:   f.cloneSpawnTasks(state.InitialTasks, state.RecoveryDecision.Guidance),
			}
		}

		// Automatic self-retry before ever bothering the user
		maxAuto := f.effectiveMaxAutoRetries(state)
		if state.AutoRetryCount < maxAuto {
			return FlowDirective{
				StepID:  fmt.Sprintf("spawn_auto_retry_%d", state.AutoRetryCount+1),
				Action:  ActionSpawnAgents,
				Summary: fmt.Sprintf("Sub-agents failed before delivering candidates; auto-retrying (attempt %d/%d)...", state.AutoRetryCount+2, maxAuto+1),
				Tasks:   f.cloneSpawnTasks(state.InitialTasks, ""),
			}
		}

		// Auto-retry exhausted -> escalate to user via after-the-fact GateKindNodeRecovery
		prompt := "Automatic flow retry failed before delivering candidate branches. Retry again or cancel?"
		if state.LastFailureTrace != "" {
			prompt = fmt.Sprintf("Automatic flow retry failed before delivering candidate branches:\n\n%s\n\nRetry again or cancel?", state.LastFailureTrace)
		}
		return FlowDirective{
			StepID: fmt.Sprintf("flow_recovery_gate_%d", state.SpawnAttempts),
			Action: ActionGate,
			Gate: &GateSpec{
				Kind:           GateKindNodeRecovery,
				Prompt:         prompt,
				FailedPackages: buildFailedPackagesSummary(state.InitialTasks, state.AgentRecords, state.LastFailureTrace),
			},
		}
	}

	mode := resolveEffectiveFanOutMode(state)
	passedIDs := collectPassedCandidateIDs(state.Candidates)

	// Collaborative ("mini-epic") mode: parallel disjoint workers mechanically assemble onto one
	// combined candidate branch (zero LLM synthesis) and then route straight to candidate review.
	if mode == ExecutionModeCollaborative && !state.CollaborativeAssembled && state.UserStrategy == "" {
		if len(passedIDs) > 1 {
			return FlowDirective{
				StepID: "assemble_collaborative",
				Action: ActionResolve,
				Resolution: &ResolutionSpec{
					CandidateIDs:      passedIDs,
					Accept:            false,
					AssembleNewBranch: true,
					Reason:            "Assembled collaborative parallel worker outputs",
					FinalizeRest:      true,
				},
			}
		}
	}

	if len(state.Candidates) > 0 && state.AutoChallengeBeforeReview && !state.ChallengeDone && state.UserStrategy == "" && len(passedIDs) > 0 {
		return FlowDirective{
			StepID: "auto_challenge",
			Action: ActionChallenge,
			Challenge: &ChallengeSpec{
				Retention: state.ChallengeRetention,
			},
		}
	}

	if len(state.Candidates) > 0 && state.UserStrategy == "" {
		if mode == ExecutionModeDirect || (mode == ExecutionModeCollaborative && (state.CollaborativeAssembled || len(state.Candidates) == 1)) {
			return FlowDirective{Action: ActionManualReview}
		}
		return FlowDirective{Action: ActionRequestStrategy}
	}

	if state.UserStrategy != "" {
		switch state.UserStrategy {
		case StrategySkip:
			return FlowDirective{Action: ActionFinish}

		case StrategyMerge:
			mergeIDs := collectMergeableCandidateIDs(state.Candidates)
			if !state.CollaborativeAssembled && len(mergeIDs) > 1 {
				return FlowDirective{
					StepID: "merge_candidates",
					Action: ActionResolve,
					Resolution: &ResolutionSpec{
						CandidateIDs:      mergeIDs,
						Accept:            state.AutoAccept,
						AssembleNewBranch: true,
						Reason:            "Mechanically merged non-competing candidate branches",
						FinalizeRest:      true,
					},
				}
			}
			if state.AutoAccept && len(mergeIDs) == 1 {
				return FlowDirective{
					StepID: "accept_merged_candidate",
					Action: ActionResolve,
					Resolution: &ResolutionSpec{
						CandidateIDs: mergeIDs,
						Accept:       true,
						Reason:       "Accepted merged candidate branch",
						FinalizeRest: true,
					},
				}
			}
			return FlowDirective{Action: ActionManualReview}

		case StrategyReview:
			if reviewPrompt := f.renderAssistedReviewPrompt(state); reviewPrompt != "" && !state.CompletedSteps["assisted_review"] {
				var digest string
				if len(state.InitialTasks) > 0 {
					digest = state.InitialTasks[0].ContextDigest
				}
				return FlowDirective{
					StepID: "assisted_review",
					Action: ActionRunLLM,
					Cognition: &CognitionSpec{
						Role:               "milestone_summary",
						Prompt:             reviewPrompt,
						ContextDigest:      digest,
						TargetSubGraph:     "parent",
						ParentNodeID:       state.LastOptionsNodeID,
						AnticipateResponse: true,
						AllowTools:         false,
					},
				}
			}
			return FlowDirective{Action: ActionManualReview}

		case StrategyManual:
			return FlowDirective{Action: ActionManualReview}

		case StrategyChallenge:
			if !state.ChallengeDone {
				return FlowDirective{
					StepID: "on_demand_challenge",
					Action: ActionChallenge,
					Challenge: &ChallengeSpec{
						Retention: state.ChallengeRetention,
					},
				}
			}
			if mode == ExecutionModeDirect || (mode == ExecutionModeCollaborative && state.CollaborativeAssembled) {
				return FlowDirective{Action: ActionManualReview}
			}
			return FlowDirective{Action: ActionRequestStrategy}

		case StrategyRefine:
			return FlowDirective{
				Action:     ActionSynthesize,
				AutoAccept: state.AutoAccept,
				Tasks: []SubAgentTask{
					{Instruction: f.config.RefinePrompt},
				},
			}

		default:
			return FlowDirective{
				Action: ActionError,
				Error:  fmt.Errorf("unknown flow strategy: %s", state.UserStrategy),
			}
		}
	}

	return FlowDirective{Action: ActionFinish}
}
