package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type orphanTestGatekeeper struct {
	selection  gate.CandidateReviewSelection
	lastRoster []gate.CandidateReviewOption
}

func (g *orphanTestGatekeeper) ConfirmTransition(string, string) bool { return false }
func (g *orphanTestGatekeeper) ReviewContext(gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: true}
}
func (g *orphanTestGatekeeper) ChooseNextStep() (flows.FlowStrategy, bool) {
	return flows.StrategyManual, false
}
func (g *orphanTestGatekeeper) ReviewCandidateRoster(_ string, opts []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	g.lastRoster = append([]gate.CandidateReviewOption(nil), opts...)
	return g.selection
}

func setupOrphanRecovererEnv(t *testing.T) (
	*session.OrphanRecoverer,
	*thinkspace.Service,
	*db.BadgerGraph,
	*thinkgraph.ChatAddress,
	*topology.Broadcaster,
) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-orphan-unit"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svcMgr.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})
	svc := svcMgr.GetService(spaceID)

	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	recoverer := session.NewOrphanRecoverer(logger, spaceID, chatID, svc, broadcaster)
	return recoverer, svc, graphDB, mainAddr, broadcaster
}

func seedLiveCandidateBranch(t *testing.T, svc *thinkspace.Service, chatID, candID, relPath, content string) {
	t.Helper()
	ctx := context.Background()
	sb, err := svc.SpawnSandbox(ctx, chatID, candID)
	if err != nil {
		t.Fatalf("SpawnSandbox(%s) failed: %v", candID, err)
	}
	if err := sb.WriteFile(ctx, relPath, []byte(content)); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sb.ApplyDraft(ctx, "feat: "+candID); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	_ = sb.TearDown(ctx)
}

func TestOrphanRecoverer_Find_RecoversPrematurelyCompletedLegacyFlowUntilBranchResolved(t *testing.T) {
	ctx := context.Background()
	recoverer, svc, graphDB, mainAddr, broadcaster := setupOrphanRecovererEnv(t)

	flowUUID := uuid.NewV7()
	flowName := thinkgraph.FlowSubGraphName(flowUUID)
	candID := mainAddr.ChatID + "-" + flowName + "-agent-1"
	seedLiveCandidateBranch(t, svc, mainAddr.ChatID, candID, "docs/legacy.md", "# Legacy Shuruppak\n")

	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: mainAddr.ProjectID,
		ChatID:    mainAddr.ChatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    flowName,
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowUUID},
		},
	}

	diamond := topology.NewDiamondObserver(nil, broadcaster, mainAddr, flowAddr, flowUUID)
	if err := diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      flowName,
		SpaceID:     mainAddr.ProjectID,
		FlowSummary: "Legacy Shuruppak flow",
	}, nil); err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}
	if err := diamond.LifecycleNode().Complete(ctx, "Flow completed.", []flows.AgentRecord{
		{AgentID: "agent-1", CandidateID: candID, Passed: true},
	}, nil); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}

	timeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}

	orphan, ok := recoverer.Find(ctx, timeline)
	if !ok || orphan == nil || len(orphan.Candidates) != 1 || orphan.Candidates[0].ID != candID {
		t.Fatalf("expected live Git candidate branch %s to be recovered even on legacy COMPLETED node, got ok=%v orphan=%+v", candID, ok, orphan)
	}

	if err := svc.ResolveCandidate(ctx, mainAddr, candID, true, "Merged"); err != nil {
		t.Fatalf("ResolveCandidate failed: %v", err)
	}
	if _, stillFound := recoverer.Find(ctx, timeline); stillFound {
		t.Errorf("expected Find to return false once Git candidate branch is resolved")
	}
}

