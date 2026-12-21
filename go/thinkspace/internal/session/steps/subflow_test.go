package steps_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"uuid"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubFinishFlow struct{}

func (f *stubFinishFlow) Name() string  { return "EpicFlow" }
func (f *stubFinishFlow) MaxSteps() int { return 2 }
func (f *stubFinishFlow) Next(flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Epic done"}
}

func TestSubFlowStep_CreatesScopedSubGraphAndEvictsOnExit(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()

	versioner := &ctMockVersioner{}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return versioner }, nil)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-subflow",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}
	childFlow := flows.NewFanOutFlow(logger, flows.FanOutConfig{MaxSteps: 5})

	var capturedFlowAddr *thinkgraph.ChatAddress
	step := steps.NewSubFlowStep(logger, sess, svc, nil, func(_, fAddr *thinkgraph.ChatAddress, tr *candidate.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
		capturedFlowAddr = fAddr
		tr.RegisterCandidate(flows.Candidate{ID: "cand-unmerged"})
		return flows.NewFlowRunner(logger, dm,
			&inlineExecutor{action: flows.ActionSpawnAgents, fn: func(context.Context, *flows.ExecutionContext, flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Candidates: []flows.Candidate{{ID: "cand-unmerged", Passed: true}}}, nil
			}},
			&inlineExecutor{action: flows.ActionManualReview, fn: func(context.Context, *flows.ExecutionContext, flows.FlowDirective) (flows.StepOutcome, error) {
				return flows.StepOutcome{Resolved: true}, nil
			}},
		)
	})

	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		TurnID:        uuid.NewV7(),
	}, flows.FlowDirective{
		StepID:  "delegate",
		Action:  flows.ActionSubFlow,
		Summary: "Sub-flow execution",
		SubFlow: childFlow,
		SubFlowState: &flows.FlowState{
			InitialTasks: []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Task"}},
		},
	})
	if err != nil {
		t.Fatalf("SubFlowStep.Execute failed: %v", err)
	}
	if capturedFlowAddr == nil || !thinkgraph.IsFlowSubGraph(capturedFlowAddr.SubGraph.Name) {
		t.Fatalf("expected isolated flow-<uuid> subgraph address, got %+v", capturedFlowAddr)
	}
	if len(sess.evicted) != 1 || sess.evicted[0] != capturedFlowAddr.SubGraph.Name {
		t.Errorf("expected ephemeral flow subgraph to be evicted on exit, got %v", sess.evicted)
	}
	if versioner.rejected["cand-unmerged"] != "Superseded by synthesis" {
		t.Errorf("expected unresolved candidate finalized/rejected on exit, got %+v", versioner.rejected)
	}
	if !out.Resolved {
		t.Errorf("expected direct single-agent child flow resolution to propagate to SubFlowStep outcome")
	}
}

func TestSubFlowStep_CreatesEpicSubGraphWhenPrefixEpicSpecified(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()

	versioner := &ctMockVersioner{}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return versioner }, nil)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-epic-subflow",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	var capturedAddr *thinkgraph.ChatAddress
	step := steps.NewSubFlowStep(logger, sess, svc, nil, func(_, fAddr *thinkgraph.ChatAddress, _ *candidate.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
		capturedAddr = fAddr
		return flows.NewFlowRunner(logger, dm)
	})

	_, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		TurnID:        uuid.NewV7(),
	}, flows.FlowDirective{
		StepID:         "delegate",
		Action:         flows.ActionSubFlow,
		SubGraphPrefix: thinkgraph.PrefixEpic,
		SubFlow:        &stubFinishFlow{},
	})
	if err != nil {
		t.Fatalf("SubFlowStep(PrefixEpic) failed: %v", err)
	}
	if capturedAddr == nil || !thinkgraph.IsEpicSubGraph(capturedAddr.SubGraph.Name) || capturedAddr.GraphID.Prefix != thinkgraph.PrefixEpic {
		t.Fatalf("expected epic-<uuid> subgraph with PrefixEpic, got %+v", capturedAddr)
	}
}

