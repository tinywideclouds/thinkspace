package flows_test

import (
	"context"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestEpicPlan_RejectsPathTraversalAndGitMetadataInTargetFiles(t *testing.T) {
	for _, badPath := range []string{"../../etc/passwd", ".git/hooks/pre-commit", "/abs/path.go"} {
		rawJSON := `{
			"goal": "Unsafe target path",
			"packages": [
				{"id": "wp-1", "title": "Bad", "instruction": "Do x", "target_files": ["` + badPath + `"]}
			]
		}`
		if _, err := flows.ParseEpicPlanJSON(rawJSON); err == nil {
			t.Errorf("expected ParseEpicPlanJSON to reject unsafe target_file %q", badPath)
		}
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
		t.Errorf("expected only cand-wp-1-safe to merge (rejected cand-wp-1 never merged!), got %v", mergedBatches)
	}
	if !strings.Contains(res.Summary, "1 package(s) merged") {
		t.Errorf("unexpected summary: %q", res.Summary)
	}
}

func TestEpicFlow_CapsAutomatedWaveReviewerReworkLoops(t *testing.T) {
	ctx := context.Background()
	epic := flows.NewEpicFlow(nil, flows.EpicConfig{
		WaveReviewPrompt: "Review wave",
	})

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

func TestPipelineFlow_SlashCommandsSetsFlowOverrideAndFlowRunnerNotifiesAbort(t *testing.T) {
	pipeline := flows.NewPipelineFlow(nil, flows.PipelineConfig{
		Name: "audit_race",
		SlashCommand: &flows.SlashCommandSpec{
			Slash:      "/audit-race",
			RequireArg: false,
		},
		Steps: []flows.PipelineStep{
			{ID: "build", Kind: flows.PipelineStepWorkers, Prompt: "Build"},
			{ID: "chal", Kind: flows.PipelineStepChallenge},
		},
	}, nil)

	cmds := pipeline.SlashCommands()
	if len(cmds) != 1 || cmds[0].FlowOverride != "audit_race" || cmds[0].ID == "" {
		t.Fatalf("expected PipelineFlow.SlashCommands() to populate ID and FlowOverride='audit_race', got %+v", cmds)
	}

	// Aborted step on lifecycle-emitting FlowRunner must notify OnFlowFailed so EventFlowLifecycle never hangs in RUNNING
	observer := &recordingTopologyObserver{}
	abortingLLM := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Aborted: true, Text: "Context review cancelled", Reason: "User aborted"}, nil
		},
	}
	runner := flows.NewFlowRunner(nil, observer, abortingLLM)
	_, err := runner.Run(context.Background(), &planAndExecuteTestFlow{}, &flows.ExecutionContext{EmitLifecycle: true}, flows.FlowState{})
	if err != nil {
		t.Fatalf("unexpected error on clean abort: %v", err)
	}
	if observer.failedSum != "Context review cancelled" {
		t.Errorf("expected OnFlowFailed called on aborted lifecycle flow, got failedSum=%q", observer.failedSum)
	}
}
