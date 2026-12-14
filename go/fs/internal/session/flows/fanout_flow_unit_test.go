package flows

import (
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestFanOutFlow_StateTransitions(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	flow := NewFanOutFlow(logger, FanOutConfig{
		RetryPrompt:  "Retry: {{.ErrorTrace}}",
		ReviewPrompt: "Compare: {{ range .Branches }}{{ .CandidateID }} {{ end }}",
		RefinePrompt: "Synthesize this",
	})

	t.Run("Initial State -> Spawn Agents Without Mutating Caller Slice", func(t *testing.T) {
		orig := []SubAgentTask{{Instruction: "task 1"}}
		state := FlowState{
			InitialTasks: orig,
		}
		directive := flow.Next(state)
		if directive.Action != ActionSpawnAgents {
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
		directive := flow.Next(FlowState{InitialTasks: nil})
		if directive.Action != ActionError {
			t.Errorf("Expected ActionError, got %s", directive.Action)
		}
	})

	t.Run("Direct Single-Agent Mode Skips Strategy Gate And Routes Straight To Manual Review", func(t *testing.T) {
		state := FlowState{
			ExecutionMode: ExecutionModeDirect,
			InitialTasks:  []SubAgentTask{{AgentID: "agent-1", Instruction: "Write tales"}},
			Candidates:    []Candidate{{ID: "cand-direct-1", AgentID: "agent-1", Passed: true}},
		}
		directive := flow.Next(state)
		if directive.Action != ActionManualReview {
			t.Fatalf("Expected ActionManualReview for direct mode, got %s", directive.Action)
		}

		implicitDirect := flow.Next(FlowState{
			InitialTasks: []SubAgentTask{{AgentID: "agent-1", Instruction: "Write tales"}},
			Candidates:   []Candidate{{ID: "cand-direct-1", AgentID: "agent-1", Passed: true}},
		})
		if implicitDirect.Action != ActionManualReview {
			t.Errorf("Expected implicit single-agent FanOut to skip Strategy Gate, got %s", implicitDirect.Action)
		}
	})

	t.Run("Collaborative Mode Mechanically Assembles Disjoint Candidates Then Routes To Manual Review", func(t *testing.T) {
		state := FlowState{
			ExecutionMode: ExecutionModeCollaborative,
			InitialTasks: []SubAgentTask{
				{AgentID: "agent-1", TargetFiles: []string{"docs/a.md"}},
				{AgentID: "agent-2", TargetFiles: []string{"docs/b.md"}},
			},
			Candidates: []Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}

		step1 := flow.Next(state)
		if step1.Action != ActionResolve || step1.Resolution == nil {
			t.Fatalf("Expected mechanical ActionResolve assembly step, got %+v", step1)
		}
		if !step1.Resolution.AssembleNewBranch || step1.Resolution.Accept || !step1.Resolution.FinalizeRest {
			t.Errorf("Expected AssembleNewBranch=true, Accept=false, FinalizeRest=true, got %+v", step1.Resolution)
		}
		if len(step1.Resolution.CandidateIDs) != 2 || step1.Resolution.CandidateIDs[0] != "cand-1" || step1.Resolution.CandidateIDs[1] != "cand-2" {
			t.Errorf("Unexpected CandidateIDs in collaborative assembly: %v", step1.Resolution.CandidateIDs)
		}

		state.CollaborativeAssembled = true
		state.Candidates = []Candidate{{ID: "cand-collab-combined", AgentID: "collaborative", Passed: true}}
		step2 := flow.Next(state)
		if step2.Action != ActionManualReview {
			t.Errorf("Expected ActionManualReview after collaborative assembly, got %s", step2.Action)
		}
	})

	t.Run("User Chose Merge Strategy -> Mechanically Assembles Candidates And Respects AutoAccept", func(t *testing.T) {
		state := FlowState{
			UserStrategy: StrategyMerge,
			AutoAccept:   false,
			Candidates: []Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}
		step1 := flow.Next(state)
		if step1.Action != ActionResolve || step1.Resolution == nil || !step1.Resolution.AssembleNewBranch || step1.Resolution.Accept {
			t.Fatalf("Expected StrategyMerge (AutoAccept=false) to assemble onto staging branch for review, got %+v", step1)
		}

		state.CollaborativeAssembled = true
		state.Candidates = []Candidate{{ID: "cand-merged", Passed: true}}
		step2 := flow.Next(state)
		if step2.Action != ActionManualReview {
			t.Errorf("Expected ActionManualReview after StrategyMerge assembly when AutoAccept=false, got %s", step2.Action)
		}

		autoState := FlowState{
			UserStrategy: StrategyMerge,
			AutoAccept:   true,
			Candidates: []Candidate{
				{ID: "cand-1", AgentID: "agent-1", Passed: true},
				{ID: "cand-2", AgentID: "agent-2", Passed: true},
			},
		}
		autoStep := flow.Next(autoState)
		if autoStep.Action != ActionResolve || autoStep.Resolution == nil || !autoStep.Resolution.AssembleNewBranch || !autoStep.Resolution.Accept {
			t.Errorf("Expected StrategyMerge (AutoAccept=true) to assemble and accept onto base branch, got %+v", autoStep)
		}
	})

	t.Run("Agents Finished Successfully -> Request Strategy", func(t *testing.T) {
		state := FlowState{
			Candidates: []Candidate{{ID: "cand-1", Passed: true}},
		}
		directive := flow.Next(state)
		if directive.Action != ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy, got %s", directive.Action)
		}
	})

	t.Run("AutoChallengeBeforeReview Runs ActionChallenge Before RequestStrategy", func(t *testing.T) {
		state := FlowState{
			Candidates:                []Candidate{{ID: "cand-1", Passed: true}},
			AutoChallengeBeforeReview: true,
			ChallengeRetention:        "ephemeral",
		}
		directive := flow.Next(state)
		if directive.Action != ActionChallenge || directive.Challenge == nil || directive.Challenge.Retention != "ephemeral" {
			t.Fatalf("Expected ActionChallenge with ephemeral retention, got %+v", directive)
		}

		state.ChallengeDone = true
		nextDir := flow.Next(state)
		if nextDir.Action != ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy after ChallengeDone, got %s", nextDir.Action)
		}
	})

	t.Run("On-Demand StrategyChallenge Emits ActionChallenge", func(t *testing.T) {
		state := FlowState{
			Candidates:   []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: StrategyChallenge,
		}
		directive := flow.Next(state)
		if directive.Action != ActionChallenge {
			t.Errorf("Expected ActionChallenge for StrategyChallenge, got %s", directive.Action)
		}
	})

	t.Run("All Agents Failed -> Still Requests Strategy For User Review/Accept", func(t *testing.T) {
		state := FlowState{
			Candidates: []Candidate{
				{ID: "cand-1", Passed: false, Trace: "go.mod version mismatch"},
				{ID: "cand-2", Passed: false, Trace: "test failed"},
			},
		}
		directive := flow.Next(state)
		if directive.Action != ActionRequestStrategy {
			t.Errorf("Expected ActionRequestStrategy so user can review/accept failed candidates, got %s", directive.Action)
		}
	})

	t.Run("User Chose Assisted Review -> Runs Milestone Summary Then Manual Review", func(t *testing.T) {
		state := FlowState{
			Candidates:     []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy:   StrategyReview,
			CompletedSteps: map[string]bool{},
		}
		step1 := flow.Next(state)
		if step1.Action != ActionRunLLM || step1.StepID != "assisted_review" || step1.Cognition == nil {
			t.Fatalf("Expected assisted_review LLM step, got %+v", step1)
		}
		if !strings.Contains(step1.Cognition.Prompt, "candidate/cand-1") {
			t.Errorf("Expected rendered ReviewPrompt with candidate branch ref, got %q", step1.Cognition.Prompt)
		}

		state.CompletedSteps["assisted_review"] = true
		step2 := flow.Next(state)
		if step2.Action != ActionManualReview {
			t.Errorf("Expected ActionManualReview after assisted_review completes, got %s", step2.Action)
		}
	})

	t.Run("User Chose Manual Strategy -> Manual Review", func(t *testing.T) {
		state := FlowState{
			Candidates:   []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: StrategyManual,
		}
		directive := flow.Next(state)
		if directive.Action != ActionManualReview {
			t.Errorf("Expected ActionManualReview, got %s", directive.Action)
		}
	})

	t.Run("Manual Review Completed -> Finish", func(t *testing.T) {
		state := FlowState{
			Candidates:     []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy:   StrategyManual,
			ResolutionDone: true,
		}
		directive := flow.Next(state)
		if directive.Action != ActionFinish {
			t.Errorf("Expected ActionFinish after manual review resolution, got %s", directive.Action)
		}
	})

	t.Run("User Chose Skip Strategy -> Finish", func(t *testing.T) {
		state := FlowState{
			Candidates:   []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: StrategySkip,
		}
		directive := flow.Next(state)
		if directive.Action != ActionFinish {
			t.Errorf("Expected ActionFinish, got %s", directive.Action)
		}
	})

	t.Run("User Chose Refine Strategy -> Synthesize", func(t *testing.T) {
		state := FlowState{
			Candidates:   []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy: StrategyRefine,
		}
		directive := flow.Next(state)
		if directive.Action != ActionSynthesize {
			t.Errorf("Expected ActionSynthesize, got %s", directive.Action)
		}
		if len(directive.Tasks) != 1 || directive.Tasks[0].Instruction != "Synthesize this" {
			t.Errorf("Expected RefinePrompt in task instruction")
		}
	})

	t.Run("Synthesis Completed -> Finish Without Re-Refining", func(t *testing.T) {
		state := FlowState{
			Candidates:     []Candidate{{ID: "cand-1", Passed: true}},
			UserStrategy:   StrategyRefine,
			SynthesisDone:  true,
			ResolutionDone: true,
			LastStep:       &StepResult{Text: "Refined solution synthesized and accepted."},
		}
		directive := flow.Next(state)
		if directive.Action != ActionFinish {
			t.Fatalf("Expected ActionFinish after synthesis resolution, got %s", directive.Action)
		}
		if directive.Summary != "Refined solution synthesized and accepted." {
			t.Errorf("Expected summary from LastStep, got %q", directive.Summary)
		}
	})
}
