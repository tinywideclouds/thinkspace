package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const (
	nsEvent        = "node:event"
	nsTimeline     = "idx:timeline"
	nsLens         = "idx:lens"
	nsDigest       = "node:digest"
	nsSpaceContext = "node:space_context"
	nsSyncState    = "meta:sync_state"
	nsArtifactSync = "meta:artifact_sync"

	maxConflictRetries = 32
)

var chatCollections = []string{
	nsEvent, nsTimeline, nsLens, nsDigest, nsSpaceContext, nsSyncState, nsArtifactSync,
}

type tombstonable interface {
	IsTombstoned() bool
}

type artifactWatermarks struct {
	MutationsCount int `json:"mutations_count"`
	DigestsCount   int `json:"digests_count"`
	ContextsCount  int `json:"contexts_count"`
}

type BadgerGraph struct {
	db     *badger.DB
	ownsDB bool
	logger *slog.Logger
}

func NewBadgerGraph(opts badger.Options) (*BadgerGraph, error) {
	rawDB, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to open badger db: %w", err)
	}
	return &BadgerGraph{
		db:     rawDB,
		ownsDB: true,
		logger: slog.Default(),
	}, nil
}

func NewBadgerGraphWithDB(rawDB *badger.DB) (*BadgerGraph, error) {
	if rawDB == nil {
		return nil, errors.New("badger.DB handle is nil")
	}
	return &BadgerGraph{
		db:     rawDB,
		ownsDB: false,
		logger: slog.Default(),
	}, nil
}

// WithLogger attaches a structured logger to BadgerGraph (falling back to slog.Default() when nil).
func (g *BadgerGraph) WithLogger(logger *slog.Logger) *BadgerGraph {
	if g == nil {
		return nil
	}
	if logger == nil {
		g.logger = slog.Default()
	} else {
		g.logger = logger
	}
	return g
}

func (g *BadgerGraph) log() *slog.Logger {
	if g != nil && g.logger != nil {
		return g.logger
	}
	return slog.Default()
}

func (g *BadgerGraph) Close() error {
	if g == nil || g.db == nil || !g.ownsDB {
		return nil
	}
	return g.db.Close()
}

// updateWithRetry executes fn inside a Badger read-write transaction and transparently retries
// optimistic MVCC conflicts (badger.ErrConflict) when concurrent sub-agents update shared sync keys.
func (g *BadgerGraph) updateWithRetry(ctx context.Context, fn func(txn *badger.Txn) error) error {
	var err error
	for attempt := 0; attempt < maxConflictRetries; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		err = g.db.Update(fn)
		if !errors.Is(err, badger.ErrConflict) {
			return err
		}
		if attempt < 4 {
			runtime.Gosched()
			continue
		}
		backoff := time.Duration(attempt-3) * 250 * time.Microsecond
		if ctx != nil {
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		} else {
			time.Sleep(backoff)
		}
	}
	return err
}

func normalizeLensTag(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.TrimPrefix(norm, "#")
	return strings.TrimSpace(norm)
}

func encodeLensTagSegment(raw string) string {
	// Escape '%' and ':' so tags containing colons (e.g. "role:architect") do not collide with prefix delimiters.
	norm := normalizeLensTag(raw)
	if norm == "" {
		return ""
	}
	norm = strings.ReplaceAll(norm, "%", "%25")
	norm = strings.ReplaceAll(norm, ":", "%3A")
	return norm
}

func lensIndexKey(c *thinkgraph.ChatAddress, tagSeg string, id string) []byte {
	return fmt.Appendf(nil, "%s:%s:%s:%s:%s", nsLens, c.ProjectID, c.ChatID, tagSeg, id)
}

func setLensKeys(txn *badger.Txn, c *thinkgraph.ChatAddress, id string, tags []string) error {
	for _, rawTag := range tags {
		seg := encodeLensTagSegment(rawTag)
		if seg == "" {
			continue
		}
		lKey := lensIndexKey(c, seg, id)
		if err := txn.Set(lKey, nil); err != nil {
			return fmt.Errorf("setting lens index %s: %w", string(lKey), err)
		}
	}
	return nil
}

func deleteLensKeys(txn *badger.Txn, c *thinkgraph.ChatAddress, id string, tags []string) error {
	for _, rawTag := range tags {
		if seg := encodeLensTagSegment(rawTag); seg != "" {
			lKey := lensIndexKey(c, seg, id)
			if err := txn.Delete(lKey); err != nil && !errors.Is(err, badger.ErrKeyNotFound) {
				return fmt.Errorf("deleting lens index %s: %w", string(lKey), err)
			}
		}
		// Clean up any legacy unencoded tag key written prior to colon-escaping.
		legacyKey := fmt.Appendf(nil, "%s:%s:%s:%s:%s", nsLens, c.ProjectID, c.ChatID, rawTag, id)
		if err := txn.Delete(legacyKey); err != nil && !errors.Is(err, badger.ErrKeyNotFound) {
			return fmt.Errorf("deleting legacy lens index %s: %w", string(legacyKey), err)
		}
	}
	return nil
}

