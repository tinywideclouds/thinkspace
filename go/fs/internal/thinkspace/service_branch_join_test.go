package thinkspace_test

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type bjNoopVersioner struct{}

func (bjNoopVersioner) InitWorkbench(context.Context, string) error              { return nil }
func (bjNoopVersioner) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (bjNoopVersioner) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (bjNoopVersioner) PreviewCandidate(context.Context, string, string) error { return nil }
func (bjNoopVersioner) Accept(context.Context, string, string, string) error   { return nil }
func (bjNoopVersioner) Reject(context.Context, string, string, string) error   { return nil }
func (bjNoopVersioner) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "", nil
}

func newBranchJoinTestGraph(t *testing.T) *db.BadgerGraph {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })
	return graphDB
}

func TestService_AppendBranchJoin_ColdBootSyncAndAppendDigestReturningMeta(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	// 1. Write a full Diamond (main -> aside -> EventBranchJoin on main) + Digest to disk & warm BadgerDB
	warmDB := newBranchJoinTestGraph(t)
	warmMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return bjNoopVersioner{}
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
	if err := warmSvc.Dispatcher().AppendEvent(ctx, asideAddr, a1); err != nil {
		t.Fatalf("AppendEvent(a1) failed: %v", err)
	}

	a1Reply := thinkgraph.NewEvent(thinkgraph.EventModel, "A1_reply: Fast answer")
	a1Reply.Timestamp = baseTime.Add(2 * time.Second)
	if err := warmSvc.Dispatcher().AppendEvent(ctx, asideAddr, a1Reply); err != nil {
		t.Fatalf("AppendEvent(a1Reply) failed: %v", err)
	}

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "M_deep: Architect treatise")
	mDeep.Timestamp = baseTime.Add(3 * time.Second)
	if err := warmSvc.Dispatcher().AppendEvent(ctx, mainAddr, mDeep); err != nil {
		t.Fatalf("AppendEvent(mDeep) failed: %v", err)
	}

	digestMeta, err := warmSvc.AppendDigestReturningMeta(
		ctx,
		mainAddr,
		"Aside Key Takeaways",
		"Clarified timeline index keys.",
		[]string{"badger", "graph"},
		false,
		[]uuid.UUID{a1.ID, a1Reply.ID},
	)
	if err != nil {
		t.Fatalf("AppendDigestReturningMeta failed: %v", err)
	}
	if digestMeta.ID == uuid.Nil() || digestMeta.Title != "Aside Key Takeaways" {
		t.Fatalf("unexpected returned DigestMeta: %+v", digestMeta)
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

	// 2. Boot a brand-new empty BadgerDB against the same workspaceRoot and call SyncGraphContext(mainAddr)
	// WITHOUT ever explicitly syncing asideAddr. scanBranchLinks must discover asideName via EventBranchJoin
	// on main and rehydrate/fast-forward BOTH main and aside-<uuid> so spliced traversal works on cold boot!
	coldDB := newBranchJoinTestGraph(t)
	coldMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return bjNoopVersioner{}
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

	coldDigests, err := coldDB.GetDigests(ctx, mainAddr)
	if err != nil || len(coldDigests) != 1 || coldDigests[0].ID != digestMeta.ID {
		t.Errorf("expected rehydrated digest %s on coldDB, got %+v (err=%v)", digestMeta.ID, coldDigests, err)
	}

	// 3. Fast-forward case: append one more event onto asideAddr on disk ONLY, then SyncGraphContext(mainAddr)
	// on a fresh BadgerDB that already has main synced behind aside.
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

func TestService_AppendBranchJoinAndDigestValidationErrors(t *testing.T) {
	ctx := context.Background()
	svcNoDispatcher := thinkspace.NewService(nil, bjNoopVersioner{}, t.TempDir(), nil)
	addr := &thinkgraph.ChatAddress{ProjectID: "s", ChatID: "c"}

	if _, err := svcNoDispatcher.AppendBranchJoin(ctx, nil, "", thinkgraph.BranchJoin{}, nil); err == nil {
		t.Errorf("expected error on nil ChatAddress in AppendBranchJoin")
	}
	if _, err := svcNoDispatcher.AppendBranchJoin(ctx, addr, "", thinkgraph.BranchJoin{}, nil); err == nil {
		t.Errorf("expected error on nil dispatcher in AppendBranchJoin")
	}
	if _, err := svcNoDispatcher.AppendDigestReturningMeta(ctx, nil, "T", "S", nil, false, nil); err == nil {
		t.Errorf("expected error on nil ChatAddress in AppendDigestReturningMeta")
	}
	if _, err := svcNoDispatcher.AppendDigestReturningMeta(ctx, addr, "T", "S", nil, false, nil); err == nil {
		t.Errorf("expected error on nil dispatcher in AppendDigestReturningMeta")
	}
}
