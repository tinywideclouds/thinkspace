package flows_test

import (
	"context"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestEpicGraphPlan_ValidationAndCycleDetection(t *testing.T) {
	t.Run("Rejects Dependency Cycles", func(t *testing.T) {
		cyclicJSON := `{
			"goal": "Cyclic test",
			"packages": [
				{"id": "wp-1", "title": "A", "instruction": "Do A", "depends_on": ["wp-2"]},
				{"id": "wp-2", "title": "B", "instruction": "Do B", "depends_on": ["wp-1"]}
			]
		}`
		if _, err := flows.ParseEpicPlanJSON(cyclicJSON); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle detection error, got: %v", err)
		}
	})

	t.Run("Rejects Unknown Dependency Reference", func(t *testing.T) {
		badDepJSON := `{
			"goal": "Missing dep",
			"packages": [
				{"id": "wp-1", "title": "A", "instruction": "Do A", "depends_on": ["wp-missing"]}
			]
		}`
		if _, err := flows.ParseEpicPlanJSON(badDepJSON); err == nil || !strings.Contains(err.Error(), "unknown package") {
			t.Fatalf("expected unknown package error, got: %v", err)
		}
	})
}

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
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Cognition.Role != "planner" {
				t.Errorf("expected planner role, got %q", directive.Cognition.Role)
			}
			return flows.StepOutcome{Text: plannerJSON, NodeID: planNodeID}, nil
		},
	}

	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			switch directive.Gate.Kind {
			case flows.GateKindPlanReview:
				planReviewCalls++
				// User tunes wp-core down from 2 agents to 1 agent at the Blueprint Gate
				tuned := directive.Gate.Plan.Clone()
				tuned.Packages[0].AgentCount = 1
				return flows.StepOutcome{
					Approved:  &approved,
					TunedPlan: tuned,
					Reason:    "One agent is fine for interfaces",
				}, nil

			case flows.GateKindNodeRecovery:
				recoveryCalls++
				// Verify wp-metrics already succeeded while wp-auth failed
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

	authAttempts := 0
	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			// Wave 0: wp-core (tuned to 1 agent)
			if len(directive.Tasks) == 1 && directive.Tasks[0].AgentID == "wp-core" {
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-wp-core", AgentID: "wp-core", LeafNodeID: wp1LeafID, Passed: true},
					},
				}, nil
			}

			// Wave 1: wp-auth and wp-metrics run concurrently; wp-auth fails on attempt 1
			if len(directive.Tasks) == 2 {
				capturedWave1Predecessors = directive.Tasks[0].ParentNodeIDs
				authAttempts++
				return flows.StepOutcome{
					Candidates: []flows.Candidate{
						{ID: "cand-wp-auth-1", AgentID: "wp-auth", Passed: false, Trace: "expected 401 on lowercase bearer"},
						{ID: "cand-wp-metrics", AgentID: "wp-metrics", Passed: true},
					},
				}, nil
			}

			// Recovery Wave 2: only wp-auth re-runs with user guidance injected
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
		execFn: func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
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
