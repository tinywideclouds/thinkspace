package flows_test

import (
	"context"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func testGuidedEpicConfig() flows.GuidedEpicConfig {
	return flows.GuidedEpicConfig{
		Name:            "Guided Epic Test",
		PlannerPrompt:   "Compile dependency DAG JSON:",
		RetryPrompt:     "Retry: {{.ErrorTrace}}",
		MilestonePrompt: "Summarize Phase {{ .PhaseIndex }} ({{ .CompletedCount }}/{{ .TotalCount }}) for {{ .Goal }}.",
	}
}

func TestGuidedEpicFlow_RequiresConfiguredPromptsFromYAML(t *testing.T) {
	missingMilestone := flows.NewGuidedEpicFlow(nil, flows.GuidedEpicConfig{
		PlannerPrompt: "Plan:",
		RetryPrompt:   "Retry:",
	})
	dir := missingMilestone.Next(flows.FlowState{Prompt: "Refactor"})
	if dir.Action != flows.ActionError || dir.Error == nil {
		t.Fatalf("expected ActionError when milestone_prompt is missing, got %+v", dir)
	}

	missingPlanner := flows.NewGuidedEpicFlow(nil, flows.GuidedEpicConfig{
		RetryPrompt:     "Retry:",
		MilestonePrompt: "Phase {{ .PhaseIndex }}",
	})
	dir2 := missingPlanner.Next(flows.FlowState{Prompt: "Refactor"})
	if dir2.Action != flows.ActionError || dir2.Error == nil {
		t.Fatalf("expected ActionError when planner_prompt is missing, got %+v", dir2)
	}
}

func TestGuidedEpicFlow_TimelineMilestonesSteerReplanAndAutoContinue(t *testing.T) {
	ctx := context.Background()
	guided := flows.NewGuidedEpicFlow(nil, testGuidedEpicConfig())

	initialPlanJSON := `{
		"goal": "Refactor turn models and add helper tests",
		"invariants": "Keep models.go pure and tests additive.",
		"packages": [
			{
				"id": "wp-1",
				"title": "Extract turn helpers",
				"instruction": "Move step utilities into helpers.go",
				"depends_on": [],
				"target_files": ["internal/session/turn/helpers.go"],
				"agent_count": 1
			},
			{
				"id": "wp-2",
				"title": "Update synthesis step",
				"instruction": "Use shared milestone reporter",
				"depends_on": ["wp-1"],
				"target_files": ["internal/session/turn/synthesis.go"],
				"agent_count": 1
			}
		]
	}`

	steeredPlanJSON := `{
		"goal": "Refactor turn models and add helper tests",
		"invariants": "Keep models.go pure and tests additive.",
		"packages": [
			{
				"id": "wp-1",
				"title": "Extract turn helpers",
				"instruction": "Move step utilities into helpers.go",
				"depends_on": [],
				"target_files": ["internal/session/turn/helpers.go"],
				"agent_count": 1
			},
			{
				"id": "wp-1b",
				"title": "Add helpers unit tests",
				"instruction": "Write helpers_test.go covering roster and multiplexer",
				"depends_on": ["wp-1"],
				"target_files": ["internal/session/turn/helpers_test.go"],
				"agent_count": 1
			},
			{
				"id": "wp-2",
				"title": "Update synthesis step",
				"instruction": "Use shared milestone reporter",
				"depends_on": ["wp-1b"],
				"target_files": ["internal/session/turn/synthesis.go"],
				"agent_count": 1
			}
		]
	}`

	approved := true
	var milestonePrompts []string
	var phaseGateRequests []flows.PhaseGateRequest
	var executedWaves [][]string

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			switch directive.Cognition.Role {
			case "planner":
				if directive.StepID == "plan" {
					return flows.StepOutcome{Text: initialPlanJSON, NodeID: uuid.NewV7()}, nil
				}
				if strings.HasPrefix(directive.StepID, "replan_wave_") {
					if !strings.Contains(directive.Cognition.Prompt, "Add helpers_test.go before touching synthesis") {
						t.Errorf("expected user steer guidance in replan prompt, got:\n%s", directive.Cognition.Prompt)
					}
					return flows.StepOutcome{Text: steeredPlanJSON, NodeID: uuid.NewV7()}, nil
				}
			case "milestone_summary":
				milestonePrompts = append(milestonePrompts, directive.Cognition.Prompt)
				return flows.StepOutcome{
					Text:   "Milestone summary posted on main timeline",
					NodeID: uuid.NewV7(),
				}, nil
			}
			t.Fatalf("unexpected LLM step: %+v", directive)
			return flows.StepOutcome{}, nil
		},
	}

	phaseGateCalls := 0
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			switch directive.Gate.Kind {
			case flows.GateKindPlanReview:
				return flows.StepOutcome{Approved: &approved, Reason: "Start guided epic"}, nil

			case flows.GateKindPhaseContinue:
				phaseGateCalls++
				if directive.Gate.Phase != nil {
					phaseGateRequests = append(phaseGateRequests, *directive.Gate.Phase)
				}
				if phaseGateCalls == 1 {
					return flows.StepOutcome{
						NodeID: uuid.NewV7(),
						PhaseDecision: &flows.PhaseGateDecision{
							Action:   flows.PhaseGateSteer,
							Guidance: "Add helpers_test.go before touching synthesis",
						},
					}, nil
				}
				return flows.StepOutcome{
					PhaseDecision: &flows.PhaseGateDecision{
						Action:        flows.PhaseGateContinue,
						AutoContinued: true,
					},
				}, nil

			default:
				t.Fatalf("unexpected gate kind: %s", directive.Gate.Kind)
				return flows.StepOutcome{}, nil
			}
		},
	}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			var ids []string
			var cands []flows.Candidate
			var records []flows.AgentRecord
			for _, task := range directive.Tasks {
				ids = append(ids, task.AgentID)
				candID := "cand-" + task.AgentID
				cands = append(cands, flows.Candidate{
					ID:         candID,
					AgentID:    task.AgentID,
					LeafNodeID: uuid.NewV7(),
					Passed:     true,
				})
				records = append(records, flows.AgentRecord{
					AgentID:     task.AgentID,
					CandidateID: candID,
					Passed:      true,
				})
			}
			executedWaves = append(executedWaves, ids)
			return flows.StepOutcome{
				Candidates:   cands,
				AgentRecords: records,
			}, nil
		},
	}

	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, resolveExec)
	res, err := runner.Run(ctx, guided, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Clean up turn package"})
	if err != nil {
		t.Fatalf("GuidedEpicFlow.Run failed: %v", err)
	}

	if len(executedWaves) != 3 ||
		executedWaves[0][0] != "wp-1" ||
		executedWaves[1][0] != "wp-1b" ||
		executedWaves[2][0] != "wp-2" {
		t.Fatalf("expected waves [[wp-1], [wp-1b], [wp-2]], got %v", executedWaves)
	}

	if len(milestonePrompts) != 3 {
		t.Errorf("expected 3 main-timeline milestone summaries (one per completed phase), got %d", len(milestonePrompts))
	}
	if !strings.Contains(milestonePrompts[0], "Summarize Phase 1 (1/2)") {
		t.Errorf("expected rendered YAML milestone template in prompt 0, got %q", milestonePrompts[0])
	}
	if len(phaseGateRequests) != 2 {
		t.Fatalf("expected 2 inter-phase continuation gates, got %d", len(phaseGateRequests))
	}
	if phaseGateRequests[0].CompletedPackages != 1 || phaseGateRequests[0].NextPackageIDs[0] != "wp-2" {
		t.Errorf("unexpected Phase 1 gate payload: %+v", phaseGateRequests[0])
	}
	if phaseGateRequests[1].CompletedPackages != 2 || phaseGateRequests[1].TotalPackages != 3 || phaseGateRequests[1].NextPackageIDs[0] != "wp-2" {
		t.Errorf("unexpected Phase 2 gate payload after MergeReplan: %+v", phaseGateRequests[1])
	}
	if !strings.Contains(res.Summary, "3 package(s) merged") {
		t.Errorf("expected completion summary to report 3 merged packages, got %q", res.Summary)
	}
}

