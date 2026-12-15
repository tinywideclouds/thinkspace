package flows_test

import (
	"context"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestEpicFlow_EndToEndWaveSchedulingTuningAndRecovery(t *testing.T) {
	ctx := context.Background()
	epic := flows.NewEpicFlow(nil, flows.EpicConfig{RetryPrompt: "Fix trace: {{.ErrorTrace}}"})

	planNodeID := uuid.NewV7()
	wp1LeafID := uuid.NewV7()

	plannerJSON := `{
		"goal": "Add auth and metrics",
		"invariants": "Keep domain interfaces pure.",
		"packages": [
			{
				"id": "wp-core",
				"title": "Core interfaces",
				"instruction": "Define Auth and Metrics interfaces",
				"depends_on": [],
				"target_files": ["src/core/interfaces.go"],
				"agent_count": 2,
				"require_gate": false
			},
			{
				"id": "wp-auth",
				"title": "Auth middleware",
				"instruction": "Implement Bearer auth",
				"depends_on": ["wp-core"],
				"target_files": ["src/auth/middleware.go"],
				"agent_count": 1
			},
			{
				"id": "wp-metrics",
				"title": "Metrics collector",
				"instruction": "Implement Prometheus metrics",
				"depends_on": ["wp-core"],
				"target_files": ["src/metrics/collector.go"],
				"agent_count": 1
			}
		]
	}`

	approved := true
	planReviewCalls := 0
	recoveryCalls := 0
	var capturedWave1Predecessors []uuid.UUID

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Cognition.Role != "planner" {
				t.Errorf("expected planner role, got %q", directive.Cognition.Role)
			}
			return flows.StepOutcome{Text: plannerJSON, NodeID: planNodeID}, nil
		},
	}

	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			switch directive.Gate.Kind {
			case flows.GateKindPlanReview:
				planReviewCalls++
				tuned := directive.Gate.Plan.Clone()
				tuned.Packages[0].AgentCount = 1
				return flows.StepOutcome{
					Approved:  &approved,
					TunedPlan: tuned,
					Reason:    "One agent is fine for interfaces",
				}, nil

			case flows.GateKindNodeRecovery:
				recoveryCalls++
				if len(directive.Gate.FailedPackages) != 1 || directive.Gate.FailedPackages[0].ID != "wp-auth" {
					t.Fatalf("expected only wp-auth in FailedPackages, got %+v", directive.Gate.FailedPackages)
				}
				return flows.StepOutcome{
					Recovery: &flows.NodeRecoveryDecision{
						Action:   flows.RecoveryRetry,
						Guidance: "Check Authorization header prefix case-insensitively",
					},
				}, nil

			case flows.GateKindApproval:
				return flows.StepOutcome{Approved: &approved, Reason: "Final sign-off approved"}, nil
			default:
				t.Fatalf("unexpected gate kind: %s", directive.Gate.Kind)
				return flows.StepOutcome{}, nil
			}
		},
	}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if len(directive.Tasks) == 1 && directive.Tasks[0].AgentID == "wp-core" {
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-wp-core", AgentID: "wp-core", LeafNodeID: wp1LeafID, Passed: true},
					},
				}, nil
			}

			if len(directive.Tasks) == 2 {
				capturedWave1Predecessors = directive.Tasks[0].ParentNodeIDs
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-wp-auth-1", AgentID: "wp-auth", Passed: false, Trace: "expected 401 on lowercase bearer"},
						{ID: "cand-wp-metrics", AgentID: "wp-metrics", Passed: true},
					},
				}, nil
			}

			if len(directive.Tasks) == 1 && directive.Tasks[0].AgentID == "wp-auth" {
				if !strings.Contains(directive.Tasks[0].Instruction, "Check Authorization header prefix case-insensitively") {
					t.Errorf("expected recovery guidance in retry instruction, got %q", directive.Tasks[0].Instruction)
				}
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-wp-auth-2", AgentID: "wp-auth", Passed: true},
					},
				}, nil
			}

			t.Fatalf("unexpected worker batch: %+v", directive.Tasks)
			return flows.StepOutcome{}, nil
		},
	}

	var acceptedBatches [][]string
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			acceptedBatches = append(acceptedBatches, directive.Resolution.CandidateIDs)
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, resolveExec)
	res, err := runner.Run(ctx, epic, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Build auth and metrics"})
	if err != nil {
		t.Fatalf("EpicFlow.Run failed: %v", err)
	}

	if planReviewCalls != 1 || recoveryCalls != 1 {
		t.Errorf("expected 1 plan review and 1 node recovery gate, got plan=%d recovery=%d", planReviewCalls, recoveryCalls)
	}
	if len(capturedWave1Predecessors) != 1 || capturedWave1Predecessors[0] != wp1LeafID {
		t.Errorf("expected Wave 1 tasks to link directly to Wave 0 materialized leaf node %s, got %v", wp1LeafID, capturedWave1Predecessors)
	}
	if len(acceptedBatches) != 3 {
		t.Fatalf("expected 3 wave-merge checkpoints (wp-core, wp-metrics, wp-auth retry), got %v", acceptedBatches)
	}
	if !strings.Contains(res.Summary, "3 package(s) merged") {
		t.Errorf("expected final summary to report 3 merged packages, got %q", res.Summary)
	}
}

