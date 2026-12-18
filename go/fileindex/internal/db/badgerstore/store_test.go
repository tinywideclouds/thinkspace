package badgerstore_test

import (
	"context"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/fileindex/internal/db"
	"github.com/tinywideclouds.com/fileindex/internal/db/badgerstore"
)

func TestStore_PersistLoadBatchDeleteScopeIsolationAndWrapOwnership(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	store, err := badgerstore.Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	err = store.ApplyBatch(ctx, "space:alpha", []db.StoredRecord{
		{
			Path:        "sumerian/ur-3/death-of-ur-nammu.md",
			Size:        512,
			ModTimeNano: 1700000001,
			ContentHash: "sha-1",
			Title:       "The Death of Ur-Nammu",
			Tags:        []string{"ur-3"},
		},
		{
			Path:        "sumerian/ur-3/code-of-ur-nammu.md",
			Size:        640,
			ModTimeNano: 1700000002,
			ContentHash: "sha-2",
			Title:       "The Code of Ur-Nammu",
		},
	}, nil)
	if err != nil {
		t.Fatalf("ApplyBatch(space:alpha) failed: %v", err)
	}

	// Scope with shared prefix ("space") must never bleed into "space:alpha" due to %3A escaping!
	err = store.ApplyBatch(ctx, "space", []db.StoredRecord{
		{
			Path:  "docs/readme.md",
			Title: "Root Space Readme",
		},
	}, nil)
	if err != nil {
		t.Fatalf("ApplyBatch(space) failed: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Re-open from disk to verify durability across process restarts
	reopened, err := badgerstore.Open(dir)
	if err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	alphaDocs, err := reopened.LoadScope(ctx, "space:alpha")
	if err != nil || len(alphaDocs) != 2 {
		t.Fatalf("expected 2 persisted docs in space:alpha, got %d (err=%v)", len(alphaDocs), err)
	}
	if alphaDocs["sumerian/ur-3/death-of-ur-nammu.md"].Title != "The Death of Ur-Nammu" {
		t.Errorf("unexpected persisted record: %+v", alphaDocs["sumerian/ur-3/death-of-ur-nammu.md"])
	}

	plainSpaceDocs, err := reopened.LoadScope(ctx, "space")
	if err != nil || len(plainSpaceDocs) != 1 {
		t.Fatalf("expected strict prefix isolation for 'space' (1 doc), got %d (err=%v)", len(plainSpaceDocs), err)
	}

	// Delete 1 path via ApplyBatch
	if err := reopened.ApplyBatch(ctx, "space:alpha", nil, []string{"sumerian/ur-3/code-of-ur-nammu.md"}); err != nil {
		t.Fatalf("ApplyBatch(delete) failed: %v", err)
	}
	alphaAfterDel, _ := reopened.LoadScope(ctx, "space:alpha")
	if len(alphaAfterDel) != 1 {
		t.Errorf("expected 1 doc remaining after delete, got %d", len(alphaAfterDel))
	}

	// DropScope wipes space:alpha without touching 'space'
	if err := reopened.DropScope(ctx, "space:alpha"); err != nil {
		t.Fatalf("DropScope failed: %v", err)
	}
	alphaAfterDrop, _ := reopened.LoadScope(ctx, "space:alpha")
	plainAfterDrop, _ := reopened.LoadScope(ctx, "space")
	if len(alphaAfterDrop) != 0 || len(plainAfterDrop) != 1 {
		t.Errorf("unexpected state after DropScope: alpha=%d plain=%d", len(alphaAfterDrop), len(plainAfterDrop))
	}

	// Wrap() must not close a caller-owned *badger.DB
	rawDB, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })

	wrapped, err := badgerstore.Wrap(rawDB)
	if err != nil {
		t.Fatalf("Wrap failed: %v", err)
	}
	if err := wrapped.Close(); err != nil {
		t.Fatalf("wrapped.Close failed: %v", err)
	}
	if rawDB.IsClosed() {
		t.Errorf("expected Wrap().Close() not to close caller-owned *badger.DB")
	}
}
