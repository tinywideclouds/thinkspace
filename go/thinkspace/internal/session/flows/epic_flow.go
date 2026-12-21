package flows

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"text/template"

	"uuid"
)

func init() {
	DefaultSlashRegistry().Register(SlashCommand{
		ID:           "flow:guided_epic",
		Slash:        "/guided",
		Label:        "Guided Epic",
		Description:  "Compile a dependency-ordered multi-phase DAG that reports milestones and pauses on the main timeline between verified waves.",
		Placeholder:  "Describe the multi-phase feature, audit, or refactoring goal...",
		Kind:         SlashKindMode,
		FlowOverride: "guided_epic",
		RequireArg:   false,
		IsEnabled: func(ctx SlashGateContext) bool {
			return ctx.AllowGuidedEpic
		},
	})
	DefaultSlashRegistry().Register(SlashCommand{
		ID:           "flow:epic",
		Slash:        "/epic",
		Label:        "Autonomous Epic",
		Description:  "Compile and execute a multi-wave dependency DAG autonomously through wave review to final staging.",
		Placeholder:  "Describe the multi-wave objective...",
		Kind:         SlashKindMode,
		FlowOverride: "epic",
		RequireArg:   false,
		IsEnabled: func(ctx SlashGateContext) bool {
			return ctx.AllowAgenticEpic
		},
	})
}

// EpicConfig configures the unified wave-scheduled EpicFlow orchestrator.
// When Guided is true, EpicFlow emits main-timeline phase milestones (honoring FanInMode)
// and pauses at timed phase continuation gates between waves.
type EpicConfig struct {
	Name             string `yaml:"name,omitempty"`
	Description      string `yaml:"description,omitempty"`
	Guided           bool   `yaml:"guided,omitempty"`
	MaxSteps         int    `yaml:"max_steps"`
	PlannerPrompt    string `yaml:"planner_prompt"`
	RetryPrompt      string `yaml:"retry_prompt"`
	WaveReviewPrompt string `yaml:"wave_review_prompt"`
	MilestonePrompt  string `yaml:"milestone_prompt,omitempty"`
	EnableWaveReview bool   `yaml:"enable_wave_review,omitempty"`
	SubFlow          Flow   `yaml:"-"`
}

type GuidedEpicConfig struct {
	Version          int    `yaml:"version"`
	Type             string `yaml:"type"`
	Driver           string `yaml:"driver,omitempty"`
	Name             string `yaml:"name"`
	Description      string `yaml:"description,omitempty"`
	MaxSteps         int    `yaml:"max_steps"`
	PlannerPrompt    string `yaml:"planner_prompt"`
	RetryPrompt      string `yaml:"retry_prompt"`
	MilestonePrompt  string `yaml:"milestone_prompt"`
	EnableWaveReview bool   `yaml:"enable_wave_review,omitempty"`
	SubFlow          Flow   `yaml:"-"`
}

// Validate ensures all required GuidedEpicFlow prompts are present in YAML and parse cleanly.
func (c GuidedEpicConfig) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("guided_epic flow config is missing required field 'name'")
	}
	if strings.TrimSpace(c.PlannerPrompt) == "" {
		return fmt.Errorf("guided_epic flow config is missing required prompt 'planner_prompt'")
	}
	if strings.TrimSpace(c.RetryPrompt) == "" {
		return fmt.Errorf("guided_epic flow config is missing required prompt 'retry_prompt'")
	}
	if _, err := template.New("retry_prompt").Parse(c.RetryPrompt); err != nil {
		return fmt.Errorf("guided_epic flow config has invalid template in 'retry_prompt': %w", err)
	}
	if strings.TrimSpace(c.MilestonePrompt) == "" {
		return fmt.Errorf("guided_epic flow config is missing required prompt 'milestone_prompt'")
	}
	if _, err := NewMilestonePromptRenderer(c.MilestonePrompt); err != nil {
		return fmt.Errorf("guided_epic flow config has invalid template in 'milestone_prompt': %w", err)
	}
	return nil
}