type twoWaveStagingTestFlow struct {
	stopAfterWave1 bool
}

func (f *twoWaveStagingTestFlow) Name() string  { return "GuidedEpicFlow" }
func (f *twoWaveStagingTestFlow) MaxSteps() int { return 15 }

func (f *twoWaveStagingTestFlow) Next(state flows.FlowState) flows.FlowDirective {
	if state.EpicPlan == nil {
		approved := true
		state.PlanApproved = &approved
		return flows.FlowDirective{
			StepID: "wave_0",
			Action: flows.ActionSpawnAgents,
			Plan: &flows.EpicGraphPlan{
				Goal: "Two-wave isolated branch test",
				Packages: []flows.WorkPackage{
					{ID: "wp-1", Title: "Wave 1", Instruction: "Create a.go", TargetFiles: []string{"src/a.go"}, Status: flows.WorkPackagePending},
					{ID: "wp-2", Title: "Wave 2", Instruction: "Create b.go", DependsOn: []string{"wp-1"}, TargetFiles: []string{"src/b.go"}, Status: flows.WorkPackagePending},
				},
			},
			TargetPackageIDs: []string{"wp-1"},
			Tasks:            []flows.SubAgentTask{{AgentID: "wp-1", Instruction: "Create a.go"}},
		}
	}

	if len(state.PendingWaveReviewIDs) > 0 {
		return flows.FlowDirective{
			StepID: "resolve_wave",
			Action: flows.ActionResolve,
			Plan:   state.EpicPlan.Clone(),
			Resolution: &flows.ResolutionSpec{
				CandidateIDs: append([]string(nil), state.PendingWaveReviewIDs...),
				Accept:       true,
				Reason:       "Stage wave onto epic branch",
			},
		}
	}

	if f.stopAfterWave1 && state.WaveIndex == 1 {
		if !state.CompletedSteps["phase_gate_1"] {
			return flows.FlowDirective{
				StepID: "phase_gate_1",
				Action: flows.ActionGate,
				Plan:   state.EpicPlan.Clone(),
				Gate:   &flows.GateSpec{Kind: flows.GateKindPhaseContinue, Prompt: "Continue?"},
			}
		}
		return flows.FlowDirective{
			Action:  flows.ActionFinish,
			Plan:    state.EpicPlan.Clone(),
			Summary: "Stopped after phase 1",
		}
	}

	if !state.EpicPlan.AllTerminal() {
		return flows.FlowDirective{
			StepID:           "wave_1",
			Action:           flows.ActionSpawnAgents,
			Plan:             state.EpicPlan.Clone(),
			TargetPackageIDs: []string{"wp-2"},
			Tasks:            []flows.SubAgentTask{{AgentID: "wp-2", Instruction: "Create b.go"}},
		}
	}

	return flows.FlowDirective{
		Action:  flows.ActionFinish,
		Plan:    state.EpicPlan.Clone(),
		Summary: "All 2 waves staged.",
	}
}

func readMainCommitHash(t *testing.T, wbDir string) plumbing.Hash {
	t.Helper()
	repo, err := git.PlainOpen(wbDir)
	if err != nil {
		t.Fatalf("PlainOpen failed: %v", err)
	}
	ref, err := repo.Reference(plumbing.NewBranchReferenceName("main"), true)
	if err != nil {
		t.Fatalf("Reference(main) failed: %v", err)
	}
	return ref.Hash()
}

