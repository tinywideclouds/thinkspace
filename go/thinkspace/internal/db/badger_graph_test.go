package db_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func setupTestGraph(t *testing.T) *db.BadgerGraph {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graph, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("Failed to initialize in-memory badger graph: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graph.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})
	return graph
}

func TestBadgerGraph_AppendAndGetTimeline(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()

	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-123",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	node1 := thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "First event")}
	node1.Tags = []string{"init"}
	node1.Timestamp = time.Now().Add(-1 * time.Hour)
	node1.GraphID = graphID

	node2 := thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Second event")}
	node2.Tags = []string{"response", "init"}
	node2.Timestamp = time.Now()
	node2.GraphID = graphID

	if err := graph.AppendNode(ctx, chat, node1); err != nil {
		t.Fatalf("Failed to append node 1: %v", err)
	}
	if err := graph.AppendNode(ctx, chat, node2); err != nil {
		t.Fatalf("Failed to append node 2: %v", err)
	}

	timeline, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil {
		t.Fatalf("Failed to get timeline: %v", err)
	}

	if len(timeline) != 2 {
		t.Fatalf("Expected 2 nodes in timeline, got %d", len(timeline))
	}
}

func TestBadgerGraph_GetTimelinePage(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-page",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	var nodes []thinkgraph.Node
	for i := 0; i < 5; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("Event %d", i))
		ev.Timestamp = time.Now().Add(time.Duration(i) * time.Minute)
		ev.GraphID = graphID
		node := thinkgraph.Node{Event: ev}
		if err := graph.AppendNode(ctx, chat, node); err != nil {
			t.Fatalf("AppendNode %d failed: %v", i, err)
		}
		nodes = append(nodes, node)
	}

	page1, nextCursor, hasMore, err := graph.GetSubGraphTimelinePage(ctx, chat, graphID, "", 2)
	if err != nil {
		t.Fatalf("Failed to fetch page 1: %v", err)
	}
	if len(page1) != 2 {
		t.Fatalf("Expected 2 nodes, got %d", len(page1))
	}
	if !hasMore {
		t.Fatalf("Expected hasMore to be true")
	}
	if page1[1].ID != nodes[4].ID || page1[0].ID != nodes[3].ID {
		t.Fatalf("Expected latest 2 nodes, got %s and %s", page1[0].Content, page1[1].Content)
	}

	page2, nextCursor2, hasMore2, err := graph.GetSubGraphTimelinePage(ctx, chat, graphID, nextCursor, 2)
	if err != nil {
		t.Fatalf("Failed to fetch page 2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("Expected 2 nodes, got %d", len(page2))
	}
	if !hasMore2 {
		t.Fatalf("Expected hasMore to be true")
	}
	if page2[1].ID != nodes[2].ID || page2[0].ID != nodes[1].ID {
		t.Fatalf("Expected older 2 nodes, got %s and %s", page2[0].Content, page2[1].Content)
	}

	page3, _, hasMore3, err := graph.GetSubGraphTimelinePage(ctx, chat, graphID, nextCursor2, 2)
	if err != nil {
		t.Fatalf("Failed to fetch page 3: %v", err)
	}
	if len(page3) != 1 {
		t.Fatalf("Expected 1 node, got %d", len(page3))
	}
	if hasMore3 {
		t.Fatalf("Expected hasMore to be false")
	}
	if page3[0].ID != nodes[0].ID {
		t.Fatalf("Expected oldest node, got %s", page3[0].Content)
	}
}

func TestBadgerGraph_Mutations_TombstoneAndUpdate(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-mutations",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Will be deleted")
	ev1.GraphID = graphID
	node1 := thinkgraph.Node{Event: ev1}

	ev2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Will be updated")
	ev2.GraphID = graphID
	node2 := thinkgraph.Node{Event: ev2}

	if err := graph.AppendNode(ctx, chat, node1); err != nil {
		t.Fatalf("AppendNode 1 failed: %v", err)
	}
	if err := graph.AppendNode(ctx, chat, node2); err != nil {
		t.Fatalf("AppendNode 2 failed: %v", err)
	}

	t1, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || len(t1) != 2 {
		t.Fatalf("Expected 2 nodes baseline, got %d (err=%v)", len(t1), err)
	}

	mut1 := thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  node1.ID,
			Type:      thinkgraph.MutationTombstone,
			Timestamp: time.Now(),
		},
	}
	if err := graph.SaveMutation(ctx, chat, mut1); err != nil {
		t.Fatalf("Failed to save tombstone mutation: %v", err)
	}

	t2, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || len(t2) != 1 || t2[0].ID != node2.ID {
		t.Fatalf("Tombstoned node was not filtered out of timeline (err=%v)", err)
	}

	mut2 := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  node2.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now(),
		},
		Content: "Updated content!",
	}
	if err := graph.SaveMutation(ctx, chat, mut2); err != nil {
		t.Fatalf("SaveMutation ContentMutation failed: %v", err)
	}

	t3, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || t3[0].Content != "Updated content!" {
		t.Errorf("Mutation update failed, content is: %s (err=%v)", t3[0].Content, err)
	}

	mut3 := thinkgraph.RestoreMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  node1.ID,
			Type:      thinkgraph.MutationRestore,
			Timestamp: time.Now(),
		},
	}
	if err := graph.SaveMutation(ctx, chat, mut3); err != nil {
		t.Fatalf("SaveMutation RestoreMutation failed: %v", err)
	}

	t4, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || len(t4) != 2 {
		t.Fatalf("Failed to restore tombstoned node (err=%v)", err)
	}
}

