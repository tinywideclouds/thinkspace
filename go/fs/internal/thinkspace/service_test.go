package thinkspace_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestService_StartChatAndArchiveLedger(t *testing.T) {
	svc, mockEngine, _ := setupServiceTest(t)
	archiver := &mockLedgerArchiver{}
	svc.SetLedgerArchiver(archiver)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if !mockEngine.initCalled || mockEngine.lastInitRef != "main" {
		t.Errorf("Expected workbench.Versioner.InitWorkbench('main') to be called, got called=%v ref=%q", mockEngine.initCalled, mockEngine.lastInitRef)
	}
	if !archiver.initCalled {
		t.Errorf("Expected LedgerArchiver.Init to be called")
	}

	sha, err := svc.ArchiveLedger(ctx, chat, "digest(auth): Added login")
	if err != nil {
		t.Fatalf("ArchiveLedger failed: %v", err)
	}
	if sha != "mock-ledger-sha" {
		t.Errorf("expected 'mock-ledger-sha', got %q", sha)
	}
	if archiver.lastMessage != "digest(auth): Added login" {
		t.Errorf("unexpected commit message: %q", archiver.lastMessage)
	}
	if archiver.lastWorkbench != "mock-wb-head-sha" {
		t.Errorf("expected workbench HEAD SHA 'mock-wb-head-sha', got %q", archiver.lastWorkbench)
	}
}

func TestService_ExplorerAndBranchSwitching(t *testing.T) {
	svc, mockEngine, _ := setupServiceTest(t)
	ctx := context.Background()

	if err := svc.SwitchWorkbenchBranch(ctx, "feature/new-api"); err != nil {
		t.Fatalf("SwitchWorkbenchBranch failed: %v", err)
	}
	if svc.DefaultBranch() != "feature/new-api" || mockEngine.lastInitRef != "feature/new-api" {
		t.Errorf("expected DefaultBranch='feature/new-api', got %q (initRef=%q)", svc.DefaultBranch(), mockEngine.lastInitRef)
	}

	mockEngine.initCalled = false
	if err := svc.ExitWorkbenchPreview(ctx); err != nil {
		t.Fatalf("ExitWorkbenchPreview failed: %v", err)
	}
	if !mockEngine.initCalled || mockEngine.lastInitRef != "feature/new-api" {
		t.Errorf("expected ExitWorkbenchPreview to restore 'feature/new-api', got called=%v ref=%q", mockEngine.initCalled, mockEngine.lastInitRef)
	}

	explorer := svc.Explorer("test-space")
	st, err := explorer.Status(ctx, svc.DefaultBranch())
	if err != nil {
		t.Fatalf("Explorer.Status failed: %v", err)
	}
	if st.BaseBranch != "feature/new-api" || st.Heads["workbench"] != "mock-wb-head-sha" {
		t.Errorf("unexpected Explorer.Status: %+v", st)
	}
}