func syncStateKey(c *thinkgraph.ChatAddress) []byte {
	dirName := thinkgraph.ResolveLogDirName(c.Name)
	return fmt.Appendf(nil, "%s:%s:%s:%s", nsSyncState, c.ProjectID, c.ChatID, dirName)
}

func artifactSyncKey(c *thinkgraph.ChatAddress) []byte {
	return fmt.Appendf(nil, "%s:%s:%s", nsArtifactSync, c.ProjectID, c.ChatID)
}

func readArtifactWatermarks(txn *badger.Txn, c *thinkgraph.ChatAddress) (artifactWatermarks, bool, error) {
	item, err := txn.Get(artifactSyncKey(c))
	if errors.Is(err, badger.ErrKeyNotFound) {
		return artifactWatermarks{}, false, nil
	}
	if err != nil {
		return artifactWatermarks{}, false, err
	}
	var wm artifactWatermarks
	if valErr := item.Value(func(val []byte) error {
		return json.Unmarshal(val, &wm)
	}); valErr != nil {
		return artifactWatermarks{}, false, valErr
	}
	return wm, true, nil
}

func writeArtifactWatermarks(txn *badger.Txn, c *thinkgraph.ChatAddress, wm artifactWatermarks) error {
	encoded, err := json.Marshal(wm)
	if err != nil {
		return fmt.Errorf("marshaling artifact watermarks: %w", err)
	}
	return txn.Set(artifactSyncKey(c), encoded)
}

func bumpArtifactWatermarks(
	txn *badger.Txn,
	c *thinkgraph.ChatAddress,
	deltaMutations int,
	deltaDigests int,
	deltaContexts int,
) error {
	if deltaMutations == 0 && deltaDigests == 0 && deltaContexts == 0 {
		return nil
	}
	wm, _, err := readArtifactWatermarks(txn, c)
	if err != nil {
		return fmt.Errorf("reading artifact watermarks: %w", err)
	}
	wm.MutationsCount += deltaMutations
	wm.DigestsCount += deltaDigests
	wm.ContextsCount += deltaContexts
	return writeArtifactWatermarks(txn, c, wm)
}

func timelineIndexKey(c *thinkgraph.ChatAddress, node thinkgraph.Node) []byte {
	graphIDStr := node.GraphID.String()
	if node.GraphID.IsZero() {
		graphIDStr = "c:legacy"
	}
	return fmt.Appendf(nil, "%s:%s:%s:%s:%019d:%s", nsTimeline, c.ProjectID, c.ChatID, graphIDStr, node.Timestamp.UnixNano(), node.ID.String())
}

func extractTrailingKeySegment(key []byte) (string, bool) {
	keyStr := string(key)
	idx := strings.LastIndexByte(keyStr, ':')
	if idx <= 0 || idx+1 >= len(keyStr) {
		return "", false
	}
	return keyStr[idx+1:], true
}

