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
)

func TestService_DirtyRebuildRestoresJoinedAsideBranchesToo(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	baseGraphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = baseGraphDB.Close() })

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

	_, err = svc.AppendBranchJoin(ctx, mainAddr, "Spliced", thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1.ID,
		Mode:          thinkgraph.BranchJoinSplice,
	}, nil)
	if err != nil {
		t.Fatalf("AppendBranchJoin failed: %v", err)
	}

	// Simulate partial dual-write failure on main so NeedsRebuild(mainAddr) becomes true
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
}