func TestService_SelfHealsPartialDualWriteFailuresIncludingJoinedAsides(t *testing.T) {
	ctx := context.Background()

	t.Run("RecoversMainEventsAndDigestsAfterGraphWriteFailure", func(t *testing.T) {
		logger := testLogger()
		workspaceRoot := t.TempDir()
		baseGraphDB := newInMemoryBadger(t)

		flakyRepo := &flakyGraphRepo{GraphRepository: baseGraphDB}
		graphStore := thinkgraph.NewGraphStore(flakyRepo, nil)
		ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
		dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
		svc := thinkspace.NewService(logger, &mockChatEngine{}, workspaceRoot, dispatcher)

		chat := &thinkgraph.ChatAddress{
			ChatID:    "self-heal-chat",
			ProjectID: "test-space",
			SubGraph: thinkgraph.SubGraph{
				Name:    thinkgraph.MainSubGraphName,
				GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
			},
		}
		if err := svc.InitializeChat(ctx, chat); err != nil {
			t.Fatalf("InitializeChat failed: %v", err)
		}

		flakyRepo.failWrites = true
		if err := svc.AppendUserPrompt(ctx, chat, "Prompt written only to disk"); err == nil {
			t.Fatalf("expected AppendUserPrompt to surface GraphStore write failure")
		}
		if err := svc.AppendDigest(ctx, chat, "Arch Title", "Digest written only to disk", []string{"arch"}, true, nil); err == nil {
			t.Fatalf("expected AppendDigest to surface GraphStore write failure")
		}

		flakyRepo.failWrites = false
		if err := svc.SyncGraphContext(ctx, chat); err != nil {
			t.Fatalf("SyncGraphContext failed during self-heal: %v", err)
		}

		timeline, err := baseGraphDB.GetSubGraphTimeline(ctx, chat, chat.GraphID)
		if err != nil || len(timeline) != 1 || timeline[0].Content != "Prompt written only to disk" {
			t.Fatalf("expected SyncGraphContext to recover missing event, got %+v (err=%v)", timeline, err)
		}
		digests, err := baseGraphDB.GetDigests(ctx, chat)
		if err != nil || len(digests) != 1 || digests[0].Title != "Arch Title" || digests[0].Summary != "Digest written only to disk" {
			t.Fatalf("expected SyncGraphContext to recover missing digest with Title, got %+v (err=%v)", digests, err)
		}
		if dispatcher.NeedsRebuild(chat) || dispatcher.NeedsSubGraphSync(chat) {
			t.Errorf("expected dirty flags to be cleared after successful SyncGraphContext")
		}
	})

	t.Run("DirtyRebuildOnMainRestoresJoinedAsideBranchesToo", func(t *testing.T) {
		logger := testLogger()
		workspaceRoot := t.TempDir()
		baseGraphDB := newInMemoryBadger(t)

		flakyRepo := &flakyGraphRepo{GraphRepository: baseGraphDB}
		graphStore := thinkgraph.NewGraphStore(flakyRepo, nil)
		ledger := thinkgraph.NewFileLedger(50, workspaceRoot)
		dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
		svc := thinkspace.NewService(logger, &mockChatEngine{}, workspaceRoot, dispatcher)

		mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
		mainAddr := &thinkgraph.ChatAddress{
			ProjectID: "golang",
			ChatID:    "chat-dirty-aside",
			SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
		}
		if err := svc.InitializeChat(ctx, mainAddr); err != nil {
			t.Fatalf("InitializeChat failed: %v", err)
		}

		p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1")
		p1.Timestamp = time.Now().UTC().Add(-2 * time.Minute)
		_ = dispatcher.AppendEvent(ctx, mainAddr, p1)

		asideUUID := uuid.NewV7()
		asideName := thinkgraph.AsideSubGraphName(asideUUID)
		asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
		asideAddr := &thinkgraph.ChatAddress{
			ProjectID: "golang",
			ChatID:    "chat-dirty-aside",
			SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
		}
		_ = svc.AppendBranchAnchor(ctx, asideAddr, thinkgraph.MainSubGraphName, p1.ID)

		a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Aside Q1")
		a1.Timestamp = time.Now().UTC().Add(-time.Minute)
		_ = dispatcher.AppendEvent(ctx, asideAddr, a1)

		if _, err := svc.AppendBranchJoin(ctx, mainAddr, "Spliced", thinkgraph.BranchJoin{
			JoinedBranch:  asideName,
			JoinedGraphID: asideGID,
			ForkPoint:     p1.ID,
			TipNodeID:     a1.ID,
			Mode:          thinkgraph.BranchJoinSplice,
		}, nil); err != nil {
			t.Fatalf("AppendBranchJoin failed: %v", err)
		}

		flakyRepo.failWrites = true
		_ = svc.AppendUserPrompt(ctx, mainAddr, "P2 written only to JSONL")
		flakyRepo.failWrites = false

		if err := svc.SyncGraphContext(ctx, mainAddr); err != nil {
			t.Fatalf("SyncGraphContext(dirty rebuild with joined aside) failed: %v", err)
		}

		full, err := thinkgraph.NewTraversalEngine(baseGraphDB).GetFullTimeline(ctx, mainAddr)
		if err != nil {
			t.Fatalf("GetFullTimeline failed: %v", err)
		}
		foundAside := false
		foundP2 := false
		for _, n := range full {
			if n.ID == a1.ID {
				foundAside = true
			}
			if n.Content == "P2 written only to JSONL" {
				foundP2 = true
			}
		}
		if !foundAside || !foundP2 {
			t.Errorf("expected dirty rebuild on mainAddr to restore both P2 (%v) and spliced Aside node (%v), timeline=%+v", foundP2, foundAside, full)
		}
	})
}

