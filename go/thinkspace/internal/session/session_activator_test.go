package session_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubActivationHost struct {
	branch     string
	thinkState string
	horizon    uuid.UUID
	resolver   *session.SubGraphResolver
}

func (h *stubActivationHost) ActiveBranch() string        { return h.branch }
func (h *stubActivationHost) ActiveThinkState() string    { return h.thinkState }
func (h *stubActivationHost) DigestionHorizon() uuid.UUID { return h.horizon }
func (h *stubActivationHost) ResolveBranchAddress(branch string) (*thinkgraph.ChatAddress, error) {
	return h.resolver.ResolveBranch(branch)
}

func TestSessionActivator_ColdRehydrationEmitsTelemetryWhileWarmActivationAndPaginationTouchZeroGitOrFS(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-activator"

	// 1. Seed physical FileLedger on disk (events + sticky main digest + 2 non-sticky main digests + 1 aside digest)
	warmDB := newInMemoryBadger(t)
	warmMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, warmDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	warmSvc := warmMgr.GetService(spaceID)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	if err := warmSvc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	wbDir := warmSvc.WorkbenchDirectory(spaceID)
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module demo\n\ngo 1.27\n"), 0644)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "main.go"), []byte("package main\n\nfunc Exported() {}\n"), 0644)

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 1 prompt")
	p1.Tags = []string{"storage"}
	p1.Timestamp = time.Now().UTC().Add(-4 * time.Minute)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, p1)

	m1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Turn 1 reply")
	m1.Tags = []string{"badger"}
	m1.Timestamp = time.Now().UTC().Add(-3 * time.Minute)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, m1)

	dSticky, err := warmSvc.AppendDigestReturningMeta(ctx, mainAddr, "Sticky Rule", "Always preserve causal order", []string{"invariant"}, true, nil)
	if err != nil {
		t.Fatalf("AppendDigestReturningMeta(sticky) failed: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	dMain1, err := warmSvc.AppendDigestReturningMeta(ctx, mainAddr, "Digest 1", "Summary 1", []string{"storage"}, false, []uuid.UUID{p1.ID})
	if err != nil {
		t.Fatalf("AppendDigestReturningMeta(1) failed: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	dMain2, err := warmSvc.AppendDigestReturningMeta(ctx, mainAddr, "Digest 2", "Summary 2", []string{"badger"}, false, []uuid.UUID{m1.ID})
	if err != nil {
		t.Fatalf("AppendDigestReturningMeta(2) failed: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	dAside, err := warmSvc.AppendDigestWithKindReturningMeta(
		ctx,
		mainAddr,
		thinkgraph.DigestKindAside,
		"Rejoined Aside Digest",
		"Aside summary",
		[]string{"aside"},
		false,
		nil,
	)
	if err != nil {
		t.Fatalf("AppendDigestWithKindReturningMeta failed: %v", err)
	}

	_, joinErr := warmSvc.AppendBranchJoin(ctx, mainAddr, "Aside distilled", thinkgraph.BranchJoin{
		JoinedBranch: "aside-0195",
		ForkPoint:    m1.ID,
		Mode:         thinkgraph.BranchJoinAsideDigest,
		DigestID:     dAside.ID,
	}, nil)
	if joinErr != nil {
		t.Fatalf("AppendBranchJoin failed: %v", joinErr)
	}

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 2 prompt")
	p2.Tags = []string{"hydration"}
	p2.Timestamp = time.Now().UTC().Add(-1 * time.Minute)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, p2)

	// 2. Cold boot against a brand-new empty BadgerDB instance
	coldDB := newInMemoryBadger(t)
	var gitInspector *countingInspector
	var fsCalls int

	coldMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, coldDB)
	coldMgr.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		gitInspector = &countingInspector{Inspector: gitwb.NewGoGitInspector(repoRoot)}
		return gitInspector
	})
	coldSvc := coldMgr.GetService(spaceID)

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	resolver, err := session.NewSubGraphResolver(
		logger,
		spaceID,
		chatID,
		workspaceRoot,
		map[string]string{thinkgraph.MainSubGraphName: mainGID.String()},
		nil,
	)
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}

	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(
		logger,
		coldDB,
		thinkgraph.NewContextProjecter(),
		reg,
		workspaceRoot,
		func(string) workbench.WorkspaceFS {
			fsCalls++
			return workbench.New(wbDir)
		},
	)
	broadcaster := topology.NewBroadcasterFromService(logger, coldSvc)
	recoverer := session.NewOrphanRecoverer(logger, spaceID, chatID, coldSvc, broadcaster)

	host := &stubActivationHost{
		branch:     thinkgraph.MainSubGraphName,
		thinkState: "golang",
		resolver:   resolver,
	}
	activator := session.NewSessionActivator(
		logger,
		spaceID,
		chatID,
		host,
		reg,
		coldSvc,
		coldDB,
		assembler,
		recoverer,
	)

	coldEmitter := &seMockEmitter{}
	coldSnap, err := activator.Activate(ctx, session.ActivationOptions{
		PageLimit:   2,
		DigestLimit: 2,
	}, coldEmitter)
	if err != nil {
		t.Fatalf("cold Activate failed: %v", err)
	}

	if !coldSnap.HydratedFromDisk {
		t.Errorf("expected HydratedFromDisk=true on cold BadgerDB")
	}
	if len(coldEmitter.events) != 1 || coldEmitter.events[0].Type != "session_hydrating" {
		t.Errorf("expected 1 'session_hydrating' telemetry event on cold boot, got %+v", coldEmitter.events)
	}
	if len(coldSnap.RecentEvents) != 2 || !coldSnap.HasMore || coldSnap.NextCursor == "" {
		t.Fatalf("expected tail page of 2 events with HasMore=true, got len=%d hasMore=%v cursor=%q",
			len(coldSnap.RecentEvents), coldSnap.HasMore, coldSnap.NextCursor)
	}
	if !slices.Contains(coldSnap.Focus.PrimaryFocus, "hydration") {
		t.Errorf("expected Focus.PrimaryFocus to include 'hydration', got %+v", coldSnap.Focus)
	}
	// DigestLimit=2 keeps sticky main digest (dSticky) + newest main digest (dMain2), while excluding dMain1 AND excluding aside digest dAside!
	if _, ok := coldSnap.Digests[dSticky.ID.String()]; !ok {
		t.Errorf("expected sticky main digest %s retained in snapshot digests", dSticky.ID)
	}
	if _, ok := coldSnap.Digests[dMain2.ID.String()]; !ok {
		t.Errorf("expected newest main digest %s in snapshot digests", dMain2.ID)
	}
	if _, ok := coldSnap.Digests[dMain1.ID.String()]; ok {
		t.Errorf("expected older non-sticky main digest %s omitted when DigestLimit=2", dMain1.ID)
	}
	if _, ok := coldSnap.Digests[dAside.ID.String()]; ok {
		t.Errorf("expected aside digest %s excluded from SyncHistory main TOC digests", dAside.ID)
	}
	if fsCalls != 0 {
		t.Errorf("expected 0 WorkspaceFS / Mapbook calls during cold Activate, got %d", fsCalls)
	}
	if gitInspector != nil && gitInspector.inspectCalls != 0 {
		t.Errorf("expected 0 Git InspectWorkbench calls on pure conversational timeline, got %d", gitInspector.inspectCalls)
	}

	// 3. Second Activate on the now-warm BadgerDB: HydratedFromDisk=false, 0 telemetry, 0 FS/Git calls
	warmEmitter := &seMockEmitter{}
	warmSnap, err := activator.Activate(ctx, session.ActivationOptions{
		PageLimit:   2,
		DigestLimit: 2,
	}, warmEmitter)
	if err != nil {
		t.Fatalf("warm Activate failed: %v", err)
	}
	if warmSnap.HydratedFromDisk {
		t.Errorf("expected HydratedFromDisk=false when Badger is already in sync")
	}
	if len(warmEmitter.events) != 0 {
		t.Errorf("expected 0 telemetry events on warm activation, got %+v", warmEmitter.events)
	}
	if fsCalls != 0 || (gitInspector != nil && gitInspector.inspectCalls != 0) {
		t.Errorf("expected 0 FS (%d) and 0 Git (%v) calls on warm activation", fsCalls, gitInspector)
	}

	// 4. Cursor pagination (`Cursor != ""`) fetches older page cleanly without focus/digests/hydration
	page2, err := activator.Activate(ctx, session.ActivationOptions{
		Cursor:      warmSnap.NextCursor,
		PageLimit:   10,
		DigestLimit: 5,
	}, warmEmitter)
	if err != nil {
		t.Fatalf("paginated Activate failed: %v", err)
	}
	if len(page2.RecentEvents) != 2 || page2.HasMore || len(page2.Digests) != 0 || page2.HydratedFromDisk {
		t.Errorf("unexpected cursor page2 snapshot: %+v", page2)
	}
}