func TestEpicFlow_WaveReviewerCherryPickSelectiveReworkAndHumanGate(t *testing.T) {
	ctx := context.Background()
	epic := flows.NewEpicFlow(nil, flows.EpicConfig{
		RetryPrompt:      "Fix: {{.ErrorTrace}}",
		WaveReviewPrompt: "Audit wave {{ .PhaseIndex }} and call adjudicate_wave.",
	})

	plannerJSON := `{
		"goal": "Implement tasks API and broker facade",
		"invariants": "Never import pb outside internal/api/facade.",
		"packages": [
			{
				"id": "wp-tasks",
				"title": "Tasks endpoint",
				"instruction": "Add tasks.go",
				"target_files": ["src/internal/api/tasks.go"],
				"require_gate": true
			},
			{
				"id": "wp-broker",
				"title": "Broker facade wiring",
				"instruction": "Update chat_broker.go",
				"target_files": ["src/internal/api/chat_broker.go"]
			}
		]
	}`

	approved := true
	waveGateCalls := 0
	reviewCalls := 0
	var acceptedBatches [][]string
	var brokerRetryInstructions []string

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Text: plannerJSON, NodeID: uuid.NewV7()}, nil
		},
	}

	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if strings.HasPrefix(directive.StepID, "wave_gate_") {
				waveGateCalls++
			}
			return flows.StepOutcome{Approved: &approved, Reason: "Approved"}, nil
		},
	}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if len(directive.Tasks) == 2 {
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-1101", AgentID: "wp-tasks", Passed: true},
						{ID: "cand-2013", AgentID: "wp-broker", Passed: true},
					},
				}, nil
			}
			if len(directive.Tasks) == 1 && directive.Tasks[0].AgentID == "wp-broker" {
				brokerRetryInstructions = append(brokerRetryInstructions, directive.Tasks[0].Instruction)
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-2013-v2", AgentID: "wp-broker", Passed: true},
					},
				}, nil
			}
			t.Fatalf("unexpected worker batch: %+v", directive.Tasks)
			return flows.StepOutcome{}, nil
		},
	}

	reviewExec := &stubStepExecutor{
		action: flows.ActionReviewWave,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			reviewCalls++
			if reviewCalls == 1 {
				return flows.StepOutcome{
					WaveReview: &flows.WaveReviewDecision{
						Rationale:        "cand-1101 is clean, but cand-2013 imported pb directly.",
						MilestoneSummary: "Wave 1: tasks endpoint ready; broker queued for facade rework.",
						FileSelections: []flows.CandidateFileSelection{
							{CandidateID: "cand-1101", Paths: []string{"src/internal/api/tasks.go"}},
						},
						ReworkPackages: []flows.WaveReworkSpec{
							{
								PackageID:       "wp-broker",
								BaseCandidateID: "cand-2013",
								Critique:        "Remove pb import; use internal/api/facade.",
							},
						},
					},
					AssembledCandidate: &flows.Candidate{ID: "cand-wave-1-cherry", Passed: true},
				}, nil
			}

			return flows.StepOutcome{
				WaveReview: &flows.WaveReviewDecision{
					Rationale:        "cand-2013-v2 cleanly routes through facade.",
					MilestoneSummary: "Wave 2: broker facade rework verified.",
				},
				AssembledCandidate: &flows.Candidate{ID: "cand-2013-v2", Passed: true},
			}, nil
		},
	}

	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			acceptedBatches = append(acceptedBatches, directive.Resolution.CandidateIDs)
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, reviewExec, resolveExec)
	res, err := runner.Run(ctx, epic, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Build tasks and broker"})
	if err != nil {
		t.Fatalf("EpicFlow(wave_reviewer) failed: %v", err)
	}

	if reviewCalls != 2 {
		t.Errorf("expected 2 wave_reviewer passes, got %d", reviewCalls)
	}
	if waveGateCalls != 1 {
		t.Errorf("expected 1 pre-merge wave_gate for wp-tasks (require_gate: true), got %d", waveGateCalls)
	}
	if len(brokerRetryInstructions) != 1 || !strings.Contains(brokerRetryInstructions[0], "Remove pb import; use internal/api/facade.") {
		t.Errorf("expected wave_reviewer critique injected into wp-broker retry, got %v", brokerRetryInstructions)
	}
	if len(acceptedBatches) != 2 || acceptedBatches[0][0] != "cand-wave-1-cherry" || acceptedBatches[1][0] != "cand-2013-v2" {
		t.Errorf("unexpected accepted wave branches: %v", acceptedBatches)
	}
	if !strings.Contains(res.Summary, "2 package(s) merged") {
		t.Errorf("unexpected completion summary: %q", res.Summary)
	}
}