func TestService_AppendBranchJoin_ColdBootSyncAndIncrementalFastForward(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()

	warmDB := newInMemoryBadger(t)
	warmMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockChatEngine{}
	}, warmDB)
	warmSvc := warmMgr.GetService("golang")

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-sync-join",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	if err := warmSvc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	baseTime := time.Now().UTC().Add(-5 * time.Minute)
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1: Catalyst")
	p1.Timestamp = baseTime
	if err := warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, p1); err != nil {
		t.Fatalf("AppendEvent(p1) failed: %v", err)
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-sync-join",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	if err := warmSvc.AppendBranchAnchor(ctx, asideAddr, thinkgraph.MainSubGraphName, p1.ID); err != nil {
		t.Fatalf("AppendBranchAnchor failed: %v", err)
	}

	a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "A1: Aside question")
	a1.Timestamp = baseTime.Add(time.Second)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, asideAddr, a1)

	a1Reply := thinkgraph.NewEvent(thinkgraph.EventModel, "A1_reply: Fast answer")
	a1Reply.Timestamp = baseTime.Add(2 * time.Second)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, asideAddr, a1Reply)

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "M_deep: Architect treatise")
	mDeep.Timestamp = baseTime.Add(3 * time.Second)
	_ = warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, mDeep)

	digestMeta, err := warmSvc.AppendDigestReturningMeta(
		ctx,
		mainAddr,
		"Aside Key Takeaways",
		"Clarified timeline index keys.",
		[]string{"badger", "graph"},
		false,
		[]uuid.UUID{a1.ID, a1Reply.ID},
	)
	if err != nil || digestMeta.ID == uuid.Nil() {
		t.Fatalf("AppendDigestReturningMeta failed: meta=%+v err=%v", digestMeta, err)
	}

	joinID, err := warmSvc.AppendBranchJoin(
		ctx,
		mainAddr,
		"",
		thinkgraph.BranchJoin{
			JoinedBranch:  asideName,
			JoinedGraphID: asideGID,
			ForkPoint:     p1.ID,
			TipNodeID:     a1Reply.ID,
			Mode:          thinkgraph.BranchJoinSplice,
			DigestID:      digestMeta.ID,
		},
		map[string]string{
			"parent_0": mDeep.ID.String(),
			"parent_1": a1Reply.ID.String(),
		},
	)
	if err != nil || joinID == uuid.Nil() {
		t.Fatalf("AppendBranchJoin failed: id=%s err=%v", joinID, err)
	}

	// Cold-boot a fresh BadgerDB and sync mainAddr ONLY; scanBranchLinks must discover and sync asideName too!
	coldDB := newInMemoryBadger(t)
	coldMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockChatEngine{}
	}, coldDB)
	coldSvc := coldMgr.GetService("golang")

	if err := coldSvc.SyncGraphContext(ctx, mainAddr); err != nil {
		t.Fatalf("cold-boot SyncGraphContext(mainAddr) failed: %v", err)
	}

	stitched, err := thinkgraph.NewTraversalEngine(coldDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline on coldDB failed: %v", err)
	}
	wantOrder := []uuid.UUID{p1.ID, mDeep.ID, a1.ID, a1Reply.ID, joinID}
	if len(stitched) != len(wantOrder) {
		t.Fatalf("expected %d stitched nodes after cold-boot SyncGraphContext, got %d: %+v", len(wantOrder), len(stitched), stitched)
	}
	for i, wantID := range wantOrder {
		if stitched[i].ID != wantID {
			t.Errorf("cold-boot stitched[%d] = %s (%s), want %s", i, stitched[i].ID, stitched[i].Content, wantID)
		}
	}

	// Incremental disk-only append on joined aside fast-forwards cleanly via SyncGraphContext(mainAddr)
	ledgerOnly := thinkgraph.NewFileLedger(100, workspaceRoot)
	a2Late := thinkgraph.NewEvent(thinkgraph.EventPrompt, "A2: Extra aside turn on disk")
	a2Late.GraphID = asideGID
	if err := ledgerOnly.AppendEvent(ctx, asideAddr, a2Late); err != nil {
		t.Fatalf("ledgerOnly.AppendEvent failed: %v", err)
	}
	if err := coldSvc.SyncGraphContext(ctx, mainAddr); err != nil {
		t.Fatalf("incremental SyncGraphContext(mainAddr) failed: %v", err)
	}
	asideNodes, err := coldDB.GetNodes(ctx, asideAddr, []string{a2Late.ID.String()})
	if err != nil || len(asideNodes) != 1 {
		t.Errorf("expected SyncGraphContext(mainAddr) to fast-forward joined branch node %s, got %+v (err=%v)", a2Late.ID, asideNodes, err)
	}
}

