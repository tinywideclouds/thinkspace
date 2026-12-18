package engine_test

import (
	"context"
	"encoding/base64"
	"fmt"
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
store: "kvstore"
namespaces:
  - prefix: "rec:item"
    label: "Stream Items"
    segments: ["tenant", "stream", "id"]
    value_encoding: "json"
    priority: 20
    subtitle_field: "body"
    kind_field: "kind"
    accent: "indigo"
    edges:
      - name: "edges"
        source_kind: "json_map"
        json_field: "edges"
        target_prefixes: ["rec:item"]
        scope_segments: 2
      - name: "fork_from"
        source_kind: "json_field"
        json_field: "payload.fork_id"
        target_prefixes: ["rec:item"]
        scope_segments: 2
        dashed: true
  - prefix: "rec:summary"
    label: "Summaries"
    segments: ["tenant", "stream", "id"]
    value_encoding: "json"
    priority: 10
    title_field: "title"
    accent: "amber"
    edges:
      - name: "covers"
        source_kind: "json_string_slice"
        json_field: "covered_ids"
        target_prefixes: ["rec:item"]
        scope_segments: 2
        dashed: true
  - prefix: "idx:order"
    label: "Ordered Stream Index"
    segments: ["tenant", "stream", "partition", "seq", "id"]
    is_index: true
    sequence_edge:
      label: "next"
      group_segments: 3
      target_prefixes: ["rec:item"]
      scope_segments: 2
      only_if_unlinked: true
      dashed: true
  - prefix: "idx:tag"
    label: "Tag Index"
    segments: ["tenant", "stream", "tag", "id"]
    is_index: true
    edges:
      - name: "tags"
        source_kind: "trailing_key_segment"
        target_prefixes: ["rec:item"]
        scope_segments: 2
        dashed: true
  - prefix: "meta:watermark"
    label: "Watermarks"
    include_in_graph: false
`

func TestGraphBuilder_SequenceOrderingDeduplicationAndExplicitBrowse(t *testing.T) {
	ctx := context.Background()
	rawDB := openTestBadger(t)

	b64Payload := base64.StdEncoding.EncodeToString([]byte(`{"fork_id":"z-first"}`))

	err := rawDB.Update(func(txn *badger.Txn) error {
		_ = txn.Set([]byte("meta:watermark:t1:s1"), []byte(`{"offset":42}`))
		_ = txn.Set([]byte("rec:item:t1:s1:z-first"), []byte(`{"id":"z-first","kind":"entry","body":"First"}`))
		_ = txn.Set([]byte("rec:item:t1:s1:a-second"), []byte(`{"id":"a-second","kind":"entry","body":"Second"}`))
		_ = txn.Set([]byte("rec:item:t1:s1:m-third"), []byte(fmt.Sprintf(`{"id":"m-third","kind":"join","body":"Third","payload":%q}`, b64Payload)))
		_ = txn.Set([]byte("rec:item:t2:s9:other"), []byte(`{"id":"other","kind":"entry","body":"Other tenant"}`))

		_ = txn.Set([]byte("idx:order:t1:s1:pA:0001:z-first"), nil)
		_ = txn.Set([]byte("idx:order:t1:s1:pA:0002:a-second"), nil)
		_ = txn.Set([]byte("idx:order:t1:s1:pA:0003:m-third"), nil)
		_ = txn.Set([]byte("idx:order:t1:s1:pB:0001:m-third"), nil)
		_ = txn.Set([]byte("idx:order:t1:s1:pB:0002:a-second"), nil)

		_ = txn.Set([]byte("idx:tag:t1:s1:alpha:z-first"), nil)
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
	if err := reg.Mount("kvstore", rawDB, false, desc); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}

	// 1. Tight limit picks contiguous ordered items (z-first, a-second) rather than alphabetical UUIDs
	tightSnap, err := reg.BuildGraph(ctx, "kvstore", engine.GraphQuery{
		Filter:         "t1",
		Hops:           0,
		Limit:          2,
		IncludeIndexes: false,
	})
	if err != nil {
		t.Fatalf("BuildGraph(limit=2) failed: %v", err)
	}
	if len(tightSnap.Nodes) != 2 || len(tightSnap.Edges) != 1 {
		t.Fatalf("expected 2 contiguous ordered nodes and 1 sequence edge, got %d nodes, %d edges: %+v", len(tightSnap.Nodes), len(tightSnap.Edges), tightSnap)
	}

	// 2. Browsing directly into `idx:order:` projects resolved targets and caps a-second to one sequence parent
	idxOrderSnap, err := reg.BuildGraph(ctx, "kvstore", engine.GraphQuery{
		Prefix:         "idx:order:t1:",
		Hops:           1,
		Limit:          50,
		IncludeIndexes: false,
	})
	if err != nil {
		t.Fatalf("BuildGraph(idx:order:) failed: %v", err)
	}
	if len(idxOrderSnap.Nodes) != 3 {
		t.Fatalf("expected 3 target nodes, got %d", len(idxOrderSnap.Nodes))
	}
	aSecondParents := 0
	for _, e := range idxOrderSnap.Edges {
		if e.SourceKey == "rec:item:t1:s1:a-second" && e.Label == "next" {
			aSecondParents++
		}
	}
	if aSecondParents != 1 {
		t.Fatalf("expected a-second to have exactly 1 'next' parent across partitions, got %d (%+v)", aSecondParents, idxOrderSnap.Edges)
	}

	// 3. Explicit browse into non-sequence index (`idx:tag:`) renders index + target
	idxTagSnap, err := reg.BuildGraph(ctx, "kvstore", engine.GraphQuery{
		Prefix:         "idx:tag:t1:",
		Hops:           1,
		Limit:          50,
		IncludeIndexes: false,
	})
	if err != nil {
		t.Fatalf("BuildGraph(idx:tag:) failed: %v", err)
	}
	if len(idxTagSnap.Nodes) != 2 || len(idxTagSnap.Edges) != 1 {
		t.Fatalf("expected 2 nodes and 1 edge, got %d nodes, %d edges", len(idxTagSnap.Nodes), len(idxTagSnap.Edges))
	}

	// 4. Explicit browse into `meta:watermark:` (include_in_graph: false) renders those records
	metaSnap, err := reg.BuildGraph(ctx, "kvstore", engine.GraphQuery{
		Prefix: "meta:watermark:",
		Limit:  50,
	})
	if err != nil {
		t.Fatalf("BuildGraph(meta:watermark:) failed: %v", err)
	}
	if len(metaSnap.Nodes) != 1 || metaSnap.Nodes[0].Key != "meta:watermark:t1:s1" {
		t.Fatalf("expected 1 meta:watermark node, got %+v", metaSnap.Nodes)
	}
}