func scanPrefix[T tombstonable](ctx context.Context, txn *badger.Txn, prefix []byte, filter func(T) bool) ([]T, error) {
	var results []T
	it := txn.NewIterator(badger.DefaultIteratorOptions)
	defer it.Close()

	for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := it.Item().Value(func(val []byte) error {
			var item T
			if unmarshalErr := json.Unmarshal(val, &item); unmarshalErr != nil {
				return fmt.Errorf("unmarshaling item at key %s: %w", string(it.Item().Key()), unmarshalErr)
			}
			if item.IsTombstoned() {
				return nil
			}
			if filter == nil || filter(item) {
				results = append(results, item)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return results, nil
}

func (g *BadgerGraph) AppendNode(ctx context.Context, c *thinkgraph.ChatAddress, node thinkgraph.Node) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, node.ID.String())
	timelineKey := timelineIndexKey(c, node)

	nodeData, err := json.Marshal(node)
	if err != nil {
		return fmt.Errorf("failed to marshal node: %w", err)
	}

	g.log().DebugContext(ctx, "BadgerDB appending node", "key", string(nodeKey))

	sKey := syncStateKey(c)

	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		existingItem, getErr := txn.Get(nodeKey)
		if getErr != nil && !errors.Is(getErr, badger.ErrKeyNotFound) {
			return fmt.Errorf("checking existing node %s: %w", node.ID, getErr)
		}
		isNewNode := errors.Is(getErr, badger.ErrKeyNotFound)

		// If replacing an existing node, clean up any prior timeline/lens index keys first.
		if !isNewNode {
			var prevNode thinkgraph.Node
			if valErr := existingItem.Value(func(val []byte) error {
				return json.Unmarshal(val, &prevNode)
			}); valErr == nil {
				prevTLKey := timelineIndexKey(c, prevNode)
				if string(prevTLKey) != string(timelineKey) || node.Detached {
					if delErr := txn.Delete(prevTLKey); delErr != nil && !errors.Is(delErr, badger.ErrKeyNotFound) {
						return fmt.Errorf("deleting previous timeline key: %w", delErr)
					}
				}
				if delErr := deleteLensKeys(txn, c, prevNode.ID.String(), prevNode.Tags); delErr != nil {
					return delErr
				}
			}
		}

		if err := txn.Set(nodeKey, nodeData); err != nil {
			return err
		}
		if !node.Detached {
			if err := txn.Set(timelineKey, nil); err != nil {
				return err
			}
			if err := setLensKeys(txn, c, node.ID.String(), node.Tags); err != nil {
				return err
			}
		}

		// Keep branch event counts aligned with the physical ledger inside the same transaction
		// while leaving chat-wide artifact counts isolated on nsArtifactSync.
		if isNewNode {
			manifest := thinkgraph.LedgerManifest{ActiveShard: "00000.jsonl"}
			syncItem, syncErr := txn.Get(sKey)
			if syncErr == nil {
				if valErr := syncItem.Value(func(val []byte) error {
					return json.Unmarshal(val, &manifest)
				}); valErr != nil {
					return fmt.Errorf("unmarshaling sync state for %s: %w", string(sKey), valErr)
				}
			} else if !errors.Is(syncErr, badger.ErrKeyNotFound) {
				return fmt.Errorf("reading sync state for %s: %w", string(sKey), syncErr)
			}

			manifest.EventCount++
			manifest.TotalEvents++
			manifest.MutationsCount = 0
			manifest.DigestsCount = 0
			manifest.ContextsCount = 0

			syncData, marshalErr := json.Marshal(manifest)
			if marshalErr != nil {
				return fmt.Errorf("marshaling sync state: %w", marshalErr)
			}
			if err := txn.Set(sKey, syncData); err != nil {
				return fmt.Errorf("updating sync state: %w", err)
			}
		}

		return nil
	})
}

