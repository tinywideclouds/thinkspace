package thinkgraph

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
)

// Dispatcher routes write operations to both the append-only Ledger and the stateful GraphStore.
// If a GraphStore write fails after FileLedger succeeds, Dispatcher records the chat or subgraph
// as dirty so Service.SyncGraphContext can self-heal the read index before the next read.
type Dispatcher struct {
	logger     *slog.Logger
	graphStore *GraphStore
	ledger     EventWriter

	mu             sync.Mutex
	dirtyRebuild   map[string]bool
	dirtySubgraphs map[string]bool
}

func NewDispatcher(logger *slog.Logger, graphStore *GraphStore, ledger EventWriter) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	if graphStore == nil {
		logger.Warn("Dispatcher initialized without a GraphStore sink. Graph projections will not be updated.")
	}
	if ledger == nil {
		logger.Warn("Dispatcher initialized without a Ledger sink. Persistent event log will not be updated.")
	}

	return &Dispatcher{
		logger:         logger,
		graphStore:     graphStore,
		ledger:         ledger,
		dirtyRebuild:   make(map[string]bool),
		dirtySubgraphs: make(map[string]bool),
	}
}

func chatDirtyKey(c *ChatAddress) string {
	return c.ProjectID + ":" + c.ChatID
}

func subGraphDirtyKey(c *ChatAddress) string {
	return chatDirtyKey(c) + ":" + ResolveLogDirName(c.Name)
}

func (d *Dispatcher) markSubGraphDirty(c *ChatAddress) {
	if d == nil || c == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dirtySubgraphs[subGraphDirtyKey(c)] = true
}

func (d *Dispatcher) markChatRebuildDirty(c *ChatAddress) {
	if d == nil || c == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dirtyRebuild[chatDirtyKey(c)] = true
}

// NeedsRebuild reports whether a non-event ledger artifact (digest, space context, or mutation)
// was written to disk without succeeding in the GraphStore.
func (d *Dispatcher) NeedsRebuild(c *ChatAddress) bool {
	if d == nil || c == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dirtyRebuild[chatDirtyKey(c)]
}

// NeedsSubGraphSync reports whether an event append succeeded on disk but failed in the GraphStore.
func (d *Dispatcher) NeedsSubGraphSync(c *ChatAddress) bool {
	if d == nil || c == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	cKey := chatDirtyKey(c)
	return d.dirtyRebuild[cKey] || d.dirtySubgraphs[subGraphDirtyKey(c)]
}

// MarkRebuilt clears all pending rebuild and subgraph dirty flags for the chat after a successful Rebuild.
func (d *Dispatcher) MarkRebuilt(c *ChatAddress) {
	if d == nil || c == nil {
		return
	}
	cKey := chatDirtyKey(c)
	prefix := cKey + ":"

	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.dirtyRebuild, cKey)
	for k := range d.dirtySubgraphs {
		if strings.HasPrefix(k, prefix) {
			delete(d.dirtySubgraphs, k)
		}
	}
}

// MarkSubGraphSynced clears the dirty sync flag for a single subgraph after FastForward or Verify.
func (d *Dispatcher) MarkSubGraphSynced(c *ChatAddress) {
	if d == nil || c == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.dirtySubgraphs, subGraphDirtyKey(c))
}

func (d *Dispatcher) AppendEvent(ctx context.Context, c *ChatAddress, event Event) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	// Shadow the event locally to safely apply structural identities without mutating pass-by-value inputs
	ev := event
	if ev.GraphID.IsZero() {
		ev.GraphID = c.GraphID
	}

	if d.ledger != nil {
		if err := d.ledger.AppendEvent(ctx, c, ev); err != nil {
			return fmt.Errorf("ledger append failed: %w", err)
		}
	}
	if d.graphStore != nil {
		if err := d.graphStore.AppendEvent(ctx, c, ev); err != nil {
			d.markSubGraphDirty(c)
			return fmt.Errorf("graph store append failed: %w", err)
		}
	}
	return nil
}

func (d *Dispatcher) SaveDigest(ctx context.Context, c *ChatAddress, digest DigestMeta) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	if d.ledger != nil {
		if err := d.ledger.SaveDigest(ctx, c, digest); err != nil {
			return fmt.Errorf("ledger save digest failed: %w", err)
		}
	}
	if d.graphStore != nil {
		if err := d.graphStore.SaveDigest(ctx, c, digest); err != nil {
			d.markChatRebuildDirty(c)
			return fmt.Errorf("graph store save digest failed: %w", err)
		}
	}
	return nil
}

func (d *Dispatcher) SaveSpaceContext(ctx context.Context, c *ChatAddress, spaceCtx SpaceContext) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	if d.ledger != nil {
		if err := d.ledger.SaveSpaceContext(ctx, c, spaceCtx); err != nil {
			return fmt.Errorf("ledger save space context failed: %w", err)
		}
	}
	if d.graphStore != nil {
		if err := d.graphStore.SaveSpaceContext(ctx, c, spaceCtx); err != nil {
			d.markChatRebuildDirty(c)
			return fmt.Errorf("graph store save space context failed: %w", err)
		}
	}
	return nil
}

func (d *Dispatcher) SaveMutation(ctx context.Context, c *ChatAddress, mutation Mutator) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	if d.ledger != nil {
		if err := d.ledger.SaveMutation(ctx, c, mutation); err != nil {
			return fmt.Errorf("ledger save mutation failed: %w", err)
		}
	}
	if d.graphStore != nil {
		if err := d.graphStore.SaveMutation(ctx, c, mutation); err != nil {
			d.markChatRebuildDirty(c)
			return fmt.Errorf("graph store save mutation failed: %w", err)
		}
	}
	return nil
}

func (d *Dispatcher) GraphStore() *GraphStore {
	return d.graphStore
}