func TestOrphanRecoverer_AutoArchivesAlreadyLandedBranchAndRebasesDisjointDivergedCandidate(t *testing.T) {
	ctx := context.Background()
	recoverer, svc, graphDB, mainAddr, broadcaster := setupOrphanRecovererEnv(t)

	epicUUID := uuid.NewV7()
	epicName := thinkgraph.EpicSubGraphName(epicUUID)
	wp1Cand := mainAddr.ChatID + "-" + epicName + "-wp-1"
	wp2Cand := mainAddr.ChatID + "-" + epicName + "-wp-2"
	wp3Cand := mainAddr.ChatID + "-" + epicName + "-wp-3"

	// All 3 work packages branch off initial main before any of them merge!
	seedLiveCandidateBranch(t, svc, mainAddr.ChatID, wp1Cand, "docs/temple-hymns/part-1.md", "# Part 1 Hymns 1-14\n")
	seedLiveCandidateBranch(t, svc, mainAddr.ChatID, wp2Cand, "docs/temple-hymns/part-2.md", "# Part 2 Hymns 15-28\n")
	seedLiveCandidateBranch(t, svc, mainAddr.ChatID, wp3Cand, "docs/temple-hymns/part-3.md", "# Part 3 Hymns 29-42\n")

	// Simulate Part 2 landing on main via fast-forward (advancing main ahead of wp1Cand and wp3Cand!)
	if err := svc.ResolveCandidate(ctx, mainAddr, wp2Cand, true, "Merged Part 2"); err != nil {
		t.Fatalf("ResolveCandidate(wp2) failed: %v", err)
	}
	// Also write Part 3 directly onto main via Checkpoint (so wp3Cand's exact content is ALREADY on main, while branch candidate/wp3Cand leaked!)
	wbDir := svc.WorkbenchDirectory(mainAddr.ProjectID)
	if err := os.MkdirAll(filepath.Join(wbDir, "docs", "temple-hymns"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "docs", "temple-hymns", "part-3.md"), []byte("# Part 3 Hymns 29-42\n"), 0644); err != nil {
		t.Fatalf("WriteFile(part-3) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, mainAddr, "feat: land part 3"); err != nil {
		t.Fatalf("Checkpoint(part-3) failed: %v", err)
	}

	epicAddr := &thinkgraph.ChatAddress{
		ProjectID: mainAddr.ProjectID,
		ChatID:    mainAddr.ChatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    epicName,
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixEpic, UUID: epicUUID},
		},
	}
	diamond := topology.NewDiamondObserver(nil, broadcaster, mainAddr, epicAddr, epicUUID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      epicName,
		SpaceID:     mainAddr.ProjectID,
		FlowSummary: "Enheduanna Temple Hymns",
	}, nil)
	_ = diamond.LifecycleNode().SetRunning(ctx, "Running waves...", nil, nil)

	timeline, _ := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)

	// 1. Find() must auto-archive wp3Cand (already identical on main!) and surface ONLY wp1Cand!
	orphan, ok := recoverer.Find(ctx, timeline)
	if !ok || orphan == nil {
		t.Fatalf("expected Find to detect remaining unmerged wp1Cand")
	}
	if len(orphan.Candidates) != 1 || orphan.Candidates[0].ID != wp1Cand {
		t.Fatalf("expected wp3Cand auto-archived and only [%s] surfaced, got %+v", wp1Cand, orphan.Candidates)
	}

	// 2. Accepting wp1Cand via Recover() must succeed via disjoint file replay onto diverged main without clobbering Part 2 or Part 3!
	gk := &orphanTestGatekeeper{
		selection: gate.CandidateReviewSelection{
			SelectedBranch: "candidate/" + wp1Cand,
			Accepted:       true,
			Reason:         "Merge recovered Part 1",
		},
	}
	if err := recoverer.Recover(ctx, mainAddr, orphan, nil, gk); err != nil {
		t.Fatalf("Recover(diverged disjoint wp1Cand) failed: %v", err)
	}

	for _, rel := range []string{
		"docs/temple-hymns/part-1.md",
		"docs/temple-hymns/part-2.md",
		"docs/temple-hymns/part-3.md",
	} {
		if _, err := os.Stat(filepath.Join(wbDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("expected %s to exist on main after disjoint recovery merge: %v", rel, err)
		}
	}

	stAfter, err := svc.Explorer(mainAddr.ProjectID).Status(ctx, "main")
	if err != nil || len(stAfter.ActiveCandidates) != 0 {
		t.Errorf("expected 0 active candidate branches remaining, got %v (err=%v)", stAfter.ActiveCandidates, err)
	}
}