// EpicFlow compiles a multi-wave dependency DAG via the planner role, pauses at a Blueprint Gate
// where the user can tune per-node agent counts/fan-in modes/checkpoints, and walks the DAG
// wave-by-wave in either autonomous or guided (phase-gated) mode.
type EpicFlow struct {
	logger            *slog.Logger
	flowName          string
	config            EpicConfig
	milestoneRenderer *MilestonePromptRenderer
	initErr           error
}

var _ StatefulFlow = (*EpicFlow)(nil)

func NewEpicFlow(logger *slog.Logger, config EpicConfig) *EpicFlow {
	if config.SubFlow == nil {
		config.SubFlow = NewFanOutFlow(logger, FanOutConfig{
			RetryPrompt:  config.RetryPrompt,
			RefinePrompt: "Synthesize the strongest verified implementation from the candidate branches.",
		})
	}
	flowName := "EpicFlow"
	var renderer *MilestonePromptRenderer
	var initErr error
	if config.Guided {
		flowName = "GuidedEpicFlow"
		if strings.TrimSpace(config.PlannerPrompt) == "" {
			initErr = fmt.Errorf("guided_epic planner_prompt configuration is empty")
		} else {
			r, err := NewMilestonePromptRenderer(config.MilestonePrompt)
			if err != nil {
				initErr = fmt.Errorf("guided_epic milestone_prompt configuration error: %w", err)
			} else {
				renderer = r
			}
		}
	} else if strings.TrimSpace(config.MilestonePrompt) != "" {
		r, err := NewMilestonePromptRenderer(config.MilestonePrompt)
		if err != nil {
			if logger != nil {
				logger.Warn("ignoring malformed optional milestone_prompt on non-guided EpicFlow", "error", err)
			}
		} else {
			renderer = r
		}
	}

	return &EpicFlow{
		logger:            logger,
		flowName:          flowName,
		config:            config,
		milestoneRenderer: renderer,
		initErr:           initErr,
	}
}

// NewGuidedEpicFlow constructs an EpicFlow operating in Guided (timeline-paced) mode.
func NewGuidedEpicFlow(logger *slog.Logger, cfg GuidedEpicConfig) *EpicFlow {
	enableWaveReview := cfg.EnableWaveReview || cfg.Version >= 2
	return NewEpicFlow(logger, EpicConfig{
		Name:             cfg.Name,
		Guided:           true,
		MaxSteps:         cfg.MaxSteps,
		PlannerPrompt:    cfg.PlannerPrompt,
		RetryPrompt:      cfg.RetryPrompt,
		MilestonePrompt:  cfg.MilestonePrompt,
		EnableWaveReview: enableWaveReview,
		SubFlow:          cfg.SubFlow,
	})
}

func (f *EpicFlow) Name() string {
	if f.flowName != "" {
		return f.flowName
	}
	return "EpicFlow"
}

func (f *EpicFlow) MaxSteps() int {
	if f.config.MaxSteps > 0 {
		return f.config.MaxSteps
	}
	if f.config.Guided {
		return 80
	}
	return 60
}

func (f *EpicFlow) ApplyDirective(state *FlowState, directive FlowDirective) {
	applyEpicDirective(state, directive)
	// Clear RecoveryDecision once a non-replan post-recovery directive has been scheduled
	if state.RecoveryDecision != nil &&
		!strings.HasPrefix(directive.StepID, "replan_recovery_") &&
		directive.Action != ActionResolve {
		state.RecoveryDecision = nil
	}
}

func (f *EpicFlow) ReduceOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome) {
	foldEpicWaveOutcome(state, directive, outcome)
}

func (f *EpicFlow) basePlannerPrompt() (string, error) {
	base := strings.TrimSpace(f.config.PlannerPrompt)
	if base == "" {
		if f.config.Guided {
			return "", fmt.Errorf("guided_epic planner_prompt configuration is empty")
		}
		return defaultEpicPlannerPrompt, nil
	}
	return base, nil
}

func (f *EpicFlow) plannerPrompt(state FlowState, parseErr error) (string, error) {
	base, err := f.basePlannerPrompt()
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(base)

	if strings.TrimSpace(state.Prompt) != "" {
		fmt.Fprintf(&sb, "\n\nRequest / Goal:\n%s", strings.TrimSpace(state.Prompt))
	}
	if len(state.InitialTasks) > 0 && strings.TrimSpace(state.InitialTasks[0].ContextDigest) != "" {
		fmt.Fprintf(&sb, "\n\nArchitectural Invariants:\n%s", strings.TrimSpace(state.InitialTasks[0].ContextDigest))
	}
	if parseErr != nil {
		fmt.Fprintf(&sb, "\n\n[PREVIOUS PLAN INVALID]: %v\nFix the JSON structure or dependency graph and output ONLY valid JSON.", parseErr)
	}
	return sb.String(), nil
}