func (g *BadgerGraph) SaveDigest(ctx context.Context, c *thinkgraph.ChatAddress, digest thinkgraph.DigestMeta) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsDigest, c.ProjectID, c.ChatID, digest.ID.String())
	nodeData, err := json.Marshal(digest)
	if err != nil {
		return fmt.Errorf("failed to marshal digest: %w", err)
	}

	g.log().DebugContext(ctx, "BadgerDB saving digest", "key", string(nodeKey), "is_sticky", digest.IsSticky)

	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		existing, getErr := txn.Get(nodeKey)
		if getErr != nil && !errors.Is(getErr, badger.ErrKeyNotFound) {
			return fmt.Errorf("checking existing digest %s: %w", digest.ID, getErr)
		}
		isNewDigest := errors.Is(getErr, badger.ErrKeyNotFound)

		if !isNewDigest {
			var prev thinkgraph.DigestMeta
			if existing.Value(func(val []byte) error { return json.Unmarshal(val, &prev) }) == nil {
				if delErr := deleteLensKeys(txn, c, prev.ID.String(), prev.Tags); delErr != nil {
					return delErr
				}
			}
		}
		if err := txn.Set(nodeKey, nodeData); err != nil {
			return err
		}
		if !digest.Detached {
			if err := setLensKeys(txn, c, digest.ID.String(), digest.Tags); err != nil {
				return err
			}
		}
		if isNewDigest {
			if err := bumpArtifactWatermarks(txn, c, 0, 1, 0); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *BadgerGraph) SaveSpaceContext(ctx context.Context, c *thinkgraph.ChatAddress, spaceCtx thinkgraph.SpaceContext) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsSpaceContext, c.ProjectID, c.ChatID, spaceCtx.ID.String())
	nodeData, err := json.Marshal(spaceCtx)
	if err != nil {
		return fmt.Errorf("failed to marshal space context: %w", err)
	}

	g.log().DebugContext(ctx, "BadgerDB saving space context", "key", string(nodeKey))

	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		existing, getErr := txn.Get(nodeKey)
		if getErr != nil && !errors.Is(getErr, badger.ErrKeyNotFound) {
			return fmt.Errorf("checking existing space context %s: %w", spaceCtx.ID, getErr)
		}
		isNewContext := errors.Is(getErr, badger.ErrKeyNotFound)

		if !isNewContext {
			var prev thinkgraph.SpaceContext
			if existing.Value(func(val []byte) error { return json.Unmarshal(val, &prev) }) == nil {
				if delErr := deleteLensKeys(txn, c, prev.ID.String(), prev.Tags); delErr != nil {
					return delErr
				}
			}
		}
		if err := txn.Set(nodeKey, nodeData); err != nil {
			return err
		}
		if !spaceCtx.Detached {
			if err := setLensKeys(txn, c, spaceCtx.ID.String(), spaceCtx.Tags); err != nil {
				return err
			}
		}
		if isNewContext {
			if err := bumpArtifactWatermarks(txn, c, 0, 0, 1); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *BadgerGraph) SaveMutation(ctx context.Context, c *thinkgraph.ChatAddress, mutation thinkgraph.Mutator) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}
	if mutation == nil {
		return fmt.Errorf("mutation is nil")
	}

	g.log().DebugContext(ctx, "BadgerDB applying mutation", "type", mutation.EventType(), "target_id", mutation.Target().String())

	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		evKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, mutation.Target().String())
		item, err := txn.Get(evKey)
		if err == nil {
			if applyErr := item.Value(func(val []byte) error {
				var node thinkgraph.Node
				if unmarshalErr := json.Unmarshal(val, &node); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling target node %s: %w", mutation.Target(), unmarshalErr)
				}

				switch m := mutation.(type) {
				case thinkgraph.TombstoneMutation:
					node.Tombstoned = true
				case thinkgraph.DetachMutation:
					node.Detached = true
					if m.Reason != "" {
						if node.Metadata == nil {
							node.Metadata = make(map[string]string)
						}
						node.Metadata["detach_reason"] = m.Reason
					}
					tlKey := timelineIndexKey(c, node)
					if delErr := txn.Delete(tlKey); delErr != nil && !errors.Is(delErr, badger.ErrKeyNotFound) {
						return fmt.Errorf("deleting timeline index %s: %w", string(tlKey), delErr)
					}
					if delErr := deleteLensKeys(txn, c, node.ID.String(), node.Tags); delErr != nil {
						return delErr
					}
				case thinkgraph.RestoreMutation:
					if !node.Detached {
						node.Tombstoned = false
					}
				case thinkgraph.ContentMutation:
					node.Content = m.Content
				case thinkgraph.StateMutation:
					node.MaterializedState = m.State
					if m.Content != "" {
						node.Content = m.Content
					}
				case thinkgraph.MetadataMutation:
					if node.Metadata == nil {
						node.Metadata = make(map[string]string)
					}
					for k, v := range m.Metadata {
						node.Metadata[k] = v
					}
				case thinkgraph.TagsMutation:
					if delErr := deleteLensKeys(txn, c, node.ID.String(), node.Tags); delErr != nil {
						return delErr
					}
					node.Tags = append([]string(nil), m.Tags...)
					if !node.Detached {
						if setErr := setLensKeys(txn, c, node.ID.String(), node.Tags); setErr != nil {
							return setErr
						}
					}
				}

				data, marshalErr := json.Marshal(node)
				if marshalErr != nil {
					return fmt.Errorf("marshaling mutated node %s: %w", mutation.Target(), marshalErr)
				}
				return txn.Set(evKey, data)
			}); applyErr != nil {
				return applyErr
			}
			return bumpArtifactWatermarks(txn, c, 1, 0, 0)
		}
		if !errors.Is(err, badger.ErrKeyNotFound) {
			return fmt.Errorf("reading event node %s: %w", mutation.Target(), err)
		}

		dKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsDigest, c.ProjectID, c.ChatID, mutation.Target().String())
		item, err = txn.Get(dKey)
		if err == nil {
			if applyErr := item.Value(func(val []byte) error {
				var d thinkgraph.DigestMeta
				if unmarshalErr := json.Unmarshal(val, &d); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling target digest %s: %w", mutation.Target(), unmarshalErr)
				}

				switch m := mutation.(type) {
				case thinkgraph.TombstoneMutation:
					d.Tombstoned = true
				case thinkgraph.DetachMutation:
					d.Detached = true
					if delErr := deleteLensKeys(txn, c, d.ID.String(), d.Tags); delErr != nil {
						return delErr
					}
				case thinkgraph.RestoreMutation:
					if !d.Detached {
						d.Tombstoned = false
					}
				case thinkgraph.ContentMutation:
					d.Summary = m.Content
				case thinkgraph.TagsMutation:
					if delErr := deleteLensKeys(txn, c, d.ID.String(), d.Tags); delErr != nil {
						return delErr
					}
					d.Tags = append([]string(nil), m.Tags...)
					if !d.Detached {
						if setErr := setLensKeys(txn, c, d.ID.String(), d.Tags); setErr != nil {
							return setErr
						}
					}
				}

				data, marshalErr := json.Marshal(d)
				if marshalErr != nil {
					return fmt.Errorf("marshaling mutated digest %s: %w", mutation.Target(), marshalErr)
				}
				return txn.Set(dKey, data)
			}); applyErr != nil {
				return applyErr
			}
			return bumpArtifactWatermarks(txn, c, 1, 0, 0)
		}
		if !errors.Is(err, badger.ErrKeyNotFound) {
			return fmt.Errorf("reading digest %s: %w", mutation.Target(), err)
		}

		scKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsSpaceContext, c.ProjectID, c.ChatID, mutation.Target().String())
		item, err = txn.Get(scKey)
		if err == nil {
			if applyErr := item.Value(func(val []byte) error {
				var sc thinkgraph.SpaceContext
				if unmarshalErr := json.Unmarshal(val, &sc); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling target space context %s: %w", mutation.Target(), unmarshalErr)
				}

				switch m := mutation.(type) {
				case thinkgraph.TombstoneMutation:
					sc.Tombstoned = true
				case thinkgraph.DetachMutation:
					sc.Detached = true
					if delErr := deleteLensKeys(txn, c, sc.ID.String(), sc.Tags); delErr != nil {
						return delErr
					}
				case thinkgraph.RestoreMutation:
					if !sc.Detached {
						sc.Tombstoned = false
					}
				case thinkgraph.ContentMutation:
					sc.Content = m.Content
				case thinkgraph.TagsMutation:
					if delErr := deleteLensKeys(txn, c, sc.ID.String(), sc.Tags); delErr != nil {
						return delErr
					}
					sc.Tags = append([]string(nil), m.Tags...)
					if !sc.Detached {
						if setErr := setLensKeys(txn, c, sc.ID.String(), sc.Tags); setErr != nil {
							return setErr
						}
					}
				}

				data, marshalErr := json.Marshal(sc)
				if marshalErr != nil {
					return fmt.Errorf("marshaling mutated space context %s: %w", mutation.Target(), marshalErr)
				}
				return txn.Set(scKey, data)
			}); applyErr != nil {
				return applyErr
			}
			return bumpArtifactWatermarks(txn, c, 1, 0, 0)
		}
		if !errors.Is(err, badger.ErrKeyNotFound) {
			return fmt.Errorf("reading space context %s: %w", mutation.Target(), err)
		}

		return fmt.Errorf("target node %s not found in read graph for mutation", mutation.Target())
	})
}

