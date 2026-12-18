package engine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/internal/engine"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestStoreBrowser_ExploreTreeListEntriesAndGetEntry(t *testing.T) {
	ctx := context.Background()
	rawDB := openTestBadger(t)

	_ = rawDB.Update(func(txn *badger.Txn) error {
		_ = txn.Set([]byte("rec:item:t1:s1:a"), []byte(`{"body":"A"}`))
		_ = txn.Set([]byte("rec:item:t1:s1:b"), []byte(`{"body":"B"}`))
		_ = txn.Set([]byte("rec:item:t2:s1:c"), []byte(`{"body":"C"}`))
		_ = txn.Set([]byte("meta:watermark:t1"), []byte(`{"offset":1}`))
		return nil
	})

	desc, err := schema.ParseYAML([]byte(testNavigatorYAML))
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}

	reg := engine.NewRegistry(engine.Options{})
	if err := reg.Mount("kvstore", rawDB, false, desc); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}

	// Root tree groups by schema namespaces
	tree, err := reg.ExploreTree(ctx, "kvstore", "", ":")
	if err != nil {
		t.Fatalf("ExploreTree failed: %v", err)
	}
	if tree.TotalKeys != 4 || len(tree.Buckets) != 2 {
		t.Fatalf("expected 4 total keys in 2 namespace buckets, got %+v", tree)
	}

	// Paginated ListEntries with cursor
	page1, err := reg.ListEntries(ctx, "kvstore", "rec:item:", "", "", 2, false, false)
	if err != nil || len(page1.Entries) != 2 || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("unexpected page1: %+v (err=%v)", page1, err)
	}
	page2, err := reg.ListEntries(ctx, "kvstore", "rec:item:", "", page1.NextCursor, 2, false, false)
	if err != nil || len(page2.Entries) != 1 || page2.HasMore {
		t.Fatalf("unexpected page2: %+v (err=%v)", page2, err)
	}

	// Filtered ListEntries
	filtered, err := reg.ListEntries(ctx, "kvstore", "", "t2", "", 10, false, true)
	if err != nil || len(filtered.Entries) != 1 || filtered.Entries[0].Key != "rec:item:t2:s1:c" {
		t.Fatalf("unexpected filtered page: %+v (err=%v)", filtered, err)
	}

	// Missing key returns ErrKeyNotFound
	_, err = reg.GetEntry(ctx, "kvstore", "rec:item:missing")
	if !errors.Is(err, engine.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound, got %v", err)
	}
}
