package flows

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"text/template"
)

// GuidedEpicConfig configures the timeline-paced GuidedEpicFlow orchestrator from YAML.
type GuidedEpicConfig struct {
	Version          int    `yaml:"version"`
	Type             string `yaml:"type"`
	Driver           string `yaml:"driver,omitempty"`
	Name             string `yaml:"name"`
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

// GuidedEpicFlow reuses EpicGraphPlan for dependency-ordered wave scheduling while returning
// to the main conversation timeline after every verified phase according to the wave's FanInMode
// (timeline_review, brief_receipt, or graph_only) and pausing at a timed continuation gate.
type GuidedEpicFlow struct {
	logger            *slog.Logger
	config            GuidedEpicConfig
	milestoneRenderer *MilestonePromptRenderer
	milestoneInitErr  error
}

func NewGuidedEpicFlow(logger *slog.Logger, config GuidedEpicConfig) *GuidedEpicFlow {
	if config.SubFlow == nil {
		config.SubFlow = NewFanOutFlow(logger, FanOutConfig{
			RetryPrompt:  config.RetryPrompt,
			RefinePrompt: "Synthesize the strongest verified implementation from the candidate branches.",
		})
	}
	if config.Version >= 2 {
		config.EnableWaveReview = true
	}
	renderer, initErr := NewMilestonePromptRenderer(config.MilestonePrompt)
	return &GuidedEpicFlow{
		logger:            logger,
		config:            config,
		milestoneRenderer: renderer,
		milestoneInitErr:  initErr,
	}
}

func (f *GuidedEpicFlow) Name() string {
	return "GuidedEpicFlow"
}

func (f *GuidedEpicFlow) MaxSteps() int {
	if f.config.MaxSteps <= 0 {
		return 80
	}
	return f.config.MaxSteps
}

func (f *GuidedEpicFlow) plannerPrompt(state FlowState, parseErr error) (string, error) {
	base := strings.TrimSpace(f.config.PlannerPrompt)
	if base == "" {
		return "", fmt.Errorf("guided_epic planner_prompt configuration is empty")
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

func (f *GuidedEpicFlow) replanPrompt(state FlowState, guidance string) (string, error) {
	base := strings.TrimSpace(f.config.PlannerPrompt)
	if base == "" {
		return "", fmt.Errorf("guided_epic planner_prompt configuration is empty")
	}

	planBytes, err := json.MarshalIndent(state.EpicPlan, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshaling current epic plan for replan: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(base)
	fmt.Fprintf(&sb, "\n\n[GUIDED EPIC STEERING RE-PLAN]:\nThe following work packages include phases ALREADY completed and staged into the epic branch (which MUST be preserved unchanged in `packages`):\n%s\n", string(planBytes))
	if strings.TrimSpace(guidance) != "" {
		fmt.Fprintf(&sb, "\nUser Steering Instructions:\n%s\n", strings.TrimSpace(guidance))
	}
	sb.WriteString("\nUpdate or expand ONLY the unmerged pending/failed work packages to incorporate the user's steering instructions, and output ONLY valid JSON.")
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

func (f *GuidedEpicFlow) Next(state FlowState) FlowDirective {
	if f.milestoneInitErr != nil {
		return FlowDirective{
			Action: ActionError,
			Error:  fmt.Errorf("guided_epic milestone_prompt configuration error: %w", f.milestoneInitErr),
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
						Error:  fmt.Errorf("guided epic planner failed to produce a valid DAG: %w", err),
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

	// 2. Blueprint Gate: review/tune planned phases before wave 1 begins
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
		return FlowDirective{
			Action:  ActionFinish,
			Summary: "Guided Epic cancelled: " + reason,
		}
	}

	// 3a. 2-Step Wave Review (when EnableWaveReview is active)
	if len(state.PendingWaveReviewIDs) > 0 {
		if f.config.EnableWaveReview {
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

		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveReviewIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified guided epic phase %d", state.WaveIndex+1),
			},
		}
	}

	// 3b. Pre-merge human gate if wave_reviewer or WorkPackage.RequireGate requested approval
	if state.PendingWaveGate {
		gatePrompt := fmt.Sprintf("Phase %d passed verification and wave review. Approve before staging into the epic branch?", state.WaveIndex+1)
		if strings.TrimSpace(state.PendingWaveSummary) != "" {
			gatePrompt = fmt.Sprintf("%s\n\nApprove Phase %d before staging into the epic branch?", state.PendingWaveSummary, state.WaveIndex+1)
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

	// 3c. Stage newly verified wave candidates into the active epic branch
	if len(state.PendingWaveAcceptIDs) > 0 {
		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveAcceptIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified guided epic phase %d", state.WaveIndex+1),
			},
		}
	}

	// 4. Resolve any failed work packages in the wave before reporting milestone completion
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
				state.LastCompletedWaveIDs = forcedPkgIDs
				return FlowDirective{
					StepID: fmt.Sprintf("force_accept_wave_%d", state.WaveIndex),
					Action: ActionResolve,
					Plan:   plan.Clone(),
					Resolution: &ResolutionSpec{
						CandidateIDs: forceIDs,
						Accept:       true,
						Reason:       "Force-accepted by user during guided epic recovery",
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
						Reason:       "Skipped by user during guided epic recovery",
					},
				}
			}

		case RecoveryReplan:
			replanRecoveryID := fmt.Sprintf("replan_recovery_%d", state.WaveIndex)
			if state.LastStep != nil && state.LastStep.StepID == replanRecoveryID {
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
				replanPrompt, promptErr := f.replanPrompt(state, dec.Guidance)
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

	// 5. Apply revised DAG if a phase-gate Steer replan just finished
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

	// 6. Post-Wave Main-Timeline Output (Honoring FanInMode) & Timed Continuation Gate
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

		// Pause at the timed Phase Gate whenever unexecuted phases remain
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
						replanPrompt, promptErr := f.replanPrompt(state, state.PhaseDecision.Guidance)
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

	// 7. Schedule the next disjoint ready wave from the planned DAG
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

	return FlowDirective{
		Action:  ActionFinish,
		Plan:    plan.Clone(),
		Summary: plan.CompletionSummary(),
	}
}
