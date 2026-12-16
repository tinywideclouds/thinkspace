package flows_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestFanOutFlow_StateTransitions(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flow := flows.NewFanOutFlow(logger, flows.FanOutConfig{
		RetryPrompt:  "Retry: {{.ErrorTrace}}",
		ReviewPrompt: "Compare: {{ range .Branches }}{{ .CandidateID }} {{ end }}",
		RefinePrompt: "Synthesize this",
	})

	t.Run("Initial State -> Spawn Agents Without Mutating Caller Slice", func(t *testing.T) {
		orig := []flows.SubAgentTask{{Instruction: "task 1"}}
		state := flows.FlowState{InitialTasks: orig}
		directive := flow.Next(state)
		if directive.Action != flows.ActionSpawnAgents {
			t.Errorf("Expected ActionSpawnAgents, got %s", directive.Action)
		}
		if len(directive.Tasks) != 1 || directive.Tasks[0].RetryPrompt != "Retry: {{.ErrorTrace}}" {
			t.Errorf("Expected cloned task with RetryPrompt, got %+v", directive.Tasks)
		}
		if orig[0].RetryPrompt != "" {
			t.Errorf("Expected caller InitialTasks slice not to be mutated in-place")
		}
	})

	t.Run("Missing Tasks -> Error", func(t *testing.T) {
		directive := flow.Next(flows.FlowState{InitialTasks: nil})
		if directive.Action != flows.ActionError {
			t.Errorf("Expected ActionError, got %s", directive.Action)
		}
	})

	t.Run("Direct Single-Agent Mode Skips Strategy Gate And Routes Straight To Manual Review", func(t *testing.T) {
		state := flows.FlowState{
			ExecutionMode: flows.ExecutionModeDirect,
			InitialTasks:  []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Write tales"}},
			Candidates:    []flows.Candidate{{ID: "cand-direct-1", AgentID: "agent-1", Passed: true}},
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionManualReview {
			t.Fatalf("Expected ActionManualReview for direct mode, got %s", directive.Action)
		}

		implicitDirect := flow.Next(flows.FlowState{
			InitialTasks: []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Write tales"}},
			Candidates:   []flows.Candidate{{ID: "cand-direct-1", AgentID: "agent-1", Passed: true}},
		})
		if implicitDirect.Action != flows.ActionManualReview {
			t.Errorf("Expected implicit single-agent FanOut to skip Strategy Gate, got %s", implicitDirect.Action)
		}
	})

	t.Run("Collaborative Mode Mechanically Assembles Disjoint Candidates Then Routes To Manual Review", func(t *testing.T) {
		state := flows.FlowState{
			ExecutionMode: flows.ExecutionModeCollaborative,
			InitialTasks: []flows.SubAgentTask{
				{AgentID: "agent-1", TargetFiles: []string{"docs/a.md"}},
				{AgentID: "agent-2", TargetFiles: []string{"docs/b.md"}},
			},
			Candidates: []flows.Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}

		step1 := flow.Next(state)
		if step1.Action != flows.ActionResolve || step1.Resolution == nil {
			t.Fatalf("Expected mechanical ActionResolve assembly step, got %+v", step1)
		}
		if !step1.Resolution.AssembleNewBranch || step1.Resolution.Accept || !step1.Resolution.FinalizeRest {
			t.Errorf("Expected AssembleNewBranch=true, Accept=false, FinalizeRest=true, got %+v", step1.Resolution)
		}
		if len(step1.Resolution.CandidateIDs) != 2 || step1.Resolution.CandidateIDs[0] != "cand-1" || step1.Resolution.CandidateIDs[1] != "cand-2" {
			t.Errorf("Unexpected CandidateIDs in collaborative assembly: %v", step1.Resolution.CandidateIDs)
		}

		state.CollaborativeAssembled = true
		state.Candidates = []flows.Candidate{{ID: "cand-collab-combined", AgentID: "collaborative", Passed: true}}
		step2 := flow.Next(state)
		if step2.Action != flows.ActionManualReview {
			t.Errorf("Expected ActionManualReview after collaborative assembly, got %s", step2.Action)
		}
	})

	t.Run("User Chose Merge Strategy -> Mechanically Assembles Candidates And Respects AutoAccept", func(t *testing.T) {
		state := flows.FlowState{
			UserStrategy: flows.StrategyMerge,
			AutoAccept:   false,
			Candidates: []flows.Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}
		step1 := flow.Next(state)
		if step1.Action != flows.ActionResolve || step1.Resolution == nil || !step1.Resolution.AssembleNewBranch || step1.Resolution.Accept {
			t.Fatalf("Expected StrategyMerge (AutoAccept=false) to assemble onto staging branch for review, got %+v", step1)
		}

		state.CollaborativeAssembled = true
		state.Candidates = []flows.Candidate{{ID: "cand-merged", Passed: true}}
		step2 := flow.Next(state)
		if step2.Action != flows.ActionManualReview {
			t.Errorf("Expected ActionManualReview after StrategyMerge assembly when AutoAccept=false, got %s", step2.Action)
		}

		autoState := flows.FlowState{
			UserStrategy: flows.StrategyMerge,
			AutoAccept:   true,
			Candidates: []flows.Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}
		autoStep := flow.Next(autoState)
		if autoStep.Action != flows.ActionResolve || autoStep.Resolution == nil || !autoStep.Resolution.AssembleNewBranch || !autoStep.Resolution.Accept {
			t.Errorf("Expected StrategyMerge (AutoAccept=true) to assemble and accept onto base branch, got %+v", autoStep)
		}
	})

	t.Run("Agents Finished Successfully -> Request Strategy", func(t *testing.T) {
		state := flows.FlowState{
			Candidates: []flows.Candidate{{ID: "cand-1", Passed: true}},
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy, got %s", directive.Action)
		}
	})

	t.Run("AutoChallengeBeforeReview Runs ActionChallenge Before RequestStrategy", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:                []flows.Candidate{{ID: "cand-1", Passed: true}},
			AutoChallengeBeforeReview: true,
			ChallengeRetention:        "ephemeral",
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionChallenge || directive.Challenge == nil || directive.Challenge.Retention != "ephemeral" {
			t.Fatalf("Expected ActionChallenge with ephemeral retention, got %+v", directive)
		}

		state.ChallengeDone = true
		nextDir := flow.Next(state)
		if nextDir.Action != flows.ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy after ChallengeDone, got %s", nextDir.Action)
		}
	})

	t.Run("On-Demand StrategyChallenge Emits ActionChallenge", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:   []flows.Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: flows.StrategyChallenge,
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionChallenge {
			t.Errorf("Expected ActionChallenge for StrategyChallenge, got %s", directive.Action)
		}
	})

	t.Run("All Deliverable Branches Failed Verification -> Still Requests Strategy For User Review/Accept", func(t *testing.T) {
		state := flows.FlowState{
			Candidates: []flows.Candidate{
				{ID: "cand-1", Passed: false, Trace: "go.mod version mismatch"},
				{ID: "cand-2", Passed: false, Trace: "test failed"},
			},
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy so user can review/accept failed candidates, got %s", directive.Action)
		}
	})

	t.Run("User Chose Assisted Review -> Runs Milestone Summary Then Manual Review", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:     []flows.Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy:   flows.StrategyReview,
			CompletedSteps: map[string]bool{},
		}
		step1 := flow.Next(state)
		if step1.Action != flows.ActionRunLLM || step1.StepID != "assisted_review" || step1.Cognition == nil {
			t.Fatalf("Expected assisted_review LLM step, got %+v", step1)
		}
		if !strings.Contains(step1.Cognition.Prompt, "candidate/cand-1") {
			t.Errorf("Expected rendered ReviewPrompt with candidate branch ref, got %q", step1.Cognition.Prompt)
		}

		state.CompletedSteps["assisted_review"] = true
		step2 := flow.Next(state)
		if step2.Action != flows.ActionManualReview {
			t.Errorf("Expected ActionManualReview after assisted_review completes, got %s", step2.Action)
		}
	})

	t.Run("User Chose Manual Strategy -> Manual Review -> Finish", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:   []flows.Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: flows.StrategyManual,
		}
		if dir := flow.Next(state); dir.Action != flows.ActionManualReview {
			t.Errorf("Expected ActionManualReview, got %s", dir.Action)
		}
		state.ResolutionDone = true
		if dir := flow.Next(state); dir.Action != flows.ActionFinish {
			t.Errorf("Expected ActionFinish after manual review resolution, got %s", dir.Action)
		}
	})

	t.Run("User Chose Skip Strategy -> Finish", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:   []flows.Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: flows.StrategySkip,
		}
		if dir := flow.Next(state); dir.Action != flows.ActionFinish {
			t.Errorf("Expected ActionFinish, got %s", dir.Action)
		}
	})

	t.Run("User Chose Refine Strategy -> Synthesize -> Finish Without Re-Refining", func(t *testing.T) {
		state := flows.FlowState{
			Candidates:   []flows.Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: flows.StrategyRefine,
		}
		directive := flow.Next(state)
		if directive.Action != flows.ActionSynthesize {
			t.Errorf("Expected ActionSynthesize, got %s", directive.Action)
		}
		if len(directive.Tasks) != 1 || directive.Tasks[0].Instruction != "Synthesize this" {
			t.Errorf("Expected RefinePrompt in task instruction")
		}

		state.SynthesisDone = true
		state.ResolutionDone = true
		state.LastStep = &flows.StepResult{Text: "Refined solution synthesized and accepted."}
		done := flow.Next(state)
		if done.Action != flows.ActionFinish || done.Summary != "Refined solution synthesized and accepted." {
			t.Errorf("Unexpected finish directive after synthesis: %+v", done)
		}
	})
}

