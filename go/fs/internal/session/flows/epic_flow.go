package flows

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"uuid"
)

const defaultEpicPlannerPrompt = `Decompose this feature or refactoring request into a deterministic, dependency-ordered DAG of work packages.
Respond with ONLY a valid JSON object matching this exact schema (no markdown fences):
{
  "goal": "Concise overarching goal",
  "invariants": "Architectural contracts and rules all waves must preserve",
  "packages": [
    {
      "id": "wp-1",
      "title": "Short work package title",
      "instruction": "Self-contained implementation instructions including unit tests",
      "depends_on": [],
      "target_files": ["src/interfaces.go"],
      "agent_count": 1,
      "require_gate": false,
      "risk_reason": ""
    }
  ]
}

Rules:
- Put shared interfaces, core types, and schemas in early packages with empty depends_on.
- Keep concurrent work packages in the same wave disjoint across target_files.
- Use agent_count: 1 for straightforward tasks, and agent_count: 2 or 3 only for high-risk algorithmic or architectural seams.`

// EpicConfig configures the wave-scheduled EpicFlow orchestrator.
type EpicConfig struct {
	MaxSteps         int    `yaml:"max_steps"`
	PlannerPrompt    string `yaml:"planner_prompt"`
	RetryPrompt      string `yaml:"retry_prompt"`
	WaveReviewPrompt string `yaml:"wave_review_prompt"`
	SubFlow          Flow   `yaml:"-"` // Optional sub-flow for AgentCount > 1 packages (defaults to FanOutFlow)
}

// EpicFlow compiles a multi-wave dependency DAG via the planner role, pauses at a Blueprint Gate
// where the user can auto-run or tune per-node agent counts and checkpoints, and walks the DAG
// wave-by-wave—running optional 2-step wave_reviewer adjudication before merging each wave.
type EpicFlow struct {
	logger *slog.Logger
	config EpicConfig
}

func NewEpicFlow(logger *slog.Logger, config EpicConfig) *EpicFlow {
	if config.SubFlow == nil {
		config.SubFlow = NewFanOutFlow(logger, FanOutConfig{
			RetryPrompt:  config.RetryPrompt,
			RefinePrompt: "Synthesize the strongest verified implementation from the candidate branches.",
		})
	}
	return &EpicFlow{
		logger: logger,
		config: config,
	}
}

func (f *EpicFlow) Name() string {
	return "EpicFlow"
}

func (f *EpicFlow) MaxSteps() int {
	if f.config.MaxSteps <= 0 {
		return 60
	}
	return f.config.MaxSteps
}