func TestSessionActivator_DetectsInterruptedOrphanedFlowOnActivation(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-activator-orphan"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svcMgr.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	svc := svcMgr.GetService(spaceID)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	if err := svc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Implement parser")
	promptEv.GraphID = mainGID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, promptEv)

	propBytes, _ := json.Marshal(flows.FileProposalPayload{
		AgentCount: 1,
		Tasks: []flows.SubAgentTask{
			{AgentID: "agent-1", ThinkState: "golang", Instruction: "Write parser.go", TargetFiles: []string{"src/parser.go"}},
		},
	})
	propEv := thinkgraph.NewEvent(thinkgraph.EventModel, "Delegating 1 task")
	propEv.Edges = map[string]string{"parent_id": promptEv.ID.String()}
	propEv.Data = propBytes
	propEv.GraphID = mainGID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, propEv)

	flowUUID := uuid.NewV7()
	flowName := thinkgraph.FlowSubGraphName(flowUUID)
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: flowName, GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowUUID}},
	}
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	diamond := topology.NewDiamondObserver(logger, broadcaster, mainAddr, flowAddr, flowUUID)
	_ = diamond.StartFlow(ctx, propEv.ID, flows.FlowContext{FlowID: flowName, SpaceID: spaceID, FlowSummary: "Parser"}, nil)

	resolver, err := session.NewSubGraphResolver(
		logger,
		spaceID,
		chatID,
		workspaceRoot,
		map[string]string{thinkgraph.MainSubGraphName: mainGID.String()},
		nil,
	)
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}
	reg, _ := config.NewDefaultRegistry()
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	recoverer := session.NewOrphanRecoverer(logger, spaceID, chatID, svc, broadcaster)

	activator := session.NewSessionActivator(
		logger,
		spaceID,
		chatID,
		&stubActivationHost{
			branch:     thinkgraph.MainSubGraphName,
			thinkState: "golang",
			resolver:   resolver,
		},
		reg,
		svc,
		graphDB,
		assembler,
		recoverer,
	)

	emitter := &seMockEmitter{}
	snap, err := activator.Activate(ctx, session.ActivationOptions{PageLimit: 20}, emitter)
	if err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if snap.OrphanedFlow == nil || snap.OrphanedFlow.FlowNodeID != flowUUID {
		t.Fatalf("expected OrphanedFlow %s detected on ActivationSnapshot, got %+v", flowUUID, snap.OrphanedFlow)
	}
	if len(emitter.events) != 1 || emitter.events[0].Type != "session_recovering_flow" {
		t.Errorf("expected 'session_recovering_flow' telemetry when orphan detected, got %+v", emitter.events)
	}
}