func (g *BadgerGraph) ClearChatGraph(ctx context.Context, c *thinkgraph.ChatAddress) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	g.log().DebugContext(ctx, "BadgerDB wiping chat graph", "chat_id", c.ChatID, "space_id", c.ProjectID)
	for _, ns := range chatCollections {
		prefix := fmt.Appendf(nil, "%s:%s:%s:", ns, c.ProjectID, c.ChatID)
		if err := g.db.DropPrefix(prefix); err != nil {
			return fmt.Errorf("failed to drop prefix %s: %w", string(prefix), err)
		}
	}

	// Clean up chat-wide singleton keys (nsArtifactSync and any legacy chat-wide nsSyncState key).
	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		for _, singletonKey := range [][]byte{
			artifactSyncKey(c),
			fmt.Appendf(nil, "%s:%s:%s", nsSyncState, c.ProjectID, c.ChatID),
		} {
			if err := txn.Delete(singletonKey); err != nil && !errors.Is(err, badger.ErrKeyNotFound) {
				return fmt.Errorf("failed to delete singleton %s: %w", string(singletonKey), err)
			}
		}
		return nil
	})
}

func (g *BadgerGraph) GetSubGraphTimeline(ctx context.Context, c *thinkgraph.ChatAddress, graphID thinkgraph.GraphID) ([]thinkgraph.Node, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	var nodes []thinkgraph.Node

	graphIDStr := graphID.String()
	if graphID.IsZero() {
		graphIDStr = "c:legacy"
	}

	prefix := fmt.Appendf(nil, "%s:%s:%s:%s:", nsTimeline, c.ProjectID, c.ChatID, graphIDStr)

	err := g.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false // key-only secondary index
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			eventID, ok := extractTrailingKeySegment(it.Item().Key())
			if !ok {
				continue
			}

			nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, eventID)
			nodeItem, getErr := txn.Get(nodeKey)
			if getErr != nil {
				if errors.Is(getErr, badger.ErrKeyNotFound) {
					continue
				}
				return fmt.Errorf("reading timeline node %s: %w", eventID, getErr)
			}
			if valErr := nodeItem.Value(func(val []byte) error {
				var node thinkgraph.Node
				if unmarshalErr := json.Unmarshal(val, &node); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling timeline node %s: %w", eventID, unmarshalErr)
				}
				if !node.IsHidden() {
					nodes = append(nodes, node)
				}
				return nil
			}); valErr != nil {
				return valErr
			}
		}
		return nil
	})
	return nodes, err
}

