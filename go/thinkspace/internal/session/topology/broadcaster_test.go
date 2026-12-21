package topology_test

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type streamedRecord struct {
	address *thinkgraph.ChatAddress
	node    thinkgraph.Node
}

type mockGraphStreamer struct {
	records []streamedRecord
}

func (m *mockGraphStreamer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	m.records = append(m.records, streamedRecord{address: address, node: node})
}

func setupBroadcasterTest(t *testing.T) (*topology.Broadcaster, *db.BadgerGraph, *thinkgraph.ChatAddress) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	broadcaster := topology.NewBroadcaster(logger, dispatcher, graphDB)

	addr := &thinkgraph.ChatAddress{
		ChatID:    "chat-broadcaster",
		ProjectID: "space-broadcaster",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	return broadcaster, graphDB, addr
}

func TestBroadcaster_NilSafety(t *testing.T) {
	ctx := context.Background()

	var nilBroadcaster *topology.Broadcaster
	if nilBroadcaster.Graph() != nil {
		t.Errorf("expected nil broadcaster Graph() to return nil")
	}

	fromNilSvc := topology.NewBroadcasterFromService(nil, nil)
	if fromNilSvc == nil || fromNilSvc.Graph() != nil {
		t.Fatalf("expected non-nil broadcaster with nil graph from nil service")
	}

	addr := &thinkgraph.ChatAddress{ChatID: "c", ProjectID: "s"}
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "hello")
	if err := fromNilSvc.AppendAndStream(ctx, addr, ev, nil); err != nil {
		t.Errorf("expected AppendAndStream with nil dispatcher/streamer to succeed, got %v", err)
	}

	mut := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  uuid.NewV7(),
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: "updated",
	}
	if err := fromNilSvc.MutateAndStream(ctx, addr, mut, mut.TargetID, nil); err != nil {
		t.Errorf("expected MutateAndStream with nil dispatcher/streamer to succeed, got %v", err)
	}

	fromNilSvc.StreamNode(ctx, addr, uuid.NewV7(), &mockGraphStreamer{})
	fromNilSvc.StreamNode(ctx, addr, uuid.Nil(), &mockGraphStreamer{})
}

func TestBroadcaster_AppendAndStream_InjectsGraphID(t *testing.T) {
	ctx := context.Background()
	broadcaster, graphDB, addr := setupBroadcasterTest(t)
	streamer := &mockGraphStreamer{}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Initial prompt")
	if !ev.GraphID.IsZero() {
		t.Fatalf("expected new event GraphID to start zero")
	}

	if err := broadcaster.AppendAndStream(ctx, addr, ev, streamer); err != nil {
		t.Fatalf("AppendAndStream failed: %v", err)
	}

	if len(streamer.records) != 1 {
		t.Fatalf("expected 1 streamed record, got %d", len(streamer.records))
	}
	if streamer.records[0].node.GraphID != addr.GraphID {
		t.Errorf("expected GraphID %s to be injected onto streamed node, got %s", addr.GraphID, streamer.records[0].node.GraphID)
	}

	nodes, err := graphDB.GetSubGraphTimeline(ctx, addr, addr.GraphID)
	if err != nil || len(nodes) != 1 || nodes[0].ID != ev.ID {
		t.Fatalf("expected persisted node %s in subgraph, got %+v (err=%v)", ev.ID, nodes, err)
	}
}

func TestBroadcaster_AppendWithStateAndStream_PersistsMaterializedState(t *testing.T) {
	ctx := context.Background()
	broadcaster, graphDB, addr := setupBroadcasterTest(t)
	streamer := &mockGraphStreamer{}

	ev := thinkgraph.NewEvent(thinkgraph.EventSystem, "Joined branches")
	stateBytes := []byte(`{"status":2,"summary":"ok"}`)

	if err := broadcaster.AppendWithStateAndStream(ctx, addr, ev, stateBytes, streamer); err != nil {
		t.Fatalf("AppendWithStateAndStream failed: %v", err)
	}

	if len(streamer.records) != 1 {
		t.Fatalf("expected 1 streamed record, got %d", len(streamer.records))
	}
	if string(streamer.records[0].node.MaterializedState) != string(stateBytes) {
		t.Errorf("expected streamed MaterializedState %q, got %q", string(stateBytes), string(streamer.records[0].node.MaterializedState))
	}

	nodes, err := graphDB.GetNodes(ctx, addr, []string{ev.ID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v (len=%d)", err, len(nodes))
	}
	if string(nodes[0].MaterializedState) != string(stateBytes) {
		t.Errorf("expected persisted MaterializedState %q in BadgerGraph, got %q", string(stateBytes), string(nodes[0].MaterializedState))
	}
}

func TestBroadcaster_MutateAndStream_MaterializesAndPropagatesErrors(t *testing.T) {
	ctx := context.Background()
	broadcaster, _, addr := setupBroadcasterTest(t)
	streamer := &mockGraphStreamer{}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Draft text")
	if err := broadcaster.AppendAndStream(ctx, addr, ev, nil); err != nil {
		t.Fatalf("AppendAndStream failed: %v", err)
	}

	mut := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  ev.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: "Revised text",
	}
	if err := broadcaster.MutateAndStream(ctx, addr, mut, ev.ID, streamer); err != nil {
		t.Fatalf("MutateAndStream failed: %v", err)
	}

	if len(streamer.records) != 1 || streamer.records[0].node.Content != "Revised text" {
		t.Fatalf("expected streamer to receive materialized content 'Revised text', got %+v", streamer.records)
	}

	missingID := uuid.NewV7()
	badMut := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  missingID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: "Should fail",
	}
	if err := broadcaster.MutateAndStream(ctx, addr, badMut, missingID, streamer); err == nil {
		t.Errorf("expected error when mutating missing node")
	}
	if len(streamer.records) != 1 {
		t.Errorf("expected no stream emission on failed mutation, got %d records", len(streamer.records))
	}
}