func TestBadgerGraph_TombstoneFiltersDigestsAndSpaceContexts(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-tombstone-artifacts",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	digest := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Obsolete digest",
		Tags:     []string{"arch"},
		IsSticky: true,
	}
	if err := graph.SaveDigest(ctx, chat, digest); err != nil {
		t.Fatalf("SaveDigest failed: %v", err)
	}

	sc := thinkgraph.SpaceContext{
		ID:      uuid.NewV7(),
		Content: "Obsolete rule",
		Tags:    []string{"arch"},
	}
	if err := graph.SaveSpaceContext(ctx, chat, sc); err != nil {
		t.Fatalf("SaveSpaceContext failed: %v", err)
	}

	if err := graph.SaveMutation(ctx, chat, thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: digest.ID, Type: thinkgraph.MutationTombstone, Timestamp: time.Now()},
	}); err != nil {
		t.Fatalf("Tombstone digest failed: %v", err)
	}
	if err := graph.SaveMutation(ctx, chat, thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: sc.ID, Type: thinkgraph.MutationTombstone, Timestamp: time.Now()},
	}); err != nil {
		t.Fatalf("Tombstone space context failed: %v", err)
	}

	digests, err := graph.GetDigests(ctx, chat)
	if err != nil || len(digests) != 0 {
		t.Errorf("expected tombstoned digest to be excluded from GetDigests, got %+v (err=%v)", digests, err)
	}
	sticky, err := graph.GetStickyDigests(ctx, chat)
	if err != nil || len(sticky) != 0 {
		t.Errorf("expected tombstoned digest to be excluded from GetStickyDigests, got %+v (err=%v)", sticky, err)
	}
	contexts, err := graph.GetSpaceContexts(ctx, chat)
	if err != nil || len(contexts) != 0 {
		t.Errorf("expected tombstoned space context to be excluded from GetSpaceContexts, got %+v (err=%v)", contexts, err)
	}
}

func TestBadgerGraph_Mutations_StateAndCombinedContentUpdate(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-state-mutations",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Flow Node")
	ev1.GraphID = graphID
	node1 := thinkgraph.Node{Event: ev1}
	if err := graph.AppendNode(ctx, chat, node1); err != nil {
		t.Fatalf("AppendNode failed: %v", err)
	}

	stateBytes := []byte(`{"status":"running"}`)
	mut := thinkgraph.StateMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  node1.ID,
			Type:      thinkgraph.MutationState,
			Timestamp: time.Now(),
		},
		State: stateBytes,
	}

	if err := graph.SaveMutation(ctx, chat, mut); err != nil {
		t.Fatalf("SaveMutation failed: %v", err)
	}

	t1, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}
	if string(t1[0].MaterializedState) != string(stateBytes) {
		t.Errorf("State mutation update failed, got %s", string(t1[0].MaterializedState))
	}
	if t1[0].Content != "Flow Node" {
		t.Errorf("Expected Content to remain 'Flow Node' when StateMutation.Content is empty, got %q", t1[0].Content)
	}

	// Combined StateMutation with Content updates both atomically
	completedState := []byte(`{"status":"completed"}`)
	combinedMut := thinkgraph.StateMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  node1.ID,
			Type:      thinkgraph.MutationState,
			Timestamp: time.Now(),
		},
		Content: "Flow Completed Summary",
		State:   completedState,
	}
	if err := graph.SaveMutation(ctx, chat, combinedMut); err != nil {
		t.Fatalf("SaveMutation combined failed: %v", err)
	}

	t2, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}
	if t2[0].Content != "Flow Completed Summary" || string(t2[0].MaterializedState) != string(completedState) {
		t.Errorf("Expected combined state+content update, got content=%q state=%s", t2[0].Content, string(t2[0].MaterializedState))
	}
}

