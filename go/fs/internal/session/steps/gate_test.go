package steps_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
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

type epicSpyGatekeeper struct {
	*spyGatekeeper
	tunedAgentCount     int
	recoveryDecision    flows.NodeRecoveryDecision
	phaseDecision       flows.PhaseGateDecision
	capturedAutoSeconds int
}

func (g *epicSpyGatekeeper) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	cp := plan.Clone()
	if cp != nil && len(cp.Packages) > 0 && g.tunedAgentCount > 0 {
		cp.Packages[0].AgentCount = g.tunedAgentCount
	}
	return g.transitionAccept, cp, "Tuned plan"
}

func (g *epicSpyGatekeeper) RecoverEpicNodes(failedPackages []flows.WorkPackage, prompt string) flows.NodeRecoveryDecision {
	return g.recoveryDecision
}

func (g *epicSpyGatekeeper) AwaitPhaseGate(req flows.PhaseGateRequest, autoContinueSeconds int) flows.PhaseGateDecision {
	g.capturedAutoSeconds = autoContinueSeconds
	return g.phaseDecision
}

type midGateInspectingGatekeeper struct {
	*spyGatekeeper
	onReviewRoster func()
}

func (g *midGateInspectingGatekeeper) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	if g.onReviewRoster != nil {
		g.onReviewRoster()
	}
	return g.spyGatekeeper.ReviewCandidateRoster(prompt, options)
}

