package flows_test

import (
	"context"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestPipelineFlow_YAMLPlanApproveAndDelegateSubFlow(t *testing.T) {
	yamlSpec := `
name: "Plan, Approve, and Fan-Out"
max_steps: 10
finish_summary: "Finished plan workflow: {{ .Step.plan.Text }}"
steps:
  - id: "plan"
    kind: "llm"
    role: "manager"
    subgraph: "parent"
    prompt: "Create an implementation plan for: {{ .Prompt }}"

  - id: "approve_plan"
    kind: "gate"
    gate_type: "approval"
    prompt_from: "plan"

  - id: "execute"
    kind: "flow"
    flow: "fanout"
    prompt: "{{ .Step.plan.Text }}"
    when: "approve_plan.approved"
`
	var cfg flows.PipelineConfig
	if err := yaml.Unmarshal([]byte(yamlSpec), &cfg); err != nil {
		t.Fatalf("failed to unmarshal PipelineConfig YAML: %v", err)
	}

	fanOut := flows.NewFanOutFlow(nil, flows.FanOutConfig{MaxSteps: 5})
	pipeline := flows.NewPipelineFlow(nil, cfg, func(name string) (flows.Flow, error) {
		if name == "fanout" {
			return fanOut, nil
		}
		return nil, nil
	})

	ctx := context.Background()
	approved := true

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if !strings.Contains(directive.Cognition.Prompt, "Build rate limiter") {
				t.Errorf("expected rendered prompt with initial request, got %q", directive.Cognition.Prompt)
			}
			return flows.StepOutcome{Text: "Token bucket middleware in internal/ratelimit"}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.Gate.Prompt != "Token bucket middleware in internal/ratelimit" {
				t.Errorf("expected GateSpec.Prompt from 'plan' step output, got %q", directive.Gate.Prompt)
			}
			return flows.StepOutcome{Approved: &approved, Reason: "Approved"}, nil
		},
	}
	subFlowExec := &stubStepExecutor{
		action: flows.ActionSubFlow,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			if directive.SubFlow != fanOut {
				t.Errorf("expected SubFlow to resolve to FanOutFlow")
			}
			if len(directive.SubFlowState.InitialTasks) != 1 || directive.SubFlowState.InitialTasks[0].Instruction != "Token bucket middleware in internal/ratelimit" {
				t.Errorf("expected SubFlowState initial task to carry rendered plan, got %+v", directive.SubFlowState.InitialTasks)
			}
			return flows.StepOutcome{Text: "Rate limiter implemented"}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec, subFlowExec)
	res, err := runner.Run(ctx, pipeline, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Build rate limiter"})
	if err != nil {
		t.Fatalf("PipelineFlow execution failed: %v", err)
	}
	if res.Steps != 3 {
		t.Errorf("expected 3 executed steps, got %d", res.Steps)
	}
	if !strings.Contains(res.Summary, "Token bucket middleware in internal/ratelimit") {
		t.Errorf("expected rendered FinishSummary, got %q", res.Summary)
	}
}

func TestPipelineFlow_WhenGuardSkipsSubFlowOnRejection(t *testing.T) {
	cfg := flows.PipelineConfig{
		Name:          "Guarded Pipeline",
		FinishSummary: "Stopped: {{ .ApprovalReason }}",
		Steps: []flows.PipelineStep{
			{ID: "plan", Kind: flows.PipelineStepLLM, Prompt: "Plan"},
			{ID: "approve", Kind: flows.PipelineStepGate, GateType: flows.GateKindApproval, PromptFrom: "plan"},
			{ID: "execute", Kind: flows.PipelineStepFlow, FlowName: "fanout", When: "approve.approved"},
		},
	}

	pipeline := flows.NewPipelineFlow(nil, cfg, nil)
	rejected := false

	llmExec := &stubStepExecutor{
		action: flows.ActionRunLLM,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Text: "Risky migration plan"}, nil
		},
	}
	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Approved: &rejected, Reason: "Too risky"}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, llmExec, gateExec)
	res, err := runner.Run(context.Background(), pipeline, &flows.ExecutionContext{}, flows.FlowState{Prompt: "Migrate DB"})
	if err != nil {
		t.Fatalf("expected guarded pipeline to finish cleanly when sub-flow is skipped, got: %v", err)
	}
	if res.Steps != 2 || res.Summary != "Stopped: Too risky" {
		t.Errorf("unexpected result: steps=%d summary=%q", res.Steps, res.Summary)
	}
}

func TestPipelineFlow_ChallengeStepKindAndSlashCommandRegistration(t *testing.T) {
	cfg := flows.PipelineConfig{
		Name: "audit_race",
		SlashCommand: &flows.SlashCommandSpec{
			Slash:      "/audit-race",
			RequireArg: false,
		},
		Steps: []flows.PipelineStep{
			{ID: "build", Kind: flows.PipelineStepWorkers, Prompt: "Implement {{ .Prompt }}"},
			{ID: "audit", Kind: flows.PipelineStepChallenge, Retention: "keep_on_fix", Prompt: "Focus on races", When: "any_passed"},
		},
	}
	pipeline := flows.NewPipelineFlow(nil, cfg, nil)

	cmds := pipeline.SlashCommands()
	if len(cmds) != 1 || cmds[0].FlowOverride != "audit_race" || cmds[0].ID == "" {
		t.Fatalf("expected PipelineFlow.SlashCommands() to populate ID and FlowOverride='audit_race', got %+v", cmds)
	}
	if cmds[0].IsEnabled == nil || cmds[0].IsEnabled(flows.SlashGateContext{SupportsChallenge: false}) || !cmds[0].IsEnabled(flows.SlashGateContext{SupportsChallenge: true}) {
		t.Errorf("expected challenge pipeline slash command to gate on SupportsChallenge")
	}

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Candidates: []flows.Candidate{{ID: "cand-1", Passed: true}}}, nil
		},
	}
	var capturedChallenge *flows.ChallengeSpec
	challengeExec := &stubStepExecutor{
		action: flows.ActionChallenge,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
			capturedChallenge = directive.Challenge
			return flows.StepOutcome{Text: "Adversarial audit passed", ChallengeDone: true}, nil
		},
	}

	runner := flows.NewFlowRunner(nil, nil, workersExec, challengeExec)
	res, err := runner.Run(context.Background(), pipeline, &flows.ExecutionContext{}, flows.FlowState{Prompt: "token cache"})
	if err != nil {
		t.Fatalf("PipelineFlow(challenge) failed: %v", err)
	}
	if capturedChallenge == nil || capturedChallenge.Retention != "keep_on_fix" || capturedChallenge.Prompt != "Focus on races" {
		t.Errorf("unexpected ChallengeSpec: %+v", capturedChallenge)
	}
	if !res.State.ChallengeDone || res.Summary != "Adversarial audit passed" {
		t.Errorf("unexpected pipeline result: %+v", res)
	}
}