func (g *BadgerGraph) GetSubGraphTimelinePage(ctx context.Context, c *thinkgraph.ChatAddress, graphID thinkgraph.GraphID, cursor string, limit int) ([]thinkgraph.Node, string, bool, error) {
	if c == nil {
		return nil, "", false, fmt.Errorf("chat address is nil")
	}
	if limit <= 0 {
		return nil, "", false, nil
	}

	var nodes []thinkgraph.Node
	var hasMore bool
	var nextCursor string

	graphIDStr := graphID.String()
	if graphID.IsZero() {
		graphIDStr = "c:legacy"
	}

	prefix := fmt.Appendf(nil, "%s:%s:%s:%s:", nsTimeline, c.ProjectID, c.ChatID, graphIDStr)

	err := g.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Reverse = true
		opts.PrefetchValues = false // key-only secondary index
		it := txn.NewIterator(opts)
		defer it.Close()

		var seekPrefix []byte
		if cursor != "" {
			nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, cursor)
			item, err := txn.Get(nodeKey)
			if err != nil {
				return fmt.Errorf("cursor event not found: %w", err)
			}
			var node thinkgraph.Node
			if valErr := item.Value(func(val []byte) error {
				return json.Unmarshal(val, &node)
			}); valErr != nil {
				return fmt.Errorf("decoding cursor event %s: %w", cursor, valErr)
			}
			seekPrefix = fmt.Appendf(nil, "%s:%s:%s:%s:%019d:%s", nsTimeline, c.ProjectID, c.ChatID, graphIDStr, node.Timestamp.UnixNano(), node.ID.String())
		} else {
			seekPrefix = slices.Concat(prefix, []byte{0xFF})
		}

		count := 0
		for it.Seek(seekPrefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			eventID, ok := extractTrailingKeySegment(it.Item().Key())
			if !ok {
				continue
			}

			if count >= limit {
				hasMore = true
				nextCursor = eventID
				break
			}

			nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, eventID)
			nodeItem, getErr := txn.Get(nodeKey)
			if getErr != nil {
				if errors.Is(getErr, badger.ErrKeyNotFound) {
					continue
				}
				return fmt.Errorf("reading timeline page node %s: %w", eventID, getErr)
			}
			if valErr := nodeItem.Value(func(val []byte) error {
				var node thinkgraph.Node
				if unmarshalErr := json.Unmarshal(val, &node); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling timeline page node %s: %w", eventID, unmarshalErr)
				}
				if !node.IsHidden() {
					nodes = append(nodes, node)
					count++
				}
				return nil
			}); valErr != nil {
				return valErr
			}
		}
		return nil
	})
	if err != nil {
		return nil, "", false, err
	}

	for i, j := 0, len(nodes)-1; i < j; i, j = i+1, j-1 {
		nodes[i], nodes[j] = nodes[j], nodes[i]
	}

	return nodes, nextCursor, hasMore, nil
}