func TestGateStep_StrategyCanMergeAndMultiBranchRosterMergeOnGoGitEngine(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcMgr.GetService("concept")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-multi-merge",
		ProjectID: "concept",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	for _, seed := range []struct {
		id   string
		path string
		body string
	}{
		{"cand-hymn-1", "docs/hymns/part-1.md", "# Part 1\n"},
		{"cand-hymn-2", "docs/hymns/part-2.md", "# Part 2\n"},
		{"cand-hymn-3", "docs/hymns/part-3.md", "# Part 3\n"},
	} {
		sb, sbErr := svc.SpawnSandbox(ctx, parentAddr.ChatID, seed.id)
		if sbErr != nil {
			t.Fatalf("SpawnSandbox(%s) failed: %v", seed.id, sbErr)
		}
		_ = sb.WriteFile(ctx, seed.path, []byte(seed.body))
		_ = sb.ApplyDraft(ctx, "docs: "+seed.id)
		_ = sb.DeliverForReview(ctx)
		_ = sb.TearDown(ctx)
	}

	cands := []flows.Candidate{
		{ID: "cand-hymn-1", AgentID: "agent-1", Passed: true, Files: map[string]string{"docs/hymns/part-1.md": "# Part 1\n"}},
		{ID: "cand-hymn-2", AgentID: "agent-2", Passed: true, Files: map[string]string{"docs/hymns/part-2.md": "# Part 2\n"}},
		{ID: "cand-hymn-3", AgentID: "agent-3", Passed: true, Files: map[string]string{"docs/hymns/part-3.md": "# Part 3\n"}},
	}

	// 1. Strategy Gate advertises canMerge=true when 2+ candidates touch disjoint files
	stratSpy := &spyGatekeeper{strategy: flows.StrategyMerge, autoAccept: false}
	stratStep := steps.NewGateStepWithService(logger, flows.ActionRequestStrategy, nil, nil, svc, nil, nil, nil, stratSpy)
	stratOut, err := stratStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		State:         flows.FlowState{Candidates: cands},
	}, flows.FlowDirective{StepID: "strat", Action: flows.ActionRequestStrategy})
	if err != nil {
		t.Fatalf("GateStep(Strategy canMerge) failed: %v", err)
	}
	if !stratSpy.lastCanMerge || stratOut.Strategy != flows.StrategyMerge {
		t.Fatalf("expected canMerge=true and StrategyMerge, got canMerge=%v out=%+v", stratSpy.lastCanMerge, stratOut)
	}

	// 2. Manual Review merges 2 selected disjoint branches onto main and rejects unselected 3rd branch
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	for _, c := range cands {
		tracker.RegisterCandidate(c)
	}

	reviewSpy := &spyGatekeeper{
		candidateAccept:  true,
		selectedBranches: []string{"candidate/cand-hymn-1", "candidate/cand-hymn-2"},
		candidateReason:  "Merge Part 1 and Part 2 together",
	}
	reviewStep := steps.NewGateStepWithService(logger, flows.ActionManualReview, nil, nil, svc, tracker, nil, nil, reviewSpy)
	revOut, err := reviewStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		State:         flows.FlowState{Candidates: cands},
	}, flows.FlowDirective{StepID: "manual", Action: flows.ActionManualReview})
	if err != nil {
		t.Fatalf("GateStep(Multi-branch ManualReview) failed: %v", err)
	}
	if !revOut.Resolved || revOut.Text != "Accepted 2 candidate branch(es) via manual review." {
		t.Errorf("unexpected multi-branch review outcome: %+v", revOut)
	}

	wbDir := svc.WorkbenchDirectory("concept")
	if _, err := os.Stat(filepath.Join(wbDir, "docs", "hymns", "part-1.md")); err != nil {
		t.Errorf("expected part-1.md merged onto main: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "docs", "hymns", "part-2.md")); err != nil {
		t.Errorf("expected part-2.md merged onto main: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "docs", "hymns", "part-3.md")); !os.IsNotExist(err) {
		t.Errorf("expected unselected part-3.md NOT to land on main")
	}
}

func TestGateStep_StrategyApprovalCandidateReviewAndEpicGates(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	versioner := &ctMockVersioner{}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return versioner }, graphDB)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-gate",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-gate",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Gate test"}, nil)

	t.Run("Strategy Gate Records Options Node And Keeps Lifecycle Running While Blocked", func(t *testing.T) {
		spy := &spyGatekeeper{strategy: flows.StrategyRefine, autoAccept: true}
		step := steps.NewGateStep(flows.ActionRequestStrategy, nil, nil, diamond, nil, spy)

		out, err := step.Execute(ctx, &flows.ExecutionContext{
			State: flows.FlowState{
				LastJoinNodeID: uuid.NewV7(),
				Candidates:     []flows.Candidate{{ID: "cand-strat-1", Passed: true}},
			},
		}, flows.FlowDirective{
			StepID: "strategy-step",
			Action: flows.ActionRequestStrategy,
		})
		if err != nil {
			t.Fatalf("GateStep(Strategy) failed: %v", err)
		}
		if out.Strategy != flows.StrategyRefine || !out.AutoAccept || out.OptionsID == uuid.Nil() {
			t.Errorf("unexpected strategy outcome: %+v", out)
		}

		optNodes, err := graphDB.GetNodes(ctx, parentAddr, []string{out.OptionsID.String()})
		if err != nil || len(optNodes) != 1 {
			t.Fatalf("GetNodes(optionsID) failed: %v", err)
		}
		if optNodes[0].Metadata["gate_kind"] != string(flows.GateKindStrategy) ||
			optNodes[0].Metadata["candidate_ids"] != "cand-strat-1" {
			t.Errorf("expected strategy gate metadata, got %+v", optNodes[0].Metadata)
		}
	})

	t.Run("Approval Gate Evaluates Plan Confirmation", func(t *testing.T) {
		spy := &spyGatekeeper{transitionAccept: false}
		step := steps.NewGateStep(flows.ActionGate, nil, nil, diamond, nil, spy)

		out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
			StepID: "approve-step",
			Action: flows.ActionGate,
			Gate:   &flows.GateSpec{Kind: flows.GateKindApproval, Prompt: "Draft plan"},
		})
		if err != nil {
			t.Fatalf("GateStep(Approval) failed: %v", err)
		}
		if out.Approved == nil || *out.Approved {
			t.Errorf("expected Approved=false when denied, got %+v", out.Approved)
		}
	})

	t.Run("Candidate Roster Review Stays RUNNING While Blocked Preserves Summary In FanOutFlow And Strips Diffs", func(t *testing.T) {
		tracker := candidate.NewCandidateTracker(svc, parentAddr)
		cand1 := flows.Candidate{ID: "cand-manual-1", AgentID: "agent-1", Passed: true}
		cand2 := flows.Candidate{ID: "cand-manual-2", AgentID: "agent-2", Passed: true}
		tracker.RegisterCandidate(cand1)
		tracker.RegisterCandidate(cand2)

		var midGateStatus flows.FlowStatus
		var midGateSummary string

		baseSpy := &spyGatekeeper{
			selectedBranch:  "candidate/cand-manual-2",
			candidateAccept: true,
			candidateReason: "Prefer agent-2 approach",
		}
		inspectingGK := &midGateInspectingGatekeeper{
			spyGatekeeper: baseSpy,
			onReviewRoster: func() {
				nodes, getErr := graphDB.GetNodes(ctx, parentAddr, []string{flowID.String()})
				if getErr != nil || len(nodes) != 1 {
					return
				}
				var st flows.FlowExecutionState
				if json.Unmarshal(nodes[0].MaterializedState, &st) == nil {
					midGateStatus = st.Status
					midGateSummary = st.Summary
				}
			},
		}

		step := steps.NewGateStep(flows.ActionManualReview, nil, tracker, diamond, nil, inspectingGK)

		transientRecord1 := flows.AgentRecord{
			AgentID:     "agent-1",
			CandidateID: "cand-manual-1",
			Passed:      true,
			Instruction: "Approach 1",
			BaseRef:     "main",
			TargetRef:   "candidate/cand-manual-1",
		}
		transientRecord2 := flows.AgentRecord{
			AgentID:     "agent-2",
			CandidateID: "cand-manual-2",
			Passed:      true,
			Instruction: "Implement manual feature",
			RawPayload:  `{"patches":[{"file":"src/secret.go","code":"very large raw payload"}]}`,
			StateDelta:  "diff --git a/src/secret.go b/src/secret.go\n+very large diff blob",
			BaseRef:     "main",
			TargetRef:   "candidate/cand-manual-2",
			Files: []workbench.FileChangeRef{
				{Path: "src/secret.go", Status: "added", Additions: 10, Deletions: 0},
			},
		}

		fanOut := flows.NewFanOutFlow(logger, flows.FanOutConfig{MaxSteps: 5})
		runner := flows.NewFlowRunner(logger, diamond, step)

		runRes, err := runner.Run(ctx, fanOut, &flows.ExecutionContext{
			ParentAddress:       parentAddr,
			FlowAddress:         flowAddr,
			EmitLifecycle:       true,
			DeferLifecycleStart: true,
		}, flows.FlowState{
			UserStrategy:   flows.StrategyManual,
			LastJoinNodeID: uuid.NewV7(),
			Candidates:     []flows.Candidate{cand1, cand2},
			AgentRecords:   []flows.AgentRecord{transientRecord1, transientRecord2},
		})
		if err != nil {
			t.Fatalf("FlowRunner(FanOut ManualReview) failed: %v", err)
		}

		if midGateStatus != flows.FlowStatusRunning || midGateSummary != "Awaiting candidate branch review..." {
			t.Errorf("expected LifecycleNode RUNNING with 'Awaiting candidate branch review...' while blocked at gate, got status=%v summary=%q", midGateStatus, midGateSummary)
		}

		parentTimeline, err := graphDB.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
		if err != nil {
			t.Fatalf("GetSubGraphTimeline failed: %v", err)
		}
		foundReviewGateMeta := false
		for _, n := range parentTimeline {
			if n.Metadata["gate_kind"] == string(flows.GateKindCandidateReview) &&
				n.Metadata["flow_id"] == flowAddr.SubGraph.Name &&
				n.Metadata["candidate_ids"] == "cand-manual-1,cand-manual-2" {
				foundReviewGateMeta = true
				break
			}
		}
		if !foundReviewGateMeta {
			t.Errorf("expected parent timeline to contain manual review gate node with gate_kind, flow_id, and candidate_ids metadata")
		}

		wantSummary := "Accepted 1 candidate branch(es) via manual review."
		if runRes.Summary != wantSummary {
			t.Errorf("expected FlowRunner summary %q, got %q", wantSummary, runRes.Summary)
		}
		if !runRes.State.ResolutionDone {
			t.Errorf("expected ResolutionDone=true")
		}
		if len(baseSpy.lastRoster) != 2 || baseSpy.lastRoster[1].BranchRef != "candidate/cand-manual-2" {
			t.Errorf("expected 2 options presented in roster, got %+v", baseSpy.lastRoster)
		}
		if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-manual-2" {
			t.Errorf("expected only cand-manual-2 to be accepted, got %v", versioner.accepted)
		}
		if _, rejected := versioner.rejected["cand-manual-1"]; !rejected {
			t.Errorf("expected unchosen cand-manual-1 to be rejected, got %+v", versioner.rejected)
		}

		nodes, err := graphDB.GetNodes(ctx, parentAddr, []string{flowID.String()})
		if err != nil || len(nodes) != 1 {
			t.Fatalf("GetNodes(flowID) failed: %v", err)
		}
		rawMat := string(nodes[0].MaterializedState)
		if strings.Contains(rawMat, "very large diff blob") || strings.Contains(rawMat, "very large raw payload") {
			t.Errorf("expected GateStep FlowNode mutation to strip StateDelta and RawPayload, got: %s", rawMat)
		}

		var persistedState flows.FlowExecutionState
		if err := json.Unmarshal(nodes[0].MaterializedState, &persistedState); err != nil {
			t.Fatalf("unmarshal MaterializedState failed: %v", err)
		}
		if persistedState.Status != flows.FlowStatusCompleted || persistedState.Summary != wantSummary {
			t.Errorf("expected persisted LifecycleNode Summary %q (Status=Completed), got status=%v summary=%q", wantSummary, persistedState.Status, persistedState.Summary)
		}
		if len(persistedState.Agents) != 2 ||
			persistedState.Agents[1].StateDelta != "" ||
			persistedState.Agents[1].RawPayload != "" ||
			persistedState.Agents[1].TargetRef != "candidate/cand-manual-2" ||
			len(persistedState.Agents[1].Files) != 1 {
			t.Errorf("expected lean pointer manifest on persisted AgentRecord, got %+v", persistedState.Agents)
		}
	})

	t.Run("Epic Plan Review Gate Tunes WorkPackage AgentCount", func(t *testing.T) {
		epicSpy := &epicSpyGatekeeper{
			spyGatekeeper:   &spyGatekeeper{transitionAccept: true},
			tunedAgentCount: 3,
		}
		gk := gate.NewPolicyGatekeeper(logger, svcManager, svc, nil, nil, epicSpy)
		step := steps.NewGateStep(flows.ActionGate, nil, nil, diamond, nil, gk)

		plan := &flows.EpicGraphPlan{
			Goal: "Refactor store",
			Packages: []flows.WorkPackage{
				{ID: "wp-1", Title: "Core", Instruction: "Write interfaces", AgentCount: 1},
			},
		}

		out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
			StepID: "approve_plan",
			Action: flows.ActionGate,
			Gate:   &flows.GateSpec{Kind: flows.GateKindPlanReview, Plan: plan},
		})
		if err != nil {
			t.Fatalf("GateStep(PlanReview) failed: %v", err)
		}
		if out.Approved == nil || !*out.Approved || out.TunedPlan == nil || out.TunedPlan.Packages[0].AgentCount != 3 {
			t.Errorf("expected tuned AgentCount=3, got %+v", out)
		}
	})

	t.Run("Epic Node Recovery Gate Returns User Recovery Decision", func(t *testing.T) {
		epicSpy := &epicSpyGatekeeper{
			spyGatekeeper: &spyGatekeeper{},
			recoveryDecision: flows.NodeRecoveryDecision{
				Action:   flows.RecoveryRetry,
				Guidance: "Handle nil pointer on empty slice",
			},
		}
		gk := gate.NewPolicyGatekeeper(logger, svcManager, svc, nil, nil, epicSpy)
		step := steps.NewGateStep(flows.ActionGate, nil, nil, diamond, nil, gk)

		out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
			StepID: "recover",
			Action: flows.ActionGate,
			Gate: &flows.GateSpec{
				Kind:           flows.GateKindNodeRecovery,
				FailedPackages: []flows.WorkPackage{{ID: "wp-auth", Status: flows.WorkPackageFailed}},
			},
		})
		if err != nil {
			t.Fatalf("GateStep(NodeRecovery) failed: %v", err)
		}
		if out.Recovery == nil || out.Recovery.Action != flows.RecoveryRetry || out.Recovery.Guidance != "Handle nil pointer on empty slice" {
			t.Errorf("unexpected NodeRecoveryDecision: %+v", out.Recovery)
		}
	})

	t.Run("Guided Phase Continue Gate Resolves Timer Seconds And Appends Steer Prompt On Main", func(t *testing.T) {
		if err := svcManager.UpdateSpaceSettings("golang", func(s *thinkspace.SpaceSettings) {
			s.GuidedAutoContinueSeconds = 180
		}); err != nil {
			t.Fatalf("UpdateSpaceSettings failed: %v", err)
		}

		milestoneID := uuid.NewV7()
		epicSpy := &epicSpyGatekeeper{
			spyGatekeeper: &spyGatekeeper{},
			phaseDecision: flows.PhaseGateDecision{
				Action:   flows.PhaseGateSteer,
				Guidance: "Split helper tests into a dedicated file before Phase 2",
			},
		}
		gk := gate.NewPolicyGatekeeper(logger, svcManager, svc, nil, nil, epicSpy)
		step := steps.NewGateStep(flows.ActionGate, nil, nil, diamond, nil, gk)

		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			State:         flows.FlowState{WaveIndex: 1, LastMilestoneNodeID: milestoneID},
		}, flows.FlowDirective{
			StepID: "phase_gate_1",
			Action: flows.ActionGate,
			Gate: &flows.GateSpec{
				Kind: flows.GateKindPhaseContinue,
				Phase: &flows.PhaseGateRequest{
					PhaseIndex:          1,
					TotalPackages:       3,
					CompletedPackages:   1,
					CompletedPackageIDs: []string{"wp-core"},
					NextPackageIDs:      []string{"wp-auth"},
					Prompt:              "Phase 1 complete. Continue to Phase 2?",
				},
			},
		})
		if err != nil {
			t.Fatalf("GateStep(PhaseContinue) failed: %v", err)
		}
		if epicSpy.capturedAutoSeconds != 180 {
			t.Errorf("expected SpaceSettings GuidedAutoContinueSeconds=180 to pass into AwaitPhaseGate, got %d", epicSpy.capturedAutoSeconds)
		}
		if out.PhaseDecision == nil || out.PhaseDecision.Action != flows.PhaseGateSteer {
			t.Fatalf("expected PhaseGateSteer outcome, got %+v", out.PhaseDecision)
		}

		mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
		if err != nil {
			t.Fatalf("GetSubGraphTimeline failed: %v", err)
		}
		foundSteerPrompt := false
		for _, n := range mainTimeline {
			if n.Type == thinkgraph.EventPrompt && n.Content == "Split helper tests into a dedicated file before Phase 2" && n.Edges["parent_id"] == milestoneID.String() {
				foundSteerPrompt = true
				break
			}
		}
		if !foundSteerPrompt {
			t.Errorf("expected user steering prompt to be persisted on main timeline linked to milestone node %s", milestoneID)
		}
	})
}