func TestSessionActivator_ColdReloadPreservesTransitionPillReplaysOutOfBandMutationsAndMarksUnansweredPromptInterrupted(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "coding"
	chatID := "ts-reload-test"

	warmDB := newInMemoryBadger(t)
	warmMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, warmDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	warmSvc := warmMgr.GetService(spaceID)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	if err := warmSvc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	// Seed 1 unanswered prompt + 1 durable EventThinkStateTransition pill (simulating quota abort right after scaffolding)
	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Create a ring buffer in TypeScript")
	promptEv.Timestamp = time.Now().UTC().Add(-2 * time.Minute)
	if err := warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, promptEv); err != nil {
		t.Fatalf("AppendEvent(prompt) failed: %v", err)
	}

	pillData, _ := json.Marshal(thinkgraph.ThinkStateTransition{
		FromThinkState: "intake",
		ToThinkState:   "typescript",
		SourceRoot:     "main",
		Runtime:        "local",
		LocalVerify:    "none",
	})
	pillEv := thinkgraph.NewEvent(thinkgraph.EventThinkStateTransition, "Scaffolded typescript ThinkState (local · verify: none)")
	pillEv.Timestamp = time.Now().UTC().Add(-time.Minute)
	pillEv.Data = pillData
	pillEv.Edges = map[string]string{"parent_id": promptEv.ID.String()}
	if err := warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, pillEv); err != nil {
		t.Fatalf("AppendEvent(pill) failed: %v", err)
	}

	// Cold reload on a fresh BadgerDB: must preserve the pill AND mark the unanswered prompt "interrupted"
	coldDB := newInMemoryBadger(t)
	coldMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, coldDB)
	coldSvc := coldMgr.GetService(spaceID)
	reg, _ := config.NewDefaultRegistry()

	resolver, err := session.NewSubGraphResolver(
		logger,
		spaceID,
		chatID,
		workspaceRoot,
		map[string]string{thinkgraph.MainSubGraphName: mainGID.String()},
		nil,
	)
	if err != nil {
		t.Fatalf("NewSubGraphResolver failed: %v", err)
	}
	assembler := bundle.NewBundleAssembler(logger, coldDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, coldSvc)
	recoverer := session.NewOrphanRecoverer(logger, spaceID, chatID, coldSvc, broadcaster)

	activator := session.NewSessionActivator(
		logger,
		spaceID,
		chatID,
		&stubActivationHost{
			branch:     thinkgraph.MainSubGraphName,
			thinkState: "typescript",
			resolver:   resolver,
		},
		reg,
		coldSvc,
		coldDB,
		assembler,
		recoverer,
	)

	snap, err := activator.Activate(ctx, session.ActivationOptions{PageLimit: 20}, nil)
	if err != nil {
		t.Fatalf("Activate(cold) failed: %v", err)
	}
	if !snap.HydratedFromDisk || len(snap.RecentEvents) != 2 {
		t.Fatalf("expected 2 hydrated events [prompt, transition_pill], got hydrated=%v events=%+v",
			snap.HydratedFromDisk, snap.RecentEvents)
	}
	if snap.RecentEvents[0].ID != promptEv.ID || snap.RecentEvents[0].Metadata["delivery_status"] != "interrupted" {
		t.Errorf("expected unanswered tail prompt marked delivery_status='interrupted' on cold reload, got %+v",
			snap.RecentEvents[0].Metadata)
	}
	if snap.RecentEvents[1].Type != thinkgraph.EventThinkStateTransition {
		t.Errorf("expected durable EventThinkStateTransition pill on reload, got %+v", snap.RecentEvents[1])
	}

	// Write an out-of-band disk mutation directly via FileLedger; warm Badger must detect artifact count drift and sync!
	diskOnlyLedger := thinkgraph.NewFileLedger(100, workspaceRoot)
	if err := diskOnlyLedger.SaveMutation(ctx, mainAddr, thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  promptEv.ID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{"transitioned_to": "typescript"},
	}); err != nil {
		t.Fatalf("diskOnlyLedger.SaveMutation failed: %v", err)
	}

	snapAfterDrift, err := activator.Activate(ctx, session.ActivationOptions{PageLimit: 20}, nil)
	if err != nil {
		t.Fatalf("Activate(after out-of-band mutation) failed: %v", err)
	}
	if !snapAfterDrift.HydratedFromDisk || snapAfterDrift.RecentEvents[0].Metadata["transitioned_to"] != "typescript" {
		t.Errorf("expected out-of-band disk mutation detected and rehydrated, got hydrated=%v meta=%+v",
			snapAfterDrift.HydratedFromDisk, snapAfterDrift.RecentEvents[0].Metadata)
	}
}