func TestGuidedEpicFlow_StopAtPhaseGatePreservesCompletedWaves(t *testing.T) {
	ctx := context.Background()
	guided := flows.NewGuidedEpicFlow(nil, testGuidedEpicConfig())

	planJSON := `{
		"goal": "Two-phase refactor",
		"packages": [
			{"id": "wp-1", "title": "Phase 1", "instruction": "Do phase 1", "target_files": ["src/a.go"]},
			{"id": "wp-2", "title": "Phase 2", "instruction": "Do phase 2", "depends_on": ["wp-1"], "target_files": ["src/b.go"]}
		]
	}`

	approved := true
	wavesRun := 0

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Cognition.Role == "planner" {
				return flows.StepOutcome{Text: planJSON, NodeID: uuid.NewV7()}, nil
			}
			return flows.StepOutcome{Text: "Phase 1 milestone summary", NodeID: uuid.NewV7()}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Gate.Kind == flows.GateKindPlanReview {
				return flows.StepOutcome{Approved: &approved}, nil
			}
			return flows.StepOutcome{
				PhaseDecision: &flows.PhaseGateDecision{Action: flows.PhaseGateStop},
			}, nil
		},
	}
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			wavesRun++
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-wp-1", AgentID: "wp-1", Passed: true}},
			}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, resolveExec)
	res, err := runner.Run(ctx, guided, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Two-phase refactor"})
	if err != nil {
		t.Fatalf("GuidedEpicFlow(Stop) failed: %v", err)
	}
	if wavesRun != 1 {
		t.Errorf("expected only Wave 1 to execute before Stop, got %d", wavesRun)
	}
	if !strings.Contains(res.Summary, "stopped after phase 1 (1/2 package(s) merged)") {
		t.Errorf("unexpected Stop summary: %q", res.Summary)
	}
}