func (f *EpicFlow) replanPrompt(state FlowState, guidance string, isSteer bool) (string, error) {
	base, err := f.basePlannerPrompt()
	if err != nil {
		return "", err
	}

	planBytes, err := json.MarshalIndent(state.EpicPlan, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshaling current epic plan for replan: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(base)
	if isSteer {
		fmt.Fprintf(&sb, "\n\n[GUIDED EPIC STEERING RE-PLAN]:\nThe following work packages include phases ALREADY completed and staged into the epic branch (which MUST be preserved unchanged in `packages`):\n%s\n", string(planBytes))
		if strings.TrimSpace(guidance) != "" {
			fmt.Fprintf(&sb, "\nUser Steering Instructions:\n%s\n", strings.TrimSpace(guidance))
		}
		sb.WriteString("\nUpdate or expand ONLY the unmerged pending/failed work packages to incorporate the user's steering instructions, and output ONLY valid JSON.")
	} else {
		fmt.Fprintf(&sb, "\n\n[RE-PLAN UNMERGED TAIL]:\nThe following work packages have ALREADY been completed and staged into the epic branch and MUST be preserved unchanged in `packages`:\n%s\n", string(planBytes))
		if strings.TrimSpace(guidance) != "" {
			fmt.Fprintf(&sb, "\nUser Recovery Guidance:\n%s\n", strings.TrimSpace(guidance))
		}
		sb.WriteString("\nRegenerate ONLY the failed, blocked, or remaining pending work packages to complete the epic.")
	}
	return sb.String(), nil
}

func buildPhaseGatePrompt(phaseIndex int, nextBatch []WorkPackage) string {
	if len(nextBatch) == 0 {
		return fmt.Sprintf("Phase %d complete.", phaseIndex)
	}
	titles := make([]string, 0, len(nextBatch))
	for _, wp := range nextBatch {
		if strings.TrimSpace(wp.Title) != "" {
			titles = append(titles, fmt.Sprintf("%s (%s)", wp.ID, wp.Title))
		} else {
			titles = append(titles, wp.ID)
		}
	}
	return fmt.Sprintf("Phase %d staged and verified. Next up: %s.", phaseIndex, strings.Join(titles, ", "))
}

func buildBriefPhaseReceiptPrompt(data MilestonePromptData) string {
	ids := make([]string, 0, len(data.CompletedPackages))
	for _, wp := range data.CompletedPackages {
		ids = append(ids, wp.ID)
	}
	pkgSummary := strings.Join(ids, ", ")
	if pkgSummary == "" {
		pkgSummary = "completed packages"
	}
	if len(data.ChangedFiles) > 0 {
		return fmt.Sprintf("Phase %d receipt (%d/%d packages): staged %s (%d file(s) touched).",
			data.PhaseIndex, data.CompletedCount, data.TotalCount, pkgSummary, len(data.ChangedFiles))
	}
	return fmt.Sprintf("Phase %d receipt (%d/%d packages): staged %s.",
		data.PhaseIndex, data.CompletedCount, data.TotalCount, pkgSummary)
}

func countCompletedPackages(plan *EpicGraphPlan) int {
	if plan == nil {
		return 0
	}
	count := 0
	for _, wp := range plan.Packages {
		if wp.Status == WorkPackageCompleted {
			count++
		}
	}
	return count
}

func (f *EpicFlow) usesWaveReview() bool {
	return (f.config.Guided && f.config.EnableWaveReview) ||
		(!f.config.Guided && strings.TrimSpace(f.config.WaveReviewPrompt) != "")
}

func (f *EpicFlow) Next(state FlowState) FlowDirective {
	if f.initErr != nil {
		return FlowDirective{
			Action: ActionError,
			Error:  f.initErr,
		}
	}

	plan := state.EpicPlan
	planNodeID := state.PlanNodeID

	// 1. Compile initial EpicGraphPlan via the planner role on the epic-<uuid> subgraph
	if plan == nil {
		if state.LastStep != nil && (state.LastStep.StepID == "plan" || state.LastStep.StepID == "plan_retry") {
			parsedPlan, err := ParseEpicPlanJSON(state.LastStep.Text)
			if err != nil {
				if state.PlanParseAttempts >= 2 {
					return FlowDirective{
						Action: ActionError,
						Error:  fmt.Errorf("epic planner failed to produce a valid DAG: %w", err),
					}
				}
				retryPrompt, promptErr := f.plannerPrompt(state, err)
				if promptErr != nil {
					return FlowDirective{Action: ActionError, Error: promptErr}
				}
				return FlowDirective{
					StepID: "plan_retry",
					Action: ActionRunLLM,
					Cognition: &CognitionSpec{
						Role:                 "planner",
						Prompt:               retryPrompt,
						TargetFiles:          collectInitialScopeFiles(state.InitialTasks),
						TargetSubGraph:       "flow",
						IncludeParentContext: true,
					},
				}
			}
			plan = parsedPlan
			planNodeID = state.LastStep.NodeID
		} else {
			initialPrompt, promptErr := f.plannerPrompt(state, nil)
			if promptErr != nil {
				return FlowDirective{Action: ActionError, Error: promptErr}
			}
			return FlowDirective{
				StepID: "plan",
				Action: ActionRunLLM,
				Cognition: &CognitionSpec{
					Role:                 "planner",
					Prompt:               initialPrompt,
					TargetFiles:          collectInitialScopeFiles(state.InitialTasks),
					TargetSubGraph:       "flow",
					IncludeParentContext: true,
				},
			}
		}
	}

	// 2. Blueprint Tuning Gate
	if state.PlanApproved == nil {
		return FlowDirective{
			StepID: "approve_plan",
			Action: ActionGate,
			Plan:   plan.Clone(),
			Gate: &GateSpec{
				Kind:   GateKindPlanReview,
				Prompt: plan.SummaryMarkdown(),
				Plan:   plan.Clone(),
			},
		}
	}
	if !*state.PlanApproved {
		reason := strings.TrimSpace(state.ApprovalReason)
		if reason == "" {
			reason = "Rejected by user"
		}
		prefix := "Epic cancelled: "
		if f.config.Guided {
			prefix = "Guided Epic cancelled: "
		}
		return FlowDirective{
			Action:  ActionFinish,
			Summary: prefix + reason,
		}
	}

	// 3a. When wave_reviewer is NOT active, evaluate any user-pinned WorkPackage.RequireGate BEFORE merging the wave!
	if !f.usesWaveReview() && state.PendingGatePackageID != "" {
		if wp, ok := plan.FindPackage(state.PendingGatePackageID); ok {
			return FlowDirective{
				StepID: "node_gate_" + wp.ID,
				Action: ActionGate,
				Plan:   plan.Clone(),
				Gate: &GateSpec{
					Kind:         GateKindApproval,
					Prompt:       fmt.Sprintf("Checkpoint for work package `%s` (%s) passed verification. Approve before staging into the epic branch?", wp.ID, wp.Title),
					CandidateRef: wp.CandidateID,
					ParentNodeID: wp.LeafNodeID,
				},
			}
		}
	}

	// 3b. 2-Step Wave Review (when enabled) or direct staging resolution
	if len(state.PendingWaveReviewIDs) > 0 {
		if f.config.Guided && f.config.EnableWaveReview {
			nextPreview := plan.NextReadyBatch()
			promptData := BuildMilestonePromptData(
				plan,
				state.LastCompletedWaveIDs,
				state.AgentRecords,
				state.WaveIndex+1,
				nextPreview,
			)
			renderedPrompt, renderErr := f.milestoneRenderer.Render(promptData)
			if renderErr != nil {
				return FlowDirective{Action: ActionError, Error: renderErr}
			}
			fanInMode := plan.EffectiveFanInMode(state.WaveIndex, state.LastCompletedWaveIDs)
			return FlowDirective{
				StepID: fmt.Sprintf("review_wave_%d", state.WaveIndex),
				Action: ActionReviewWave,
				Plan:   plan.Clone(),
				WaveReview: &WaveReviewSpec{
					WaveIndex:              state.WaveIndex + 1,
					CompletedPackageIDs:    append([]string(nil), state.LastCompletedWaveIDs...),
					CandidateIDs:           append([]string(nil), state.PendingWaveReviewIDs...),
					NextPackages:           nextPreview,
					Prompt:                 renderedPrompt,
					StreamMilestoneSummary: fanInMode != FanInGraphOnly,
				},
			}
		}
		if !f.config.Guided && strings.TrimSpace(f.config.WaveReviewPrompt) != "" {
			return FlowDirective{
				StepID: fmt.Sprintf("review_wave_%d", state.WaveIndex),
				Action: ActionReviewWave,
				Plan:   plan.Clone(),
				WaveReview: &WaveReviewSpec{
					WaveIndex:              state.WaveIndex + 1,
					CompletedPackageIDs:    append([]string(nil), state.LastCompletedWaveIDs...),
					CandidateIDs:           append([]string(nil), state.PendingWaveReviewIDs...),
					NextPackages:           plan.NextReadyBatch(),
					Prompt:                 f.config.WaveReviewPrompt,
					StreamMilestoneSummary: false,
				},
			}
		}

		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveReviewIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified epic wave %d", state.WaveIndex+1),
			},
		}
	}

	// 3c. Pre-merge human gate when wave_reviewer or WorkPackage.RequireGate requested sign-off
	if state.PendingWaveGate {
		label := "Wave"
		if f.config.Guided {
			label = "Phase"
		}
		gatePrompt := fmt.Sprintf("%s %d passed verification and wave review. Approve before staging into the epic branch?", label, state.WaveIndex+1)
		if strings.TrimSpace(state.PendingWaveSummary) != "" {
			gatePrompt = fmt.Sprintf("%s\n\nApprove %s %d before staging into the epic branch?", state.PendingWaveSummary, label, state.WaveIndex+1)
		}
		return FlowDirective{
			StepID: fmt.Sprintf("wave_gate_%d", state.WaveIndex),
			Action: ActionGate,
			Plan:   plan.Clone(),
			Gate: &GateSpec{
				Kind:   GateKindApproval,
				Prompt: gatePrompt,
			},
		}
	}

	// 3d. Stage assembled/approved wave branch before unlocking dependents
	if len(state.PendingWaveAcceptIDs) > 0 {
		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveAcceptIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified epic wave %d", state.WaveIndex+1),
			},
		}
	}

	// 4. Apply user recovery decision if a wave failed verification
	if state.RecoveryDecision != nil {
		dec := *state.RecoveryDecision
		targets := dec.TargetPackageIDs
		if len(targets) == 0 {
			for _, fp := range plan.FailedPackages() {
				targets = append(targets, fp.ID)
			}
		}

		switch dec.Action {
		case RecoveryRetry:
			for _, id := range targets {
				if wp, ok := plan.FindPackage(id); ok && wp.Status == WorkPackageFailed {
					wp.Status = WorkPackagePending
					wp.FailureTrace = ""
					if strings.TrimSpace(dec.Guidance) != "" {
						wp.RecoveryGuidance = strings.TrimSpace(dec.Guidance)
					}
					if dec.AgentCount > 0 {
						wp.AgentCount = dec.AgentCount
					}
				}
			}
			plan.ClearBlocks()

		case RecoveryForceAccept:
			var forceIDs []string
			var forcedPkgIDs []string
			for _, id := range targets {
				if wp, ok := plan.FindPackage(id); ok && wp.Status == WorkPackageFailed {
					wp.Status = WorkPackageCompleted
					wp.FailureTrace = ""
					forcedPkgIDs = append(forcedPkgIDs, wp.ID)
					if wp.CandidateID != "" {
						forceIDs = append(forceIDs, wp.CandidateID)
					}
				}
			}
			plan.ClearBlocks()
			if len(forceIDs) > 0 {
				return FlowDirective{
					StepID: fmt.Sprintf("force_accept_wave_%d", state.WaveIndex),
					Action: ActionResolve,
					Plan:   plan.Clone(),
					Resolution: &ResolutionSpec{
						CandidateIDs: forceIDs,
						PackageIDs:   forcedPkgIDs,
						Accept:       true,
						Reason:       "Force-accepted by user during epic node recovery",
					},
				}
			}

		case RecoverySkip:
			var rejectIDs []string
			for _, id := range targets {
				if wp, ok := plan.FindPackage(id); ok && wp.Status == WorkPackageFailed {
					wp.Status = WorkPackageSkipped
					if wp.CandidateID != "" {
						rejectIDs = append(rejectIDs, wp.CandidateID)
					}
				}
			}
			plan.PropagateBlocks()
			for i := range plan.Packages {
				if plan.Packages[i].Status == WorkPackageBlocked {
					plan.Packages[i].Status = WorkPackageSkipped
				}
			}
			if len(rejectIDs) > 0 {
				return FlowDirective{
					StepID: fmt.Sprintf("skip_wave_%d", state.WaveIndex),
					Action: ActionResolve,
					Plan:   plan.Clone(),
					Resolution: &ResolutionSpec{
						CandidateIDs: rejectIDs,
						Accept:       false,
						Reason:       "Skipped by user during epic node recovery",
					},
				}
			}

		case RecoveryReplan:
			replanRecoveryID := fmt.Sprintf("replan_recovery_%d_%d", state.WaveIndex, len(state.StepHistory))
			if state.LastStep != nil && strings.HasPrefix(state.LastStep.StepID, "replan_recovery_") {
				revised, err := ParseEpicPlanJSON(state.LastStep.Text)
				if err != nil {
					return FlowDirective{
						Action: ActionError,
						Error:  fmt.Errorf("recovery re-plan produced invalid epic DAG: %w", err),
					}
				}
				if err := plan.MergeReplan(revised); err != nil {
					return FlowDirective{
						Action: ActionError,
						Error:  fmt.Errorf("merging recovery epic plan: %w", err),
					}
				}
			} else {
				replanPrompt, promptErr := f.replanPrompt(state, dec.Guidance, false)
				if promptErr != nil {
					return FlowDirective{Action: ActionError, Error: promptErr}
				}
				return FlowDirective{
					StepID: replanRecoveryID,
					Action: ActionRunLLM,
					Plan:   plan.Clone(),
					Cognition: &CognitionSpec{
						Role:                 "planner",
						Prompt:               replanPrompt,
						TargetSubGraph:       "flow",
						IncludeParentContext: true,
					},
				}
			}
		}
	}

	// 5. Guided mode: resolve phase failures immediately, then post main-timeline milestone & timed phase gate
	if f.config.Guided {
		if plan.HasActionableFailures() {
			return FlowDirective{
				StepID: fmt.Sprintf("recover_wave_%d", state.WaveIndex),
				Action: ActionGate,
				Plan:   plan.Clone(),
				Gate: &GateSpec{
					Kind:           GateKindNodeRecovery,
					Prompt:         "One or more work packages in this phase failed verification. Choose a recovery action.",
					FailedPackages: plan.FailedPackages(),
				},
			}
		}

		replanWaveStepID := fmt.Sprintf("replan_wave_%d", state.WaveIndex)
		if state.LastStep != nil && state.LastStep.StepID == replanWaveStepID {
			revised, err := ParseEpicPlanJSON(state.LastStep.Text)
			if err != nil {
				return FlowDirective{
					Action: ActionError,
					Error:  fmt.Errorf("steered re-plan produced invalid epic DAG: %w", err),
				}
			}
			if err := plan.MergeReplan(revised); err != nil {
				return FlowDirective{
					Action: ActionError,
					Error:  fmt.Errorf("merging steered epic plan: %w", err),
				}
			}
		}

		if state.WaveIndex > 0 && len(state.LastCompletedWaveIDs) > 0 {
			milestoneStepID := fmt.Sprintf("milestone_wave_%d", state.WaveIndex)
			reviewPrevWaveStepID := fmt.Sprintf("review_wave_%d", state.WaveIndex-1)
			nextPreview := plan.NextReadyBatch()
			fanInMode := plan.EffectiveFanInMode(state.WaveIndex-1, state.LastCompletedWaveIDs)

			if (!f.config.EnableWaveReview || !state.CompletedSteps[reviewPrevWaveStepID]) && fanInMode != FanInGraphOnly {
				if !state.CompletedSteps[milestoneStepID] {
					promptData := BuildMilestonePromptData(
						plan,
						state.LastCompletedWaveIDs,
						state.AgentRecords,
						state.WaveIndex,
						nextPreview,
					)

					if fanInMode == FanInBriefReceipt {
						return FlowDirective{
							StepID: milestoneStepID,
							Action: ActionRunLLM,
							Plan:   plan.Clone(),
							Cognition: &CognitionSpec{
								Role:               "milestone_receipt",
								Prompt:             buildBriefPhaseReceiptPrompt(promptData),
								TargetSubGraph:     "parent",
								ParentNodeID:       state.LastMilestoneNodeID,
								AnticipateResponse: false,
								AllowTools:         false,
							},
						}
					}

					renderedMilestone, renderErr := f.milestoneRenderer.Render(promptData)
					if renderErr != nil {
						return FlowDirective{Action: ActionError, Error: renderErr}
					}
					return FlowDirective{
						StepID: milestoneStepID,
						Action: ActionRunLLM,
						Plan:   plan.Clone(),
						Cognition: &CognitionSpec{
							Role:               "milestone_summary",
							Prompt:             renderedMilestone,
							ContextDigest:      plan.WorkerContextDigest(),
							TargetSubGraph:     "parent",
							ParentNodeID:       state.LastMilestoneNodeID,
							AnticipateResponse: true,
							AllowTools:         false,
						},
					}
				}
			}

			if !plan.AllTerminal() {
				phaseGateStepID := fmt.Sprintf("phase_gate_%d", state.WaveIndex)
				if !state.CompletedSteps[phaseGateStepID] {
					nextIDs := make([]string, 0, len(nextPreview))
					for _, wp := range nextPreview {
						nextIDs = append(nextIDs, wp.ID)
					}
					return FlowDirective{
						StepID: phaseGateStepID,
						Action: ActionGate,
						Plan:   plan.Clone(),
						Gate: &GateSpec{
							Kind:   GateKindPhaseContinue,
							Prompt: buildPhaseGatePrompt(state.WaveIndex, nextPreview),
							Phase: &PhaseGateRequest{
								PhaseIndex:          state.WaveIndex,
								TotalPackages:       len(plan.Packages),
								CompletedPackages:   countCompletedPackages(plan),
								CompletedPackageIDs: append([]string(nil), state.LastCompletedWaveIDs...),
								NextPackageIDs:      nextIDs,
								Prompt:              buildPhaseGatePrompt(state.WaveIndex, nextPreview),
								SummaryNodeID:       state.LastMilestoneNodeID,
							},
						},
					}
				}

				if state.PhaseDecision != nil {
					switch state.PhaseDecision.Action {
					case PhaseGateStop:
						summary := fmt.Sprintf("Guided Epic stopped after phase %d (%d/%d package(s) merged).",
							state.WaveIndex, countCompletedPackages(plan), len(plan.Packages))
						return FlowDirective{
							Action:  ActionFinish,
							Plan:    plan.Clone(),
							Summary: summary,
						}

					case PhaseGateSteer:
						if !state.CompletedSteps[replanWaveStepID] {
							replanPrompt, promptErr := f.replanPrompt(state, state.PhaseDecision.Guidance, true)
							if promptErr != nil {
								return FlowDirective{Action: ActionError, Error: promptErr}
							}
							return FlowDirective{
								StepID: replanWaveStepID,
								Action: ActionRunLLM,
								Plan:   plan.Clone(),
								Cognition: &CognitionSpec{
									Role:                 "planner",
									Prompt:               replanPrompt,
									TargetSubGraph:       "flow",
									IncludeParentContext: true,
								},
							}
						}
					}
				}
			}
		}
	}

	// 6. Schedule the next disjoint ready wave from the planned DAG
	batch := plan.NextReadyBatch()
	if len(batch) > 0 {
		planDigest := plan.WorkerContextDigest()

		if len(batch) == 1 && batch[0].AgentCount > 1 {
			wp := batch[0]
			parentNodes := resolvePredecessorNodeIDs(plan, wp.DependsOn, planNodeID)
			subTasks := make([]SubAgentTask, wp.AgentCount)
			for i := 0; i < wp.AgentCount; i++ {
				subTasks[i] = SubAgentTask{
					AgentID:       fmt.Sprintf("%s-approach-%d", wp.ID, i+1),
					ThinkState:    wp.ThinkState,
					ContextDigest: planDigest,
					Instruction:   fmt.Sprintf("[Approach %d of %d for %s]\n%s", i+1, wp.AgentCount, wp.Title, wp.EffectiveInstruction()),
					TargetFiles:   wp.TargetFiles,
					RetryPrompt:   f.config.RetryPrompt,
					ParentNodeIDs: parentNodes,
				}
			}

			return FlowDirective{
				StepID:           fmt.Sprintf("wave_%d_%s", state.WaveIndex, wp.ID),
				Action:           ActionSubFlow,
				Summary:          fmt.Sprintf("Competitive exploration (%d agents): %s", wp.AgentCount, wp.Title),
				Plan:             plan.Clone(),
				TargetPackageIDs: []string{wp.ID},
				SubFlow:          f.config.SubFlow,
				SubFlowState: &FlowState{
					Prompt:       wp.EffectiveInstruction(),
					InitialTasks: subTasks,
					UserStrategy: StrategyRefine,
					AutoAccept:   !wp.RequireGate,
				},
			}
		}

		tasks := make([]SubAgentTask, 0, len(batch))
		activeIDs := make([]string, 0, len(batch))
		for _, wp := range batch {
			activeIDs = append(activeIDs, wp.ID)
			tasks = append(tasks, SubAgentTask{
				AgentID:       wp.ID,
				ThinkState:    wp.ThinkState,
				ContextDigest: planDigest,
				Instruction:   wp.EffectiveInstruction(),
				TargetFiles:   wp.TargetFiles,
				RetryPrompt:   f.config.RetryPrompt,
				ParentNodeIDs: resolvePredecessorNodeIDs(plan, wp.DependsOn, planNodeID),
			})
		}

		return FlowDirective{
			StepID:           fmt.Sprintf("wave_%d", state.WaveIndex),
			Action:           ActionSpawnAgents,
			Plan:             plan.Clone(),
			TargetPackageIDs: activeIDs,
			Tasks:            tasks,
		}
	}

	// 7. Autonomous mode: once unblocked work drains, surface any actionable node failures
	if plan.HasActionableFailures() {
		return FlowDirective{
			StepID: fmt.Sprintf("recover_wave_%d", state.WaveIndex),
			Action: ActionGate,
			Plan:   plan.Clone(),
			Gate: &GateSpec{
				Kind:           GateKindNodeRecovery,
				Prompt:         "One or more epic work packages failed verification. Choose a recovery action.",
				FailedPackages: plan.FailedPackages(),
			},
		}
	}

	// 8. Standalone sign-off when run directly without SubFlowStep's terminal resolution
	if !f.config.Guided && !state.DeferFinalSignOff && !state.FinalSignOffDone {
		return FlowDirective{
			StepID: "final_epic_review",
			Action: ActionGate,
			Plan:   plan.Clone(),
			Gate: &GateSpec{
				Kind:   GateKindApproval,
				Prompt: plan.CompletionSummary() + " Approve final epic result?",
			},
		}
	}

	return FlowDirective{
		Action:  ActionFinish,
		Plan:    plan.Clone(),
		Summary: plan.CompletionSummary(),
	}
}

func collectInitialScopeFiles(tasks []SubAgentTask) []string {
	var files []string
	seen := make(map[string]bool)
	for _, t := range tasks {
		for _, f := range t.TargetFiles {
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	return files
}

func resolvePredecessorNodeIDs(plan *EpicGraphPlan, dependsOn []string, planNodeID uuid.UUID) []uuid.UUID {
	var ids []uuid.UUID
	for _, depID := range dependsOn {
		if dep, ok := plan.FindPackage(depID); ok && dep.LeafNodeID != uuid.Nil() {
			ids = append(ids, dep.LeafNodeID)
		}
	}
	if len(ids) == 0 && planNodeID != uuid.Nil() {
		return []uuid.UUID{planNodeID}
	}
	return ids
}