func TestService_SyncGraphContext_FastForwardAndBranchedAncestry(t *testing.T) {
	svc, _, graphDB, _ := setupServiceTestWithGraph(t)
	ctx := context.Background()

	mainAddr := &thinkgraph.ChatAddress{
		ChatID:    "sync-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.AppendUserPrompt(ctx, mainAddr, "Initial prompt on main"); err != nil {
		t.Fatalf("AppendUserPrompt failed: %v", err)
	}

	branchAddr := &thinkgraph.ChatAddress{
		ChatID:    "sync-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    "feature-branch",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.AppendBranchAnchor(ctx, branchAddr, thinkgraph.MainSubGraphName, uuid.NewV7()); err != nil {
		t.Fatalf("AppendBranchAnchor failed: %v", err)
	}
	if err := svc.AppendUserPrompt(ctx, branchAddr, "Prompt on feature-branch"); err != nil {
		t.Fatalf("AppendUserPrompt(branch) failed: %v", err)
	}

	if err := graphDB.ClearChatGraph(ctx, branchAddr); err != nil {
		t.Fatalf("ClearChatGraph failed: %v", err)
	}

	if err := svc.SyncGraphContext(ctx, branchAddr); err != nil {
		t.Fatalf("SyncGraphContext failed: %v", err)
	}

	mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainTimeline) != 1 {
		t.Errorf("expected 1 event restored on main via ancestry walk, got %d (err=%v)", len(mainTimeline), err)
	}

	branchTimeline, err := graphDB.GetSubGraphTimeline(ctx, branchAddr, branchAddr.GraphID)
	if err != nil || len(branchTimeline) != 2 {
		t.Errorf("expected 2 events restored on feature-branch, got %d (err=%v)", len(branchTimeline), err)
	}
}

