package engine_test

import (
	"context"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/internal/engine"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func openTestBadger(t *testing.T) *badger.DB {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

const testNavigatorYAML = `
version: 1
store: "thinkgraph"
namespaces:
  - prefix: "node:event"
    label: "Event Nodes"
    segments: ["space", "chat", "id"]
    value_encoding: "json"
    subtitle_field: "content"
    kind_field: "type"
    accent: "indigo"
    edges:
      - name: "edges"
        source_kind: "json_map"
        json_field: "edges"
        target_prefixes: ["node:event"]
        scope_segments: 2
  - prefix: "node:digest"
    label: "Digests"
    segments: ["space", "chat", "id"]
    value_encoding: "json"
    title_field: "title"
    subtitle_field: "summary"
    accent: "amber"
    edges:
      - name: "summarizes"
        source_kind: "json_string_slice"
        json_field: "summarized_events"
        target_prefixes: ["node:event"]
        scope_segments: 2
        dashed: true
  - prefix: "idx:lens"
    label: "Tag Lens Index"
    segments: ["space", "chat", "tag", "id"]
    is_index: true
    accent: "cyan"
    edges:
      - name: "indexes"
        source_kind: "trailing_key_segment"
        target_prefixes: ["node:event", "node:digest"]
        scope_segments: 2
        dashed: true
`

func TestRegistry_ExploreTreeEntriesAndGraphFromYAMLDescriptor(t *testing.T) {
	ctx := context.Background()
	rawDB := openTestBadger(t)

	err := rawDB.Update(func(txn *badger.Txn) error {
		_ = txn.Set(
			[]byte("node:event:epic-nodes:chat-1:ev-1"),
			[]byte(`{"id":"ev-1","type":"prompt","content":"Translate Ur-Nammu","tags":["sumerian"]}`),
		)
		_ = txn.Set(
			[]byte("node:event:epic-nodes:chat-1:ev-2"),
			[]byte(`{"id":"ev-2","type":"model","content":"Susa recension translation","edges":{"parent_id":"ev-1"}}`),
		)
		_ = txn.Set(
			[]byte("node:digest:epic-nodes:chat-1:dig-1"),
			[]byte(`{"id":"dig-1","title":"Ur-Nammu Digest","summary":"Key textual witnesses","tags":["sumerian"],"summarized_events":["ev-1","ev-2"]}`),
		)
		_ = txn.Set([]byte("idx:lens:epic-nodes:chat-1:sumerian:ev-1"), nil)
		_ = txn.Set([]byte("raw:binary:blob-1"), []byte{0x00, 0x89, 0x50, 0x4E})
		return nil
	})
	if err != nil {
		t.Fatalf("seeding badger failed: %v", err)
	}

	desc, err := schema.ParseYAML([]byte(testNavigatorYAML))
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}

	reg := engine.NewRegistry(engine.Options{})
	if err := reg.Mount("thinkgraph", rawDB, false, desc); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}

	tree, err := reg.ExploreTree(ctx, "thinkgraph", "", ":")
	if err != nil || tree.TotalKeys != 5 || len(tree.Buckets) != 4 {
		t.Fatalf("unexpected ExploreTree result: %+v (err=%v)", tree, err)
	}

	page, err := reg.ListEntries(ctx, "thinkgraph", "node:event:", "", 1, false, true)
	if err != nil || len(page.Entries) != 1 || !page.HasMore {
		t.Fatalf("expected 1 entry with HasMore=true, got %+v (err=%v)", page, err)
	}

	binEntry, err := reg.GetEntry(ctx, "thinkgraph", "raw:binary:blob-1")
	if err != nil || binEntry.Encoding != "hex" {
		t.Fatalf("expected hex encoding for NUL-containing payload, got %+v (err=%v)", binEntry, err)
	}

	graphNoIdx, err := reg.BuildGraph(ctx, "thinkgraph", engine.GraphQuery{
		Prefix:         "",
		Hops:           1,
		Limit:          50,
		IncludeIndexes: false,
	})
	if err != nil || len(graphNoIdx.Nodes) != 4 || len(graphNoIdx.Edges) != 3 {
		t.Fatalf("expected 4 primary nodes and 3 edges, got nodes=%d edges=%d (err=%v)",
			len(graphNoIdx.Nodes), len(graphNoIdx.Edges), err)
	}

	seedGraph, err := reg.BuildGraph(ctx, "thinkgraph", engine.GraphQuery{
		SeedKey:        "idx:lens:epic-nodes:chat-1:sumerian:ev-1",
		Hops:           1,
		IncludeIndexes: true,
	})
	if err != nil || len(seedGraph.Nodes) != 2 || len(seedGraph.Edges) != 1 {
		t.Fatalf("expected 2-node index->entity hop graph, got %+v (err=%v)", seedGraph, err)
	}
}
