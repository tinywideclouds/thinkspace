package thinkgraph_test

import (
	"context"
	"sort"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type memGraphRepo struct {
	mu       sync.RWMutex
	nodes    map[uuid.UUID]thinkgraph.Node
	digests  map[uuid.UUID]thinkgraph.DigestMeta
	contexts map[uuid.UUID]thinkgraph.SpaceContext
	syncs    map[string]thinkgraph.LedgerManifest
}

func newMemGraphRepo() *memGraphRepo {
	return &memGraphRepo{
		nodes:    make(map[uuid.UUID]thinkgraph.Node),
		digests:  make(map[uuid.UUID]thinkgraph.DigestMeta),
		contexts: make(map[uuid.UUID]thinkgraph.SpaceContext),
		syncs:    make(map[string]thinkgraph.LedgerManifest),
	}
}

func (m *memGraphRepo) Close() error { return nil }

func (m *memGraphRepo) AppendNode(_ context.Context, c *thinkgraph.ChatAddress, node thinkgraph.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.nodes[node.ID]
	m.nodes[node.ID] = node
	if c != nil && !existed {
		dir := thinkgraph.ResolveLogDirName(c.Name)
		man := m.syncs[dir]
		if man.ActiveShard == "" {
			man.ActiveShard = "00000.jsonl"
		}
		man.EventCount++
		man.TotalEvents++
		m.syncs[dir] = man
	}
	return nil
}

func (m *memGraphRepo) SaveDigest(_ context.Context, _ *thinkgraph.ChatAddress, d thinkgraph.DigestMeta) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.digests[d.ID] = d
	return nil
}

func (m *memGraphRepo) SaveSpaceContext(_ context.Context, _ *thinkgraph.ChatAddress, sc thinkgraph.SpaceContext) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contexts[sc.ID] = sc
	return nil
}

func (m *memGraphRepo) SaveMutation(_ context.Context, _ *thinkgraph.ChatAddress, mut thinkgraph.Mutator) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if node, ok := m.nodes[mut.Target()]; ok {
		switch typed := mut.(type) {
		case thinkgraph.TombstoneMutation:
			node.Tombstoned = true
		case thinkgraph.DetachMutation:
			node.Detached = true
		case thinkgraph.RestoreMutation:
			if !node.Detached {
				node.Tombstoned = false
			}
		case thinkgraph.ContentMutation:
			node.Content = typed.Content
		case thinkgraph.StateMutation:
			node.MaterializedState = typed.State
			if typed.Content != "" {
				node.Content = typed.Content
			}
		case thinkgraph.MetadataMutation:
			if node.Metadata == nil {
				node.Metadata = make(map[string]string)
			}
			for k, v := range typed.Metadata {
				node.Metadata[k] = v
			}
		case thinkgraph.TagsMutation:
			node.Tags = append([]string(nil), typed.Tags...)
		}
		m.nodes[mut.Target()] = node
	}
	return nil
}

func (m *memGraphRepo) ClearChatGraph(_ context.Context, _ *thinkgraph.ChatAddress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.nodes)
	clear(m.digests)
	clear(m.contexts)
	clear(m.syncs)
	return nil
}

func (m *memGraphRepo) sortedTimelineLocked(graphID thinkgraph.GraphID) []thinkgraph.Node {
	var out []thinkgraph.Node
	for _, n := range m.nodes {
		if n.IsHidden() {
			continue
		}
		if n.GraphID == graphID {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Timestamp.Equal(out[j].Timestamp) {
			return out[i].ID.String() < out[j].ID.String()
		}
		return out[i].Timestamp.Before(out[j].Timestamp)
	})
	return out
}

func (m *memGraphRepo) GetSubGraphTimeline(_ context.Context, _ *thinkgraph.ChatAddress, graphID thinkgraph.GraphID) ([]thinkgraph.Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sortedTimelineLocked(graphID), nil
}

func (m *memGraphRepo) GetSubGraphTimelinePage(_ context.Context, _ *thinkgraph.ChatAddress, graphID thinkgraph.GraphID, cursor string, limit int) ([]thinkgraph.Node, string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tl := m.sortedTimelineLocked(graphID)
	end := len(tl)
	if cursor != "" {
		for i, n := range tl {
			if n.ID.String() == cursor {
				end = i + 1
				break
			}
		}
	}
	start := end - limit
	hasMore := false
	nextCursor := ""
	if start > 0 {
		hasMore = true
		nextCursor = tl[start-1].ID.String()
	} else if start < 0 {
		start = 0
	}
	return append([]thinkgraph.Node(nil), tl[start:end]...), nextCursor, hasMore, nil
}

func (m *memGraphRepo) WalkSubGraphReverse(_ context.Context, _ *thinkgraph.ChatAddress, graphID thinkgraph.GraphID, startCursor string, fn func(thinkgraph.Node) bool) error {
	m.mu.RLock()
	tl := m.sortedTimelineLocked(graphID)
	var cursorNode *thinkgraph.Node
	if startCursor != "" {
		if parsed, err := uuid.Parse(startCursor); err == nil {
			if n, ok := m.nodes[parsed]; ok {
				cp := n
				cursorNode = &cp
			}
		}
	}
	m.mu.RUnlock()

	startIdx := len(tl) - 1
	if cursorNode != nil {
		startIdx = -1
		for i := len(tl) - 1; i >= 0; i-- {
			if tl[i].Timestamp.Before(cursorNode.Timestamp) ||
				(tl[i].Timestamp.Equal(cursorNode.Timestamp) && tl[i].ID.String() <= cursorNode.ID.String()) {
				startIdx = i
				break
			}
		}
	}

	for i := startIdx; i >= 0; i-- {
		if !fn(tl[i]) {
			break
		}
	}
	return nil
}

func (m *memGraphRepo) GetLenses(_ context.Context, _ *thinkgraph.ChatAddress, _ string) (thinkgraph.LensResult, error) {
	return thinkgraph.LensResult{}, nil
}

func (m *memGraphRepo) GetStickyDigests(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []thinkgraph.DigestMeta
	for _, d := range m.digests {
		if d.IsSticky && !d.IsTombstoned() {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memGraphRepo) GetDigests(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []thinkgraph.DigestMeta
	for _, d := range m.digests {
		if !d.IsTombstoned() {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memGraphRepo) GetSpaceContexts(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.SpaceContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []thinkgraph.SpaceContext
	for _, sc := range m.contexts {
		if !sc.IsTombstoned() {
			out = append(out, sc)
		}
	}
	return out, nil
}

func (m *memGraphRepo) GetNodes(_ context.Context, _ *thinkgraph.ChatAddress, ids []string) ([]thinkgraph.Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []thinkgraph.Node
	for _, raw := range ids {
		if parsed, err := uuid.Parse(raw); err == nil {
			if n, ok := m.nodes[parsed]; ok && !n.IsHidden() {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func (m *memGraphRepo) GetSyncState(_ context.Context, c *thinkgraph.ChatAddress) (*thinkgraph.LedgerManifest, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if c == nil {
		return nil, nil
	}
	man, ok := m.syncs[thinkgraph.ResolveLogDirName(c.Name)]
	if !ok {
		return nil, nil
	}
	cp := man
	return &cp, nil
}

func (m *memGraphRepo) SetSyncState(_ context.Context, c *thinkgraph.ChatAddress, man thinkgraph.LedgerManifest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c != nil {
		m.syncs[thinkgraph.ResolveLogDirName(c.Name)] = man
	}
	return nil
}