func (f *EpicFlow) plannerPrompt(state FlowState, parseErr error) string {
	base := strings.TrimSpace(f.config.PlannerPrompt)
	if base == "" {
		base = defaultEpicPlannerPrompt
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
	return sb.String()
}

func (f *EpicFlow) replanPrompt(state FlowState, guidance string) string {
	base := strings.TrimSpace(f.config.PlannerPrompt)
	if base == "" {
		base = defaultEpicPlannerPrompt
	}

	planBytes, _ := json.MarshalIndent(state.EpicPlan, "", "  ")
	var sb strings.Builder
	sb.WriteString(base)
	fmt.Fprintf(&sb, "\n\n[RE-PLAN UNMERGED TAIL]:\nThe following work packages have ALREADY been completed and merged into the codebase and MUST be preserved unchanged in `packages`:\n%s\n", string(planBytes))
	if strings.TrimSpace(guidance) != "" {
		fmt.Fprintf(&sb, "\nUser Recovery Guidance:\n%s\n", strings.TrimSpace(guidance))
	}
	sb.WriteString("\nRegenerate ONLY the failed, blocked, or remaining pending work packages to complete the epic.")
	return sb.String()
}

func (f *EpicFlow) Next(state FlowState) FlowDirective {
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
				return FlowDirective{
					StepID: "plan_retry",
					Action: ActionRunLLM,
					Cognition: &CognitionSpec{
						Role:                 "planner",
						Prompt:               f.plannerPrompt(state, err),
						TargetFiles:          collectInitialScopeFiles(state.InitialTasks),
						TargetSubGraph:       "flow",
						IncludeParentContext: true,
					},
				}
			}
			plan = parsedPlan
			planNodeID = state.LastStep.NodeID
		} else {
			return FlowDirective{
				StepID: "plan",
				Action: ActionRunLLM,
				Cognition: &CognitionSpec{
					Role:                 "planner",
					Prompt:               f.plannerPrompt(state, nil),
					TargetFiles:          collectInitialScopeFiles(state.InitialTasks),
					TargetSubGraph:       "flow",
					IncludeParentContext: true,
				},
			}
		}
	}

	// 2. Blueprint Tuning Gate: approve as-is (auto-execute) or tune agent counts / pinned gates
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
			Summary: "Epic cancelled: " + reason,
		}
	}

	// 3a. 2-Step Wave Review (when wave_review_prompt is configured in YAML):
	// mechanically merge + build/test wave candidates, then let wave_reviewer audit via adjudicate_wave.
	if len(state.PendingWaveReviewIDs) > 0 {
		if strings.TrimSpace(f.config.WaveReviewPrompt) != "" {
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
		// Fallback when WaveReviewPrompt is omitted (e.g. minimal unit test config): accept directly
		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveReviewIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified epic wave %d", state.WaveIndex),
			},
		}
	}

	// 3b. Pre-merge human gate when wave_reviewer or WorkPackage.RequireGate requested sign-off BEFORE landing
	if state.PendingWaveGate {
		gatePrompt := fmt.Sprintf("Wave %d passed verification and wave review. Approve before merging into the active branch?", state.WaveIndex+1)
		if strings.TrimSpace(state.PendingWaveSummary) != "" {
			gatePrompt = fmt.Sprintf("%s\n\nApprove Wave %d before merging into the active branch?", state.PendingWaveSummary, state.WaveIndex+1)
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

	// 3c. Merge assembled/approved wave branch into the active branch before unlocking dependents
	if len(state.PendingWaveAcceptIDs) > 0 {
		return FlowDirective{
			StepID: fmt.Sprintf("resolve_wave_%d", state.WaveIndex),
			Action: ActionResolve,
			Plan:   plan.Clone(),
			Resolution: &ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveAcceptIDs...),
				Accept:       true,
				Reason:       fmt.Sprintf("Merged verified epic wave %d", state.WaveIndex),
			},
		}
	}

	// 4. Honor user-pinned node checkpoints (require_gate: true when wave review wasn't active)
	if state.PendingGatePackageID != "" {
		if wp, ok := plan.FindPackage(state.PendingGatePackageID); ok {
			return FlowDirective{
				StepID: "node_gate_" + wp.ID,
				Action: ActionGate,
				Plan:   plan.Clone(),
				Gate: &GateSpec{
					Kind:         GateKindApproval,
					Prompt:       fmt.Sprintf("Checkpoint for work package `%s` (%s) passed verification. Approve to unlock downstream waves?", wp.ID, wp.Title),
					CandidateRef: wp.CandidateID,
					ParentNodeID: wp.LeafNodeID,
				},
			}
		}
	}

	// 5. Handle user recovery decision if a previous wave stalled on a failure/rejection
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
			for _, id := range targets {
				if wp, ok := plan.FindPackage(id); ok && wp.Status == WorkPackageFailed {
					wp.Status = WorkPackageCompleted
					wp.FailureTrace = ""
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
			if state.LastStep != nil && state.LastStep.StepID == "replan" {
				revised, err := ParseEpicPlanJSON(state.LastStep.Text)
				if err != nil {
					return FlowDirective{
						Action: ActionError,
						Error:  fmt.Errorf("re-plan produced invalid epic DAG: %w", err),
					}
				}
				if err := plan.MergeReplan(revised); err != nil {
					return FlowDirective{
						Action: ActionError,
						Error:  fmt.Errorf("merging revised epic plan: %w", err),
					}
				}
			} else {
				return FlowDirective{
					StepID: "replan",
					Action: ActionRunLLM,
					Plan:   plan.Clone(),
					Cognition: &CognitionSpec{
						Role:                 "planner",
						Prompt:               f.replanPrompt(state, dec.Guidance),
						TargetSubGraph:       "flow",
						IncludeParentContext: true,
					},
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

	// 7. All unblocked work has drained; if any nodes failed, present targeted recovery gate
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

	// 8. Final Epic sign-off before completing
	if !state.FinalSignOffDone {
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