func TestService_ResolveCandidate_PersistsPointerManifestWithoutRawDiff(t *testing.T) {
	svc, mockEngine, graphDB, _ := setupServiceTestWithGraph(t)
	ctx := context.Background()

	mockEngine.diffOutput = strings.Join([]string{
		"diff --git a/src/auth.go b/src/auth.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/src/auth.go",
		"@@ -0,0 +1,2 @@",
		"+package auth",
		"+func SecretImplLine() {}",
	}, "\n")

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.ResolveCandidate(ctx, chat, "candidate/cand-123", true, "Looks good"); err != nil {
		t.Fatalf("ResolveCandidate(accept) failed: %v", err)
	}
	if !mockEngine.acceptCalled {
		t.Errorf("Expected workbench.Versioner.Accept to be called")
	}

	if err := svc.ResolveCandidate(ctx, chat, "cand-456", false, "Needs work"); err != nil {
		t.Fatalf("ResolveCandidate(reject) failed: %v", err)
	}
	if !mockEngine.rejectCalled {
		t.Errorf("Expected workbench.Versioner.Reject to be called")
	}

	nodes, err := graphDB.GetSubGraphTimeline(ctx, chat, chat.GraphID)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected 2 resolution nodes on timeline, got %d (err=%v)", len(nodes), err)
	}

	if strings.Contains(string(nodes[0].Data), "SecretImplLine") {
		t.Errorf("expected raw diff body to be excluded from persisted ledger Data, got %s", string(nodes[0].Data))
	}

	var acceptedRes thinkspace.CandidateResolution
	if err := json.Unmarshal(nodes[0].Data, &acceptedRes); err != nil {
		t.Fatalf("unmarshal accepted resolution failed: %v", err)
	}
	if acceptedRes.CandidateID != "cand-123" ||
		!acceptedRes.Accepted ||
		acceptedRes.ResolutionStatus != thinkspace.ResolutionAccepted ||
		acceptedRes.BaseRef != "main" ||
		acceptedRes.TargetRef != "proposal-cand-123" {
		t.Errorf("unexpected accepted resolution payload: %+v", acceptedRes)
	}
	if len(acceptedRes.Files) != 1 || acceptedRes.Files[0].Path != "src/auth.go" || acceptedRes.Files[0].Status != "added" || acceptedRes.Files[0].Additions != 2 {
		t.Errorf("expected summarized file pointer manifest on resolution, got %+v", acceptedRes.Files)
	}

	var rejectedRes thinkspace.CandidateResolution
	if err := json.Unmarshal(nodes[1].Data, &rejectedRes); err != nil {
		t.Fatalf("unmarshal rejected resolution failed: %v", err)
	}
	if rejectedRes.CandidateID != "cand-456" ||
		rejectedRes.Accepted ||
		rejectedRes.ResolutionStatus != thinkspace.ResolutionRejected ||
		rejectedRes.TargetRef != "proposal-cand-456" ||
		rejectedRes.Reason != "Needs work" {
		t.Errorf("unexpected rejected resolution payload: %+v", rejectedRes)
	}
}