func (g *BadgerGraph) WalkSubGraphReverse(ctx context.Context, c *thinkgraph.ChatAddress, graphID thinkgraph.GraphID, startCursor string, fn func(thinkgraph.Node) bool) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	graphIDStr := graphID.String()
	if graphID.IsZero() {
		graphIDStr = "c:legacy"
	}
	prefix := fmt.Appendf(nil, "%s:%s:%s:%s:", nsTimeline, c.ProjectID, c.ChatID, graphIDStr)

	return g.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Reverse = true
		opts.PrefetchValues = false // key-only secondary index
		it := txn.NewIterator(opts)
		defer it.Close()

		var seekPrefix []byte
		if startCursor != "" {
			nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, startCursor)
			item, err := txn.Get(nodeKey)
			if err == nil {
				var node thinkgraph.Node
				if valErr := item.Value(func(val []byte) error { return json.Unmarshal(val, &node) }); valErr != nil {
					return fmt.Errorf("decoding start cursor node %s: %w", startCursor, valErr)
				}
				seekPrefix = fmt.Appendf(nil, "%s:%s:%s:%s:%019d:%s", nsTimeline, c.ProjectID, c.ChatID, graphIDStr, node.Timestamp.UnixNano(), node.ID.String())
			} else if errors.Is(err, badger.ErrKeyNotFound) {
				seekPrefix = slices.Concat(prefix, []byte{0xFF})
			} else {
				return fmt.Errorf("reading start cursor node %s: %w", startCursor, err)
			}
		} else {
			seekPrefix = slices.Concat(prefix, []byte{0xFF})
		}

		for it.Seek(seekPrefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			eventID, ok := extractTrailingKeySegment(it.Item().Key())
			if !ok {
				continue
			}

			nodeKey := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, eventID)
			nodeItem, getErr := txn.Get(nodeKey)
			if getErr != nil {
				if errors.Is(getErr, badger.ErrKeyNotFound) {
					continue
				}
				return fmt.Errorf("reading walked node %s: %w", eventID, getErr)
			}

			var node thinkgraph.Node
			if valErr := nodeItem.Value(func(val []byte) error {
				return json.Unmarshal(val, &node)
			}); valErr != nil {
				return fmt.Errorf("unmarshaling walked node %s: %w", eventID, valErr)
			}

			if !node.IsHidden() {
				if !fn(node) {
					break
				}
			}
		}
		return nil
	})
}

func (g *BadgerGraph) GetLenses(ctx context.Context, c *thinkgraph.ChatAddress, tag string) (thinkgraph.LensResult, error) {
	if c == nil {
		return thinkgraph.LensResult{}, fmt.Errorf("chat address is nil")
	}

	var result thinkgraph.LensResult
	tagSeg := encodeLensTagSegment(tag)
	if tagSeg == "" {
		return result, nil
	}
	prefix := fmt.Appendf(nil, "%s:%s:%s:%s:", nsLens, c.ProjectID, c.ChatID, tagSeg)

	err := g.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false // key-only secondary index
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			eventID, ok := extractTrailingKeySegment(it.Item().Key())
			if !ok {
				continue
			}

			item, getErr := txn.Get(fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, eventID))
			if getErr == nil {
				if valErr := item.Value(func(val []byte) error {
					var node thinkgraph.Node
					if unmarshalErr := json.Unmarshal(val, &node); unmarshalErr != nil {
						return fmt.Errorf("unmarshaling lens node %s: %w", eventID, unmarshalErr)
					}
					if !node.IsHidden() {
						result.Nodes = append(result.Nodes, node)
					}
					return nil
				}); valErr != nil {
					return valErr
				}
				continue
			} else if !errors.Is(getErr, badger.ErrKeyNotFound) {
				return fmt.Errorf("reading lens node %s: %w", eventID, getErr)
			}

			item, getErr = txn.Get(fmt.Appendf(nil, "%s:%s:%s:%s", nsDigest, c.ProjectID, c.ChatID, eventID))
			if getErr == nil {
				if valErr := item.Value(func(val []byte) error {
					var d thinkgraph.DigestMeta
					if unmarshalErr := json.Unmarshal(val, &d); unmarshalErr != nil {
						return fmt.Errorf("unmarshaling lens digest %s: %w", eventID, unmarshalErr)
					}
					if !d.IsTombstoned() {
						result.Digests = append(result.Digests, d)
					}
					return nil
				}); valErr != nil {
					return valErr
				}
				continue
			} else if !errors.Is(getErr, badger.ErrKeyNotFound) {
				return fmt.Errorf("reading lens digest %s: %w", eventID, getErr)
			}

			item, getErr = txn.Get(fmt.Appendf(nil, "%s:%s:%s:%s", nsSpaceContext, c.ProjectID, c.ChatID, eventID))
			if getErr == nil {
				if valErr := item.Value(func(val []byte) error {
					var sc thinkgraph.SpaceContext
					if unmarshalErr := json.Unmarshal(val, &sc); unmarshalErr != nil {
						return fmt.Errorf("unmarshaling lens space context %s: %w", eventID, unmarshalErr)
					}
					if !sc.IsTombstoned() {
						result.SpaceContexts = append(result.SpaceContexts, sc)
					}
					return nil
				}); valErr != nil {
					return valErr
				}
			} else if !errors.Is(getErr, badger.ErrKeyNotFound) {
				return fmt.Errorf("reading lens space context %s: %w", eventID, getErr)
			}
		}
		return nil
	})
	return result, err
}

func (g *BadgerGraph) GetStickyDigests(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	g.log().DebugContext(ctx, "BadgerDB querying sticky digests")
	var digests []thinkgraph.DigestMeta
	err := g.db.View(func(txn *badger.Txn) error {
		var err error
		digests, err = scanPrefix[thinkgraph.DigestMeta](ctx, txn, fmt.Appendf(nil, "%s:%s:%s:", nsDigest, c.ProjectID, c.ChatID), func(d thinkgraph.DigestMeta) bool {
			return d.IsSticky
		})
		return err
	})
	return digests, err
}