func TestBadgerGraph_SyncStatePerSubGraphAndClear(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()

	mainID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-sync-isolation",
		ProjectID: "test-space",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainID},
	}

	flowID := thinkgraph.NewGraphID(thinkgraph.PrefixFlow)
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-sync-isolation",
		ProjectID: "test-space",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.FlowSubGraphName(flowID.UUID), GraphID: flowID},
	}

	// Append 2 events to main and 1 event to flow subgraph; their sync states must remain isolated
	for i := 0; i < 2; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("main-%d", i))
		ev.GraphID = mainID
		if err := graph.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: ev}); err != nil {
			t.Fatalf("AppendNode(main) failed: %v", err)
		}
	}

	flowEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "flow-0")
	flowEv.GraphID = flowID
	if err := graph.AppendNode(ctx, flowAddr, thinkgraph.Node{Event: flowEv}); err != nil {
		t.Fatalf("AppendNode(flow) failed: %v", err)
	}

	// Re-appending an existing node ID must be idempotent for TotalEvents
	if err := graph.AppendNode(ctx, flowAddr, thinkgraph.Node{Event: flowEv}); err != nil {
		t.Fatalf("idempotent AppendNode(flow) failed: %v", err)
	}

	mainSync, err := graph.GetSyncState(ctx, mainAddr)
	if err != nil || mainSync == nil || mainSync.TotalEvents != 2 {
		t.Fatalf("expected main sync TotalEvents=2, got %+v (err=%v)", mainSync, err)
	}

	flowSync, err := graph.GetSyncState(ctx, flowAddr)
	if err != nil || flowSync == nil || flowSync.TotalEvents != 1 {
		t.Fatalf("expected flow sync TotalEvents=1, got %+v (err=%v)", flowSync, err)
	}

	// ClearChatGraph must clear sync state across all branches/subgraphs
	if err := graph.ClearChatGraph(ctx, mainAddr); err != nil {
		t.Fatalf("ClearChatGraph failed: %v", err)
	}
	if clearedMain, _ := graph.GetSyncState(ctx, mainAddr); clearedMain != nil {
		t.Errorf("expected main sync state to be cleared, got %+v", clearedMain)
	}
	if clearedFlow, _ := graph.GetSyncState(ctx, flowAddr); clearedFlow != nil {
		t.Errorf("expected flow sync state to be cleared, got %+v", clearedFlow)
	}
}

func TestBadgerGraph_GetLenses(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-lenses",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Query DB")
	ev1.Tags = []string{"database", "backend"}
	ev1.GraphID = graphID
	node1 := thinkgraph.Node{Event: ev1}

	digestID := uuid.NewV7()
	digest := thinkgraph.DigestMeta{
		ID:      digestID,
		Summary: "DB Schema decided",
		Tags:    []string{"database"},
	}

	spaceCtxID := uuid.NewV7()
	spaceCtx := thinkgraph.SpaceContext{
		ID:      spaceCtxID,
		Content: "Always use PostgreSQL",
		Tags:    []string{"database"},
	}

	if err := graph.AppendNode(ctx, chat, node1); err != nil {
		t.Fatalf("AppendNode failed: %v", err)
	}
	if err := graph.SaveDigest(ctx, chat, digest); err != nil {
		t.Fatalf("SaveDigest failed: %v", err)
	}
	if err := graph.SaveSpaceContext(ctx, chat, spaceCtx); err != nil {
		t.Fatalf("SaveSpaceContext failed: %v", err)
	}

	result, err := graph.GetLenses(ctx, chat, "database")
	if err != nil {
		t.Fatalf("GetLenses failed: %v", err)
	}

	if len(result.Nodes) != 1 || result.Nodes[0].ID != node1.ID {
		t.Errorf("Lens failed to return correct Node")
	}
	if len(result.Digests) != 1 || result.Digests[0].ID != digest.ID {
		t.Errorf("Lens failed to return correct Digest")
	}
	if len(result.SpaceContexts) != 1 || result.SpaceContexts[0].ID != spaceCtx.ID {
		t.Errorf("Lens failed to return correct SpaceContext")
	}
}