func TestService_LedgerTags(t *testing.T) {
	svc, _, workspaceRoot := setupServiceTest(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "tag-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Test tags")
	ev.Tags = []string{"ui", "frontend"}
	if err := svc.Dispatcher().AppendEvent(ctx, chat, ev); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	logsDir := filepath.Join(workspaceRoot, chat.ProjectID, "chats", chat.ChatID, "ledger", "logs", chat.Name)
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		t.Fatalf("failed to read logs dir: %v", err)
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	sort.Strings(shards)

	var recoveredEvents []thinkgraph.Event
	for _, shard := range shards {
		file, openErr := os.Open(filepath.Join(logsDir, shard))
		if openErr != nil {
			t.Fatalf("failed opening shard %s: %v", shard, openErr)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			if len(scanner.Bytes()) > 0 {
				var event thinkgraph.Event
				if unmarshalErr := json.Unmarshal(scanner.Bytes(), &event); unmarshalErr != nil {
					_ = file.Close()
					t.Fatalf("failed unmarshaling event: %v", unmarshalErr)
				}
				recoveredEvents = append(recoveredEvents, event)
			}
		}
		if scanErr := scanner.Err(); scanErr != nil {
			_ = file.Close()
			t.Fatalf("scanner error: %v", scanErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			t.Fatalf("failed closing shard file: %v", closeErr)
		}
	}

	if len(recoveredEvents) != 1 || len(recoveredEvents[0].Tags) != 2 || recoveredEvents[0].Tags[0] != "ui" {
		t.Errorf("expected tags [ui, frontend] recovered from ledger, got %+v", recoveredEvents)
	}
}

func TestService_AppendDigestAndDigestKinds(t *testing.T) {
	svc, _, graphDB, workspaceRoot := setupServiceTestWithGraph(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "digest-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.AppendDigest(ctx, chat, "HTTP Architecture", "HTTP server architecture", []string{"golang", "http"}, true, []uuid.UUID{uuid.NewV7()}); err != nil {
		t.Fatalf("AppendDigest failed: %v", err)
	}

	mainMeta, err := svc.AppendDigestReturningMeta(
		ctx,
		chat,
		"Main Topic",
		"Main summary body",
		[]string{"golang"},
		false,
		[]uuid.UUID{uuid.NewV7()},
	)
	if err != nil || mainMeta.Kind != thinkgraph.DigestKindMain || mainMeta.IsAside() {
		t.Fatalf("expected DigestKindMain from AppendDigestReturningMeta, got %+v (err=%v)", mainMeta, err)
	}

	asideMeta, err := svc.AppendDigestWithKindReturningMeta(
		ctx,
		chat,
		thinkgraph.DigestKindAside,
		"Aside Topic",
		"Aside summary body",
		[]string{"aside"},
		false,
		[]uuid.UUID{uuid.NewV7()},
	)
	if err != nil || asideMeta.Kind != thinkgraph.DigestKindAside || !asideMeta.IsAside() {
		t.Fatalf("expected DigestKindAside from AppendDigestWithKindReturningMeta, got %+v (err=%v)", asideMeta, err)
	}

	digests, err := graphDB.GetDigests(ctx, chat)
	if err != nil || len(digests) != 3 {
		t.Fatalf("expected 3 digests in BadgerDB, got %+v (err=%v)", digests, err)
	}

	asidePath := filepath.Join(workspaceRoot, chat.ProjectID, "chats", chat.ChatID, "ledger", "digests", asideMeta.ID.String()+".md")
	raw, err := os.ReadFile(asidePath)
	if err != nil || !strings.Contains(string(raw), "kind: aside") {
		t.Errorf("expected persisted Markdown frontmatter to contain 'kind: aside', err=%v raw:\n%s", err, string(raw))
	}
}

func TestService_ContextPreviewSaveGetAndPrune(t *testing.T) {
	svc, _, _ := setupServiceTest(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "preview-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	var ids []string
	for i := 0; i < 17; i++ {
		id, err := svc.SaveContextPreview(ctx, chat, fmt.Sprintf("preview-%d", i))
		if err != nil {
			t.Fatalf("SaveContextPreview %d failed: %v", i, err)
		}
		ids = append(ids, id)
	}

	latestContent, err := svc.GetContextPreview(ctx, chat, ids[len(ids)-1])
	if err != nil || string(latestContent) != "preview-16" {
		t.Errorf("expected 'preview-16', got %q (err=%v)", string(latestContent), err)
	}
	if _, err := svc.GetContextPreview(ctx, chat, ids[0]); err == nil {
		t.Errorf("expected oldest preview %s to be pruned", ids[0])
	}
	if _, err := svc.GetContextPreview(ctx, chat, "../meta.json"); err == nil {
		t.Errorf("expected path traversal preview ID to be rejected")
	}
}

func TestService_NilDependencyGuards(t *testing.T) {
	svc := thinkspace.NewService(nil, nil, t.TempDir(), nil)
	ctx := context.Background()
	chat := &thinkgraph.ChatAddress{ChatID: "c", ProjectID: "p"}

	if err := svc.InitializeChat(ctx, chat); err == nil {
		t.Errorf("expected error when engine is nil")
	}
	if err := svc.AppendUserPrompt(ctx, chat, "hi"); err == nil {
		t.Errorf("expected error when dispatcher is nil")
	}
	if err := svc.AppendDigest(ctx, chat, "title", "sum", nil, false, nil); err == nil {
		t.Errorf("expected error when dispatcher is nil")
	}
	if _, err := svc.AppendBranchJoin(ctx, nil, "", thinkgraph.BranchJoin{}, nil); err == nil {
		t.Errorf("expected error on nil ChatAddress in AppendBranchJoin")
	}
	if _, err := svc.AppendBranchJoin(ctx, chat, "", thinkgraph.BranchJoin{}, nil); err == nil {
		t.Errorf("expected error on nil dispatcher in AppendBranchJoin")
	}
	if _, err := svc.AppendDigestReturningMeta(ctx, nil, "T", "S", nil, false, nil); err == nil {
		t.Errorf("expected error on nil ChatAddress in AppendDigestReturningMeta")
	}
	if _, err := svc.AppendDigestWithKindReturningMeta(ctx, chat, thinkgraph.DigestKindMain, "T", "S", nil, false, nil); err == nil {
		t.Errorf("expected error on nil dispatcher in AppendDigestWithKindReturningMeta")
	}
}
