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

func TestEdgeExtractor_ExtractsJSONMapSliceDotPathAndTrailingKeyEdges(t *testing.T) {
	ctx := context.Background()
	rawDB := openTestBadger(t)

	b64Payload := base64.StdEncoding.EncodeToString([]byte(`{"fork_id":"i1"}`))

	err := rawDB.Update(func(txn *badger.Txn) error {
		_ = txn.Set([]byte("rec:item:t1:s1:i1"), []byte(`{"id":"i1","body":"root"}`))
		_ = txn.Set([]byte("rec:item:t1:s1:i2"), []byte(fmt.Sprintf(
			`{"id":"i2","edges":{"parent_id":"i1"},"payload":%q}`, b64Payload,
		)))
		_ = txn.Set([]byte("rec:summary:t1:s1:sum1"), []byte(`{"title":"Sum","covered_ids":["i1","i2"]}`))
		_ = txn.Set([]byte("idx:tag:t1:s1:alpha:i1"), nil)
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

	rec, err := reg.GetEntry(ctx, "kvstore", "rec:item:t1:s1:i2")
	if err != nil {
		t.Fatalf("GetEntry(i2) failed: %v", err)
	}
	if len(rec.ExtractedEdges) != 2 {
		t.Fatalf("expected 2 edges (parent_id + fork_from), got %+v", rec.ExtractedEdges)
	}

	sumRec, err := reg.GetEntry(ctx, "kvstore", "rec:summary:t1:s1:sum1")
	if err != nil {
		t.Fatalf("GetEntry(sum1) failed: %v", err)
	}
	if len(sumRec.ExtractedEdges) != 2 {
		t.Fatalf("expected 2 covered_ids edges, got %+v", sumRec.ExtractedEdges)
	}

	idxRec, err := reg.GetEntry(ctx, "kvstore", "idx:tag:t1:s1:alpha:i1")
	if err != nil {
		t.Fatalf("GetEntry(idx:tag) failed: %v", err)
	}
	if len(idxRec.ExtractedEdges) != 1 || idxRec.ExtractedEdges[0].TargetKey != "rec:item:t1:s1:i1" {
		t.Fatalf("expected 1 trailing_key_segment edge to i1, got %+v", idxRec.ExtractedEdges)
	}
}