func TestFanOutFlow_ZeroDeliverableCandidatesAutoRetriesOnceThenEscalatesToNodeRecoveryGate(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flow := flows.NewFanOutFlow(logger, flows.FanOutConfig{
		RetryPrompt: "Retry: {{.ErrorTrace}}",
	})

	attempts := 0
	gatePrompts := 0
	userChoseRetryOnce := false

	workersExec := &stubStepExecutor{
		action: flows.ActionSpawnAgents,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			attempts++
			if attempts <= 2 {
				return flows.StepOutcome{
					Candidates:   nil,
					FailureTrace: "Error 429: RESOURCE_EXHAUSTED",
				}, nil
			}
			if !strings.Contains(dir.Tasks[0].Instruction, "Budget topped up") {
				t.Errorf("expected recovery guidance appended on manual retry, got %q", dir.Tasks[0].Instruction)
			}
			return flows.StepOutcome{
				Candidates: []flows.Candidate{{ID: "cand-ur3", AgentID: "agent-1", Passed: true}},
			}, nil
		},
	}

	gateExec := &stubStepExecutor{
		action: flows.ActionGate,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
			if dir.Gate == nil || dir.Gate.Kind != flows.GateKindNodeRecovery {
				t.Fatalf("expected GateKindNodeRecovery, got %+v", dir.Gate)
			}
			gatePrompts++
			if !userChoseRetryOnce {
				userChoseRetryOnce = true
				return flows.StepOutcome{
					Recovery: &flows.NodeRecoveryDecision{
						Action:   flows.RecoveryRetry,
						Guidance: "Budget topped up",
					},
				}, nil
			}
			return flows.StepOutcome{
				Recovery: &flows.NodeRecoveryDecision{Action: flows.RecoverySkip},
			}, nil
		},
	}

	manualReviewExec := &stubStepExecutor{
		action: flows.ActionManualReview,
		execFn: func(_ context.Context, _ *flows.ExecutionContext, _ flows.FlowDirective) (flows.StepOutcome, error) {
			return flows.StepOutcome{Resolved: true, Text: "Merged Ur 3 files"}, nil
		},
	}

	runner := flows.NewFlowRunner(logger, nil, workersExec, gateExec, manualReviewExec)
	res, err := runner.Run(context.Background(), flow, &flows.ExecutionContext{}, flows.FlowState{
		ExecutionMode: flows.ExecutionModeDirect,
		InitialTasks:  []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Write Ur-Nammu"}},
	})
	if err != nil {
		t.Fatalf("FlowRunner failed: %v", err)
	}
	if attempts != 3 {
		t.Errorf("expected 3 spawn attempts (1 initial + 1 silent auto-retry + 1 user-confirmed retry), got %d", attempts)
	}
	if gatePrompts != 1 {
		t.Errorf("expected user to be prompted ONLY once after auto-retry failed, got %d", gatePrompts)
	}
	if !res.State.ResolutionDone {
		t.Errorf("expected flow to resolve cleanly on 3rd attempt")
	}
}