func TestEpicFlow_NodeGateEvaluatesBeforeMergeAndRecoveryReplanClearsDecision(t *testing.T) {
	ctx := context.Background()
	epic := flows.NewEpicFlow(nil, flows.EpicConfig{RetryPrompt: "Retry: {{.ErrorTrace}}"})

	initialPlan := `{
		"goal": "Gated package + recovery replan",
		"packages": [
			{"id": "wp-1", "title": "Gated Core", "instruction": "Write core", "target_files": ["src/core.go"], "require_gate": true}
		]
	}`
	replannedPlan := `{
		"goal": "Gated package + recovery replan",
		"packages": [
			{"id": "wp-1-safe", "title": "Safe Core", "instruction": "Write safe core", "target_files": ["src/core.go"], "require_gate": false}
		]
	}`

	approved := true
	rejected := false
	var mergedBatches [][]string
	replanLLMCalls := 0

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			if dir.StepID == "plan" {
				return flows.StepOutcome{Text: initialPlan, NodeID: uuid.NewV7()}, nil
			}
			if strings.HasPrefix(dir.StepID, "replan_recovery_") {
				replanLLMCalls++
				return flows.StepOutcome{Text: replannedPlan, NodeID: uuid.NewV7()}, nil
			}
			t.Fatalf("unexpected LLM step: %+v", dir)
			return flows.StepOutcome{}, nil
		},
	}

	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			switch {
			case dir.Gate.Kind == flows.GateKindPlanReview:
				return flows.StepOutcome{Approved: &approved}, nil
			case dir.StepID == "node_gate_wp-1":
				if len(mergedBatches) != 0 {
					t.Fatalf("wp-1 was merged via ActionResolve BEFORE node_gate_wp-1 ran: %v", mergedBatches)
				}
				return flows.StepOutcome{Approved: &rejected, Reason: "Unsafe approach"}, nil
			case dir.Gate.Kind == flows.GateKindNodeRecovery:
				return flows.StepOutcome{
					Recovery: &flows.NodeRecoveryDecision{
						Action:   flows.RecoveryReplan,
						Guidance: "Replace wp-1 with wp-1-safe",
					},
				}, nil
			case dir.StepID == "final_epic_review":
				return flows.StepOutcome{Approved: &approved}, nil
			default:
				t.Fatalf("unexpected gate: %+v", dir)
				return flows.StepOutcome{}, nil
			}
		},
	}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			agID := dir.Tasks[0].AgentID
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-" + agID, AgentID: agID, Passed: true}},
			}, nil
		},
	}

	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			mergedBatches = append(mergedBatches, dir.Resolution.CandidateIDs)
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, workersExec, resolveExec)
	res, err := runner.Run(ctx, epic, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Build safe core"})
	if err != nil {
		t.Fatalf("EpicFlow(node_gate reject -> RecoveryReplan) failed: %v", err)
	}
	if replanLLMCalls != 1 {
		t.Errorf("expected exactly 1 replan LLM call (RecoveryDecision cleared after replan), got %d", replanLLMCalls)
	}
	if len(mergedBatches) != 1 || mergedBatches[0][0] != "cand-wp-1-safe" {
		t.Errorf("expected only cand-wp-1-safe to merge, got %v", mergedBatches)
	}
	if !strings.Contains(res.Summary, "1 package(s) merged") {
		t.Errorf("unexpected summary: %q", res.Summary)
	}
}

func TestEpicFlow_CapsAutomatedWaveReviewerReworkLoops(t *testing.T) {
	ctx := context.Background()
	epic := flows.NewEpicFlow(nil, flows.EpicConfig{WaveReviewPrompt: "Review wave"})

	planJSON := `{
		"goal": "Cap rework loop",
		"packages": [{"id": "wp-loop", "title": "Loop", "instruction": "Write code", "target_files": ["src/a.go"]}]
	}`

	approved := true
	reviewCalls := 0
	recoveryTriggered := false

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Text: planJSON, NodeID: uuid.NewV7()}, nil
		},
	}
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-loop", AgentID: "wp-loop", Passed: true}},
			}, nil
		},
	}
	reviewExec := &stubStepExecutor{
		action: flows.ActionReviewWave,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			reviewCalls++
			return flows.StepOutcome{
				WaveReview: &flows.WaveReviewDecision{
					Rationale: "Still unhappy",
					ReworkPackages: []flows.WaveReworkSpec{{
						PackageID: "wp-loop",
						Critique:  "Refactor again",
					}},
				},
			}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			if dir.Gate.Kind == flows.GateKindNodeRecovery {
				recoveryTriggered = true
				return flows.StepOutcome{
					Recovery: &flows.NodeRecoveryDecision{Action: flows.RecoverySkip},
				}, nil
			}
			return flows.StepOutcome{Approved: &approved}, nil
		},
	}
	resolveExec := &stubStepExecutor{
		action: flows.ActionResolve,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, workersExec, reviewExec, gateExec, resolveExec)
	if _, err := runner.Run(ctx, epic, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Test cap"}); err != nil {
		t.Fatalf("EpicFlow rework cap test failed: %v", err)
	}
	if !recoveryTriggered || reviewCalls != 3 {
		t.Errorf("expected rework loop capped at 3 attempts and escalated to NodeRecovery, got reviewCalls=%d recovery=%v", reviewCalls, recoveryTriggered)
	}
}