func TestGuidedEpicFlow_V2WaveReviewerReplacesSeparateMilestoneLLMCall(t *testing.T) {
	ctx := context.Background()
	cfg := testGuidedEpicConfig()
	cfg.Version = 2
	guided := flows.NewGuidedEpicFlow(nil, cfg)

	planJSON := `{
		"goal": "Single-pass wave review + milestone",
		"packages": [
			{"id": "wp-1", "title": "Core", "instruction": "Write core", "target_files": ["src/core.go"]},
			{"id": "wp-2", "title": "API", "instruction": "Write API", "depends_on": ["wp-1"], "target_files": ["src/api.go"]}
		]
	}`

	approved := true
	milestoneLLMCalls := 0
	waveReviewCalls := 0
	milestoneNode1 := uuid.NewV7()
	var capturedGateSummaryID uuid.UUID

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Cognition.Role == "milestone_summary" {
				milestoneLLMCalls++
			}
			return flows.StepOutcome{Text: planJSON, NodeID: uuid.NewV7()}, nil
		},
	}
	reviewExec := &stubStepExecutor{
		action: flows.ActionReviewWave,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			waveReviewCalls++
			if !directive.WaveReview.StreamMilestoneSummary {
				t.Errorf("expected GuidedEpicFlow v2 to set StreamMilestoneSummary=true")
			}
			outNode := uuid.NewV7()
			if waveReviewCalls == 1 {
				outNode = milestoneNode1
			}
			return flows.StepOutcome{
				NodeID: outNode,
				WaveReview: &flows.WaveReviewDecision{
					Rationale:        "Clean wave",
					MilestoneSummary: "Phase verified and summarized by wave_reviewer.",
				},
				AssembledCandidate: &flows.Candidate{ID: directive.WaveReview.CandidateIDs[0], Passed: true},
			}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Gate.Kind == flows.GateKindPlanReview {
				return flows.StepOutcome{Approved: &approved}, nil
			}
			if directive.Gate.Phase != nil {
				capturedGateSummaryID = directive.Gate.Phase.SummaryNodeID
			}
			return flows.StepOutcome{
				PhaseDecision: &flows.PhaseGateDecision{Action: flows.PhaseGateContinue},
			}, nil
		},
	}
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			t := directive.Tasks[0]
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-" + t.AgentID, AgentID: t.AgentID, Passed: true}},
			}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, reviewExec, gateExec, workersExec, resolveExec)
	if _, err := runner.Run(ctx, guided, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Run v2"}); err != nil {
		t.Fatalf("GuidedEpicFlow(v2 wave_reviewer) failed: %v", err)
	}
	if waveReviewCalls != 2 {
		t.Errorf("expected 2 ActionReviewWave steps, got %d", waveReviewCalls)
	}
	if milestoneLLMCalls != 0 {
		t.Errorf("expected 0 redundant standalone milestone_summary LLM calls in v2, got %d", milestoneLLMCalls)
	}
	if capturedGateSummaryID != milestoneNode1 {
		t.Errorf("expected PhaseGate SummaryNodeID to link directly to wave_reviewer milestone node %s, got %s", milestoneNode1, capturedGateSummaryID)
	}
}