func (g *BadgerGraph) GetDigests(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	prefix := fmt.Appendf(nil, "%s:%s:%s:", nsDigest, c.ProjectID, c.ChatID)
	g.log().DebugContext(ctx, "BadgerDB querying digests", "prefix", string(prefix))

	var digests []thinkgraph.DigestMeta
	err := g.db.View(func(txn *badger.Txn) error {
		var err error
		digests, err = scanPrefix[thinkgraph.DigestMeta](ctx, txn, prefix, nil)
		return err
	})
	return digests, err
}

func (g *BadgerGraph) GetSpaceContexts(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.SpaceContext, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	g.log().DebugContext(ctx, "BadgerDB querying space contexts")
	var contexts []thinkgraph.SpaceContext
	err := g.db.View(func(txn *badger.Txn) error {
		var err error
		contexts, err = scanPrefix[thinkgraph.SpaceContext](ctx, txn, fmt.Appendf(nil, "%s:%s:%s:", nsSpaceContext, c.ProjectID, c.ChatID), nil)
		return err
	})
	return contexts, err
}

func (g *BadgerGraph) GetNodes(ctx context.Context, c *thinkgraph.ChatAddress, ids []string) ([]thinkgraph.Node, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	var nodes []thinkgraph.Node
	err := g.db.View(func(txn *badger.Txn) error {
		for _, id := range ids {
			key := fmt.Appendf(nil, "%s:%s:%s:%s", nsEvent, c.ProjectID, c.ChatID, id)
			item, err := txn.Get(key)
			if err != nil {
				if errors.Is(err, badger.ErrKeyNotFound) {
					continue
				}
				return fmt.Errorf("reading node %s: %w", id, err)
			}

			if valErr := item.Value(func(val []byte) error {
				var node thinkgraph.Node
				if unmarshalErr := json.Unmarshal(val, &node); unmarshalErr != nil {
					return fmt.Errorf("unmarshaling node %s: %w", id, unmarshalErr)
				}
				if !node.IsHidden() {
					nodes = append(nodes, node)
				}
				return nil
			}); valErr != nil {
				return valErr
			}
		}
		return nil
	})
	return nodes, err
}

func (g *BadgerGraph) GetSyncState(ctx context.Context, c *thinkgraph.ChatAddress) (*thinkgraph.LedgerManifest, error) {
	if c == nil {
		return nil, fmt.Errorf("chat address is nil")
	}

	var manifest thinkgraph.LedgerManifest
	key := syncStateKey(c)

	err := g.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get(key)
		if err != nil {
			return err
		}
		if valErr := item.Value(func(val []byte) error {
			if err := json.Unmarshal(val, &manifest); err != nil {
				return fmt.Errorf("failed to unmarshal sync state: %w", err)
			}
			return nil
		}); valErr != nil {
			return valErr
		}

		wm, hasWM, wmErr := readArtifactWatermarks(txn, c)
		if wmErr != nil {
			return fmt.Errorf("reading artifact watermarks: %w", wmErr)
		}
		if hasWM {
			manifest.MutationsCount = wm.MutationsCount
			manifest.DigestsCount = wm.DigestsCount
			manifest.ContextsCount = wm.ContextsCount
		}
		return nil
	})

	if errors.Is(err, badger.ErrKeyNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &manifest, nil
}

func (g *BadgerGraph) SetSyncState(ctx context.Context, c *thinkgraph.ChatAddress, manifest thinkgraph.LedgerManifest) error {
	if c == nil {
		return fmt.Errorf("chat address is nil")
	}

	key := syncStateKey(c)
	branchView := thinkgraph.LedgerManifest{
		ActiveShard: manifest.ActiveShard,
		EventCount:  manifest.EventCount,
		TotalEvents: manifest.TotalEvents,
	}
	data, err := json.Marshal(branchView)
	if err != nil {
		return fmt.Errorf("failed to marshal sync state: %w", err)
	}

	return g.updateWithRetry(ctx, func(txn *badger.Txn) error {
		if err := txn.Set(key, data); err != nil {
			return err
		}
		if manifest.MutationsCount > 0 || manifest.DigestsCount > 0 || manifest.ContextsCount > 0 {
			return writeArtifactWatermarks(txn, c, artifactWatermarks{
				MutationsCount: manifest.MutationsCount,
				DigestsCount:   manifest.DigestsCount,
				ContextsCount:  manifest.ContextsCount,
			})
		}
		return nil
	})
}