func TestBadgerGraph_Mutations_TagsAndLensReindex(t *testing.T) {
	graph := setupTestGraph(t)
	ctx := context.Background()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-tag-mutations",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Add auth middleware")
	ev.Tags = []string{"setup"}
	ev.GraphID = graphID
	if err := graph.AppendNode(ctx, chat, thinkgraph.Node{Event: ev}); err != nil {
		t.Fatalf("AppendNode failed: %v", err)
	}

	mut := thinkgraph.TagsMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  ev.ID,
			Type:      thinkgraph.MutationTags,
			Timestamp: time.Now(),
		},
		Tags: []string{"auth", "middleware"},
	}
	if err := graph.SaveMutation(ctx, chat, mut); err != nil {
		t.Fatalf("SaveMutation TagsMutation failed: %v", err)
	}

	nodes, err := graph.GetNodes(ctx, chat, []string{ev.ID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	if len(nodes[0].Tags) != 2 || nodes[0].Tags[0] != "auth" || nodes[0].Tags[1] != "middleware" {
		t.Errorf("expected updated tags [auth middleware], got %v", nodes[0].Tags)
	}

	authLens, err := graph.GetLenses(ctx, chat, "auth")
	if err != nil || len(authLens.Nodes) != 1 || authLens.Nodes[0].ID != ev.ID {
		t.Errorf("expected node to be indexed under new 'auth' lens, got %+v (err=%v)", authLens, err)
	}

	staleLens, err := graph.GetLenses(ctx, chat, "setup")
	if err != nil || len(staleLens.Nodes) != 0 {
		t.Errorf("expected stale 'setup' lens entry to be removed, got %+v (err=%v)", staleLens, err)
	}
}

func TestBadgerGraph_DetachExcisesIndexesPreservesCursorAndSurvivesRebuild(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	graph := setupTestGraph(t)
	store := thinkgraph.NewGraphStore(graph, nil)
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(nil, store, ledger)

	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-detach",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: graphID,
		},
	}

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 1")
	ev1.Tags = []string{"keep"}
	ev1.GraphID = graphID
	time.Sleep(2 * time.Millisecond)

	evMid := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 2 (will be detached)")
	evMid.Tags = []string{"noise"}
	evMid.GraphID = graphID
	time.Sleep(2 * time.Millisecond)

	ev3 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Turn 3")
	ev3.Tags = []string{"keep"}
	ev3.GraphID = graphID

	for _, ev := range []thinkgraph.Event{ev1, evMid, ev3} {
		if err := dispatcher.AppendEvent(ctx, chat, ev); err != nil {
			t.Fatalf("AppendEvent failed: %v", err)
		}
	}

	// Hard-detach evMid via Dispatcher (dual-writes to mutations/ + BadgerDB)
	detachMut := thinkgraph.DetachMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  evMid.ID,
			Type:      thinkgraph.MutationDetach,
			Timestamp: time.Now().UTC(),
		},
		Reason: "aborted experiment",
	}
	if err := dispatcher.SaveMutation(ctx, chat, detachMut); err != nil {
		t.Fatalf("SaveMutation(DetachMutation) failed: %v", err)
	}

	// RestoreMutation must NOT revive a hard-detached node
	restoreMut := thinkgraph.RestoreMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  evMid.ID,
			Type:      thinkgraph.MutationRestore,
			Timestamp: time.Now().UTC().Add(time.Millisecond),
		},
	}
	if err := dispatcher.SaveMutation(ctx, chat, restoreMut); err != nil {
		t.Fatalf("SaveMutation(RestoreMutation) failed: %v", err)
	}

	// 1. Timeline, GetNodes, and Lens crawls completely exclude evMid
	tl, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || len(tl) != 2 || tl[0].ID != ev1.ID || tl[1].ID != ev3.ID {
		t.Fatalf("expected [ev1, ev3] after detach, got %+v (err=%v)", tl, err)
	}
	lensNoise, err := graph.GetLenses(ctx, chat, "noise")
	if err != nil || len(lensNoise.Nodes) != 0 {
		t.Errorf("expected 'noise' lens index to be excised, got %+v (err=%v)", lensNoise, err)
	}
	directLookup, err := graph.GetNodes(ctx, chat, []string{evMid.ID.String()})
	if err != nil || len(directLookup) != 0 {
		t.Errorf("expected GetNodes to omit detached node, got %+v (err=%v)", directLookup, err)
	}

	// 2. Seeking from a cursor pointing to the detached node still paginates older turns cleanly
	pageFromDetachedCursor, _, _, err := graph.GetSubGraphTimelinePage(ctx, chat, graphID, evMid.ID.String(), 5)
	if err != nil || len(pageFromDetachedCursor) != 1 || pageFromDetachedCursor[0].ID != ev1.ID {
		t.Errorf("expected cursor seek at detached node to return older ev1 cleanly, got %+v (err=%v)", pageFromDetachedCursor, err)
	}

	// 3. Rehydrator.Rebuild replays DetachMutation deterministically from disk
	rehydrator := thinkgraph.NewRehydrator(store, workspaceRoot)
	if err := rehydrator.Rebuild(ctx, chat); err != nil {
		t.Fatalf("Rehydrator.Rebuild failed: %v", err)
	}

	rebuiltTL, err := graph.GetSubGraphTimeline(ctx, chat, graphID)
	if err != nil || len(rebuiltTL) != 2 || rebuiltTL[0].ID != ev1.ID || rebuiltTL[1].ID != ev3.ID {
		t.Fatalf("expected rebuilt timeline [ev1, ev3], got %+v (err=%v)", rebuiltTL, err)
	}
}