func TestGuidedEpicFlow_FanInModesAndCompetitiveSubFlowAutoRefine(t *testing.T) {
	ctx := context.Background()
	guided := flows.NewGuidedEpicFlow(nil, testGuidedEpicConfig())

	planJSON := `{
		"goal": "Test fan-in modes and competitive sub-flow",
		"phase_fan_in_modes": {
			"0": "brief_receipt",
			"1": "graph_only"
		},
		"packages": [
			{"id": "wp-1", "title": "Root", "instruction": "Write root", "target_files": ["src/root.go"]},
			{"id": "wp-2", "title": "Competitive", "instruction": "Explore 2 ways", "depends_on": ["wp-1"], "target_files": ["src/comp.go"], "agent_count": 2}
		]
	}`

	approved := true
	var rolesCalled []string
	var capturedSubFlowStrategy flows.FlowStrategy
	var capturedSubFlowAutoAccept bool

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			rolesCalled = append(rolesCalled, directive.Cognition.Role)
			if directive.Cognition.Role == "planner" {
				return flows.StepOutcome{Text: planJSON, NodeID: uuid.NewV7()}, nil
			}
			return flows.StepOutcome{Text: directive.Cognition.Prompt, NodeID: uuid.NewV7()}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Gate.Kind == flows.GateKindPlanReview {
				return flows.StepOutcome{Approved: &approved}, nil
			}
			return flows.StepOutcome{
				PhaseDecision: &flows.PhaseGateDecision{Action: flows.PhaseGateContinue},
			}, nil
		},
	}
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-wp-1", AgentID: "wp-1", Passed: true}},
			}, nil
		},
	}
	subFlowExec := &stubStepExecutor{
		action: flows.ActionSubFlow,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			capturedSubFlowStrategy = directive.SubFlowState.UserStrategy
			capturedSubFlowAutoAccept = directive.SubFlowState.AutoAccept
			synth := flows.Candidate{ID: "cand-comp-synth", AgentID: "synthesis", Passed: true}
			return flows.StepOutcome{
				SubFlowID:   "flow-comp-child-1",
				Synthesized: &synth,
				Resolved:    true,
			}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, subFlowExec, resolveExec)
	res, err := runner.Run(ctx, guided, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Test fan-in"})
	if err != nil {
		t.Fatalf("GuidedEpicFlow failed: %v", err)
	}

	// Wave 0 used brief_receipt ("milestone_receipt"); Wave 1 used graph_only (no milestone LLM call at all!)
	wantRoles := []string{"planner", "milestone_receipt"}
	if len(rolesCalled) != len(wantRoles) || rolesCalled[0] != "planner" || rolesCalled[1] != "milestone_receipt" {
		t.Errorf("expected LLM/cognition roles %v, got %v", wantRoles, rolesCalled)
	}
	if capturedSubFlowStrategy != flows.StrategyRefine || !capturedSubFlowAutoAccept {
		t.Errorf("expected competitive sub-flow to default to StrategyRefine (AutoAccept=true), got strategy=%q autoAccept=%v",
			capturedSubFlowStrategy, capturedSubFlowAutoAccept)
	}
	wp2, ok := res.State.EpicPlan.FindPackage("wp-2")
	if !ok || wp2.SubFlowID != "flow-comp-child-1" || wp2.Status != flows.WorkPackageCompleted {
		t.Errorf("expected wp-2 to record SubFlowID 'flow-comp-child-1' and completed status, got %+v", wp2)
	}
}
