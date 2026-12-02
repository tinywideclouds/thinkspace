package bundle_test

import (
	"context"
	"sync/atomic"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type countingMapbookSpace struct {
	cfg   thinkstate.Config
	calls atomic.Int32
}

func (s *countingMapbookSpace) Config() thinkstate.Config                               { return s.cfg }
func (s *countingMapbookSpace) Verifier() thinkstate.Verifier                           { return nil }
func (s *countingMapbookSpace) Patcher() workbench.Patcher                              { return nil }
func (s *countingMapbookSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *countingMapbookSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}
func (s *countingMapbookSpace) Mapbook() thinkstate.Mapbook { return s }
func (s *countingMapbookSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	n := s.calls.Add(1)
	return map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "snapshot-" + string(rune('0'+n)),
	}, nil
}

func TestBundleAssembler_CachesMapbookByHeadSHAAndInvalidatesOnCommit(t *testing.T) {
	ctx := context.Background()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	var currentSHA atomic.Value
	currentSHA.Store("sha-commit-1")

	assembler := bundle.NewBundleAssembler(nil, graphDB, thinkgraph.NewContextProjecter(), nil, t.TempDir())
	assembler.SetHeadResolver(func(_ context.Context, _ string) string {
		return currentSHA.Load().(string)
	})

	cfg := thinkstate.Config{Name: "golang"}
	cfg.ApplyDefaults()
	space := &countingMapbookSpace{cfg: cfg}

	addr := &thinkgraph.ChatAddress{
		ChatID:    "chat-1",
		ProjectID: "space-1",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	// Seed a catalyst prompt node on the timeline
	catalystEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "What should we work on next?")
	catalystEv.GraphID = addr.GraphID
	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	if err := graphStore.AppendEvent(ctx, addr, catalystEv); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	// Turn 1 compiles Mapbook
	b1, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 1 failed: %v", err)
	}
	// Turn 2 with unchanged HEAD SHA reuses cached Mapbook without calling GenerateLayers again
	b2, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 2 failed: %v", err)
	}
	if space.calls.Load() != 1 || b1.Mapbook.Maps["Structural"] != b2.Mapbook.Maps["Structural"] {
		t.Fatalf("expected 1 GenerateLayers call across unchanged HEAD SHA, got %d", space.calls.Load())
	}

	// Advancing HEAD SHA invalidates cache and recomputes Mapbook
	currentSHA.Store("sha-commit-2")
	b3, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 3 failed: %v", err)
	}
	if space.calls.Load() != 2 || b3.Mapbook.Maps["Structural"] == b1.Mapbook.Maps["Structural"] {
		t.Fatalf("expected cache invalidation on new HEAD SHA, calls=%d", space.calls.Load())
	}
}