func TestSubFlowStep_EpicStagesWavesOffMainAndMergesOnlyOnPositiveFinalDecision(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()

	newEnv := func(t *testing.T) (*thinkspace.Service, *thinkgraph.ChatAddress, string) {
		t.Helper()
		workspaceRoot := t.TempDir()
		graphDB := newInMemoryBadger(t)

		svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
			return gitwb.NewGoGitEngine(repoRoot, true)
		}, graphDB)
		svcMgr.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
			return gitwb.NewGoGitInspector(repoRoot)
		})
		svc := svcMgr.GetService("golang")

		parentAddr := &thinkgraph.ChatAddress{
			ProjectID: "golang",
			ChatID:    "chat-epic-git",
			SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
		}
		if err := svc.InitializeChat(ctx, parentAddr); err != nil {
			t.Fatalf("InitializeChat failed: %v", err)
		}

		wbDir := svc.WorkbenchDirectory("golang")
		if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(wbDir, "src", "seed.go"), []byte("package app\n"), 0644); err != nil {
			t.Fatalf("WriteFile(seed.go) failed: %v", err)
		}
		if _, err := svc.Checkpoint(ctx, parentAddr, "seed main"); err != nil {
			t.Fatalf("Checkpoint failed: %v", err)
		}
		return svc, parentAddr, wbDir
	}

	buildFactory := func(svc *thinkspace.Service, wbDir string, initialMainHash plumbing.Hash, gk gate.Gatekeeper) steps.RunnerFactory {
		return func(pAddr, _ *thinkgraph.ChatAddress, tr *candidate.CandidateTracker, dm *topology.DiamondObserver) *flows.FlowRunner {
			spawnExec := &inlineExecutor{
				action: flows.ActionSpawnAgents,
				fn: func(ctx context.Context, execCtx *flows.ExecutionContext, dir flows.FlowDirective) (flows.StepOutcome, error) {
					if gotHash := readMainCommitHash(t, wbDir); gotHash != initialMainHash {
						t.Errorf("main branch moved prematurely during wave execution: got %s, want %s", gotHash, initialMainHash)
					}
					task := dir.Tasks[0]
					candID := "cand-" + task.AgentID
					sb, err := svc.SpawnSandboxOnBranch(ctx, pAddr.ChatID, execCtx.BaseBranch, candID)
					if err != nil {
						return flows.StepOutcome{}, err
					}
					relFile := "src/a.go"
					if task.AgentID == "wp-2" {
						if _, readErr := sb.ReadFile(ctx, "src/a.go"); readErr != nil {
							t.Errorf("Wave 2 sandbox could not see Wave 1 file on epic staging branch: %v", readErr)
						}
						relFile = "src/b.go"
					}
					_ = sb.WriteFile(ctx, relFile, []byte("package app\n"))
					_ = sb.ApplyDraft(ctx, "feat: "+task.AgentID)
					_ = sb.DeliverForReview(ctx)
					_ = sb.TearDown(ctx)

					cand := flows.Candidate{
						ID:      candID,
						AgentID: task.AgentID,
						Passed:  true,
						Files:   map[string]string{relFile: "package app\n"},
					}
					tr.RegisterCandidate(cand)
					return flows.StepOutcome{Candidates: []flows.Candidate{cand}}, nil
				},
			}

			return flows.NewFlowRunner(
				logger,
				dm,
				spawnExec,
				steps.NewResolutionStepWithService(tr, svc),
				steps.NewGateStep(flows.ActionGate, nil, tr, dm, nil, gk),
				steps.NewGateStep(flows.ActionRequestStrategy, nil, tr, dm, nil, gk),
				steps.NewGateStep(flows.ActionManualReview, nil, tr, dm, nil, gk),
			)
		}
	}

	t.Run("CancelAtFinalResolutionLeavesMainUntouched", func(t *testing.T) {
		svc, parentAddr, wbDir := newEnv(t)
		initialMainHash := readMainCommitHash(t, wbDir)

		gk := &spyGatekeeper{strategy: flows.StrategySkip}
		step := steps.NewSubFlowStep(logger, nil, svc, nil, buildFactory(svc, wbDir, initialMainHash, gk))

		if _, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID:         "delegate",
			Action:         flows.ActionSubFlow,
			SubGraphPrefix: thinkgraph.PrefixEpic,
			Summary:        "Isolated Epic Cancel Test",
			SubFlow:        &twoWaveStagingTestFlow{},
		}); err != nil {
			t.Fatalf("SubFlowStep(Cancel) failed: %v", err)
		}

		if gotHash := readMainCommitHash(t, wbDir); gotHash != initialMainHash {
			t.Errorf("expected main branch SHA unchanged after Cancel, got %s want %s", gotHash, initialMainHash)
		}
		if _, err := os.Stat(filepath.Join(wbDir, "src", "a.go")); !os.IsNotExist(err) {
			t.Errorf("expected src/a.go NOT to exist on main worktree after Cancel")
		}
	})

	t.Run("ManualReviewApprovalAtEndMergesBothWavesOntoMain", func(t *testing.T) {
		svc, parentAddr, wbDir := newEnv(t)
		initialMainHash := readMainCommitHash(t, wbDir)

		gk := &spyGatekeeper{
			strategy:        flows.StrategyManual,
			candidateAccept: true,
			candidateReason: "Ship full epic to main",
		}
		step := steps.NewSubFlowStep(logger, nil, svc, nil, buildFactory(svc, wbDir, initialMainHash, gk))

		if _, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID:         "delegate",
			Action:         flows.ActionSubFlow,
			SubGraphPrefix: thinkgraph.PrefixEpic,
			Summary:        "Isolated Epic Merge Test",
			SubFlow:        &twoWaveStagingTestFlow{},
		}); err != nil {
			t.Fatalf("SubFlowStep(Manual Merge) failed: %v", err)
		}

		if gotHash := readMainCommitHash(t, wbDir); gotHash == initialMainHash {
			t.Errorf("expected main branch SHA to advance after positive Manual Review merge")
		}
		if _, err := os.Stat(filepath.Join(wbDir, "src", "a.go")); err != nil {
			t.Errorf("expected Wave 1 src/a.go on main after final merge: %v", err)
		}
		if _, err := os.Stat(filepath.Join(wbDir, "src", "b.go")); err != nil {
			t.Errorf("expected Wave 2 src/b.go on main after final merge: %v", err)
		}
		if len(gk.lastRoster) != 1 || len(gk.lastRoster[0].Files) != 2 {
			t.Errorf("expected final roster to present 1 squashed Epic candidate with 2 net files, got %+v", gk.lastRoster)
		}
	})

	t.Run("StopAtPhaseGateRestoresMainUntouched", func(t *testing.T) {
		svc, parentAddr, wbDir := newEnv(t)
		initialMainHash := readMainCommitHash(t, wbDir)

		epicGK := &epicSpyGatekeeper{
			spyGatekeeper: &spyGatekeeper{},
			phaseDecision: flows.PhaseGateDecision{Action: flows.PhaseGateStop},
		}
		step := steps.NewSubFlowStep(logger, nil, svc, nil, buildFactory(svc, wbDir, initialMainHash, epicGK))

		if _, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID:         "delegate",
			Action:         flows.ActionSubFlow,
			SubGraphPrefix: thinkgraph.PrefixEpic,
			Summary:        "Isolated Epic Stop Test",
			SubFlow:        &twoWaveStagingTestFlow{stopAfterWave1: true},
		}); err != nil {
			t.Fatalf("SubFlowStep(Stop) failed: %v", err)
		}

		if gotHash := readMainCommitHash(t, wbDir); gotHash != initialMainHash {
			t.Errorf("expected main branch SHA unchanged after PhaseGateStop, got %s want %s", gotHash, initialMainHash)
		}
		if _, err := os.Stat(filepath.Join(wbDir, "src", "a.go")); !os.IsNotExist(err) {
			t.Errorf("expected Wave 1 src/a.go NOT to pollute main worktree after Stop")
		}
	})
}