func TestOrphanRecoverer_Recover_AssembledFilesHydrationRejectAllAndCanceledContext(t *testing.T) {
	ctx := context.Background()
	recoverer, svc, graphDB, mainAddr, broadcaster := setupOrphanRecovererEnv(t)

	candID := "cand-collab-assembled"
	seedLiveCandidateBranch(t, svc, mainAddr.ChatID, candID, "docs/discard.md", "# Discard\n")

	flowUUID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: mainAddr.ProjectID,
		ChatID:    mainAddr.ChatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowUUID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowUUID},
		},
	}

	diamond := topology.NewDiamondObserver(nil, broadcaster, mainAddr, flowAddr, flowUUID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      flowAddr.SubGraph.Name,
		SpaceID:     mainAddr.ProjectID,
		FlowSummary: "Reject test",
	}, nil)
	_ = diamond.LifecycleNode().SetRunning(ctx, "Awaiting review...", []flows.AgentRecord{
		{AgentID: "agent-1", CandidateID: "retired-worker-1", Passed: true},
	}, nil)
	_ = diamond.PromptManualReview(ctx, uuid.NewV7(), nil, candID)

	timeline, _ := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	orphan, ok := recoverer.Find(ctx, timeline)
	if !ok {
		t.Fatalf("expected Find to detect orphaned flow")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	err := recoverer.Recover(canceledCtx, mainAddr, orphan, nil, &orphanTestGatekeeper{
		selection: gate.CandidateReviewSelection{Accepted: false, Reason: "ignored"},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	stBefore, _ := svc.Explorer(mainAddr.ProjectID).Status(ctx, "main")
	if len(stBefore.ActiveCandidates) != 1 {
		t.Fatalf("expected candidate branch preserved on canceled recovery, got %v", stBefore.ActiveCandidates)
	}

	gk := &orphanTestGatekeeper{
		selection: gate.CandidateReviewSelection{Accepted: false, Reason: "Not needed"},
	}
	if err := recoverer.Recover(ctx, mainAddr, orphan, nil, gk); err != nil {
		t.Fatalf("Recover(reject) failed: %v", err)
	}
	if len(gk.lastRoster) != 1 || len(gk.lastRoster[0].Files) != 1 || gk.lastRoster[0].Files[0].Path != "docs/discard.md" {
		t.Errorf("expected recovered roster option to include hydrated diff file docs/discard.md, got %+v", gk.lastRoster)
	}

	stAfter, err := svc.Explorer(mainAddr.ProjectID).Status(ctx, "main")
	if err != nil || len(stAfter.ActiveCandidates) != 0 {
		t.Errorf("expected 0 active candidates after reject recovery, got %v (err=%v)", stAfter.ActiveCandidates, err)
	}

	nodes, err := graphDB.GetNodes(ctx, mainAddr, []string{flowUUID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes(flowUUID) failed: %v", err)
	}
	var finalState flows.FlowExecutionState
	if err := json.Unmarshal(nodes[0].MaterializedState, &finalState); err != nil {
		t.Fatalf("unmarshal MaterializedState failed: %v", err)
	}
	if finalState.Status != flows.FlowStatusFailed || finalState.Summary != "All candidate branches were rejected during manual review." {
		t.Errorf("expected FAILED FlowNode state after reject-all, got %+v", finalState)
	}
}
