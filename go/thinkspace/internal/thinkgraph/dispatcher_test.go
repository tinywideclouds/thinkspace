package thinkgraph_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type mockEventWriter struct {
	appendCount int
}

func (m *mockEventWriter) AppendEvent(ctx context.Context, c *thinkgraph.ChatAddress, event thinkgraph.Event) error {
	m.appendCount++
	return nil
}
func (m *mockEventWriter) SaveDigest(ctx context.Context, c *thinkgraph.ChatAddress, digest thinkgraph.DigestMeta) error {
	return nil
}
func (m *mockEventWriter) SaveSpaceContext(ctx context.Context, c *thinkgraph.ChatAddress, spaceCtx thinkgraph.SpaceContext) error {
	return nil
}
func (m *mockEventWriter) SaveMutation(ctx context.Context, c *thinkgraph.ChatAddress, mutation thinkgraph.Mutator) error {
	return nil
}

type failingGraphRepo struct {
	thinkgraph.GraphRepository
	failWrites bool
}

func (r *failingGraphRepo) AppendNode(ctx context.Context, c *thinkgraph.ChatAddress, node thinkgraph.Node) error {
	if r.failWrites {
		return errors.New("badger append failed")
	}
	return nil
}

func (r *failingGraphRepo) SaveDigest(ctx context.Context, c *thinkgraph.ChatAddress, digest thinkgraph.DigestMeta) error {
	if r.failWrites {
		return errors.New("badger digest failed")
	}
	return nil
}

func (r *failingGraphRepo) SaveSpaceContext(ctx context.Context, c *thinkgraph.ChatAddress, sc thinkgraph.SpaceContext) error {
	if r.failWrites {
		return errors.New("badger space context failed")
	}
	return nil
}

func (r *failingGraphRepo) SaveMutation(ctx context.Context, c *thinkgraph.ChatAddress, mut thinkgraph.Mutator) error {
	if r.failWrites {
		return errors.New("badger mutation failed")
	}
	return nil
}

func TestDispatcher_NilSafety(t *testing.T) {
	ctx := context.Background()
	chat := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}
	event := thinkgraph.NewEvent(thinkgraph.EventPrompt, "hello")

	// Test with completely nil sinks (should warn but not panic)
	dispatcher := thinkgraph.NewDispatcher(nil, nil, nil)

	err := dispatcher.AppendEvent(ctx, chat, event)
	if err != nil {
		t.Errorf("expected no error when appending to nil sinks, got %v", err)
	}

	// Test with only Ledger configured
	ledger := &mockEventWriter{}
	dispatcherWithLedger := thinkgraph.NewDispatcher(nil, nil, ledger)

	_ = dispatcherWithLedger.AppendEvent(ctx, chat, event)
	if ledger.appendCount != 1 {
		t.Errorf("expected ledger append count 1, got %d", ledger.appendCount)
	}
}

func TestDispatcher_TracksDirtyStateOnGraphStoreFailure(t *testing.T) {
	ctx := context.Background()
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-dirty",
		ProjectID: "space-1",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName},
	}

	ledger := &mockEventWriter{}
	repo := &failingGraphRepo{failWrites: true}
	store := thinkgraph.NewGraphStore(repo, nil)
	dispatcher := thinkgraph.NewDispatcher(nil, store, ledger)

	if err := dispatcher.AppendEvent(ctx, chat, thinkgraph.NewEvent(thinkgraph.EventPrompt, "hi")); err == nil {
		t.Fatalf("expected AppendEvent to propagate GraphStore error")
	}
	if !dispatcher.NeedsSubGraphSync(chat) {
		t.Errorf("expected NeedsSubGraphSync to be true after GraphStore.AppendEvent failure")
	}
	if dispatcher.NeedsRebuild(chat) {
		t.Errorf("expected NeedsRebuild to remain false for event-only failure")
	}

	dispatcher.MarkSubGraphSynced(chat)
	if dispatcher.NeedsSubGraphSync(chat) {
		t.Errorf("expected MarkSubGraphSynced to clear subgraph dirty state")
	}

	if err := dispatcher.SaveDigest(ctx, chat, thinkgraph.DigestMeta{ID: uuid.NewV7(), Summary: "sum"}); err == nil {
		t.Fatalf("expected SaveDigest to propagate GraphStore error")
	}
	if !dispatcher.NeedsRebuild(chat) || !dispatcher.NeedsSubGraphSync(chat) {
		t.Errorf("expected NeedsRebuild and NeedsSubGraphSync to be true after SaveDigest failure")
	}

	dispatcher.MarkRebuilt(chat)
	if dispatcher.NeedsRebuild(chat) || dispatcher.NeedsSubGraphSync(chat) {
		t.Errorf("expected MarkRebuilt to clear all dirty flags for chat")
	}

	if err := dispatcher.SaveMutation(ctx, chat, thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: uuid.NewV7(), Type: thinkgraph.MutationTombstone, Timestamp: time.Now()},
	}); err == nil {
		t.Fatalf("expected SaveMutation to propagate GraphStore error")
	}
	if !dispatcher.NeedsRebuild(chat) {
		t.Errorf("expected NeedsRebuild to be true after SaveMutation failure")
	}
}
