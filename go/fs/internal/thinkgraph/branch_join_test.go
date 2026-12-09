package thinkgraph_test

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"testing"
	"time"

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

func (m *memGraphRepo) Close() error {
	return nil
}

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

func TestDiamondBranchJoin_ForkIsolationSplicePaginationAndBitemporalParity(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	graphDB := newMemGraphRepo()
	store := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(nil, store, ledger)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-diamond",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-diamond",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	baseTime := time.Now().UTC().Add(-10 * time.Minute)
	nextTime := func(step int) time.Time {
		return baseTime.Add(time.Duration(step) * time.Second)
	}

	// 1. Seed Catalyst P1 on main
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1: Architect refactor plan")
	p1.Timestamp = nextTime(1)
	if err := dispatcher.AppendEvent(ctx, mainAddr, p1); err != nil {
		t.Fatalf("AppendEvent(p1) failed: %v", err)
	}

	// 2. Fork Aside branch anchored at P1 while M_deep executes concurrently on main
	anchorEv := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Aside forked from main")
	anchorEv.Timestamp = nextTime(2)
	anchorEv.Data, _ = json.Marshal(thinkgraph.BranchAnchor{
		ParentBranch: thinkgraph.MainSubGraphName,
		ForkPoint:    p1.ID,
	})
	if err := dispatcher.AppendEvent(ctx, asideAddr, anchorEv); err != nil {
		t.Fatalf("AppendEvent(anchor) failed: %v", err)
	}

	a1Prompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "A1: Quick side question on Badger keys")
	a1Prompt.Timestamp = nextTime(3)
	_ = dispatcher.AppendEvent(ctx, asideAddr, a1Prompt)

	a1Model := thinkgraph.NewEvent(thinkgraph.EventModel, "A1_reply: Keys use idx:timeline prefix")
	a1Model.Timestamp = nextTime(4)
	_ = dispatcher.AppendEvent(ctx, asideAddr, a1Model)

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "M_deep: Full 3-wave architecture plan")
	mDeep.Timestamp = nextTime(5)
	_ = dispatcher.AppendEvent(ctx, mainAddr, mDeep)

	engine := thinkgraph.NewTraversalEngine(graphDB)

	// Before Rejoin:
	// - Aside timeline sees [P1, Anchor, A1, A1_reply] and CANNOT see M_deep
	// - Main timeline sees [P1, M_deep] and CANNOT see Aside turns
	asideBefore, err := engine.GetFullTimeline(ctx, asideAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline(aside) failed: %v", err)
	}
	if len(asideBefore) != 4 || asideBefore[0].ID != p1.ID || asideBefore[3].ID != a1Model.ID {
		t.Fatalf("expected isolated aside timeline [P1, Anchor, A1, A1_reply], got %+v", asideBefore)
	}

	mainBefore, err := engine.GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline(main before join) failed: %v", err)
	}
	if len(mainBefore) != 2 || mainBefore[0].ID != p1.ID || mainBefore[1].ID != mDeep.ID {
		t.Fatalf("expected isolated main timeline [P1, M_deep], got %+v", mainBefore)
	}

	// 3. Close Diamond on main with EventBranchJoin (Mode = BranchJoinSplice) + post-join P2
	joinEv := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined aside into main")
	joinEv.Timestamp = nextTime(6)
	joinEv.Edges = map[string]string{
		"parent_0": mDeep.ID.String(),
		"parent_1": a1Model.ID.String(),
	}
	joinEv.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1Model.ID,
		Mode:          thinkgraph.BranchJoinSplice,
	})
	if err := dispatcher.AppendEvent(ctx, mainAddr, joinEv); err != nil {
		t.Fatalf("AppendEvent(join) failed: %v", err)
	}

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P2: Follow-up after diamond rejoin")
	p2.Timestamp = nextTime(7)
	_ = dispatcher.AppendEvent(ctx, mainAddr, p2)

	// Full timeline on main must now be [P1, M_deep, A1, A1_reply, Join, P2] without duplicating P1
	mainAfter, err := engine.GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline(main after splice) failed: %v", err)
	}
	wantOrder := []uuid.UUID{p1.ID, mDeep.ID, a1Prompt.ID, a1Model.ID, joinEv.ID, p2.ID}
	if len(mainAfter) != len(wantOrder) {
		t.Fatalf("expected %d stitched nodes after splice, got %d: %+v", len(wantOrder), len(mainAfter), mainAfter)
	}
	for i, wantID := range wantOrder {
		if mainAfter[i].ID != wantID {
			t.Errorf("index %d: got %s (%s), want %s", i, mainAfter[i].ID, mainAfter[i].Content, wantID)
		}
	}

	// 4. Cursor pagination across the spliced Aside boundary (page size 2) must walk seamlessly
	page1, cur1, more1, err := engine.GetTimelinePage(ctx, mainAddr, "", 2)
	if err != nil || !more1 || len(page1) != 2 || page1[0].ID != joinEv.ID || page1[1].ID != p2.ID {
		t.Fatalf("unexpected page1: %+v cur=%q more=%v err=%v", page1, cur1, more1, err)
	}
	page2, cur2, more2, err := engine.GetTimelinePage(ctx, mainAddr, cur1, 2)
	if err != nil || !more2 || len(page2) != 2 || page2[0].ID != a1Prompt.ID || page2[1].ID != a1Model.ID {
		t.Fatalf("unexpected page2 (inside spliced aside): %+v cur=%q more=%v err=%v", page2, cur2, more2, err)
	}
	page3, _, more3, err := engine.GetTimelinePage(ctx, mainAddr, cur2, 2)
	if err != nil || more3 || len(page3) != 2 || page3[0].ID != p1.ID || page3[1].ID != mDeep.ID {
		t.Fatalf("unexpected page3 (resumed on main above join): %+v more=%v err=%v", page3, more3, err)
	}

	// 5. Bitemporal LedgerSnapshotReader parity: ReplayStateAsOf(0) must produce the exact same 6-node order
	snapReader := thinkgraph.NewLedgerSnapshotReader(workspaceRoot)
	snap, err := snapReader.ReplayStateAsOf(ctx, mainAddr, 0)
	if err != nil {
		t.Fatalf("ReplayStateAsOf failed: %v", err)
	}
	if len(snap.Timeline) != len(wantOrder) {
		t.Fatalf("expected snapshot timeline len %d, got %d", len(wantOrder), len(snap.Timeline))
	}
	for i, wantID := range wantOrder {
		if snap.Timeline[i].ID != wantID {
			t.Errorf("snapshot index %d: got %s, want %s", i, snap.Timeline[i].ID, wantID)
		}
	}
}

func TestDiamondBranchJoin_AsideDigestModeKeepsRawAsideTurnsOffMainTimeline(t *testing.T) {
	ctx := context.Background()
	graphDB := newMemGraphRepo()

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-aside-digest",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-aside-digest",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	t0 := time.Now().UTC()
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1")
	p1.Timestamp = t0
	p1.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p1})

	anchor := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Fork")
	anchor.Timestamp = t0.Add(time.Second)
	anchor.GraphID = asideGID
	anchor.Data, _ = json.Marshal(thinkgraph.BranchAnchor{ParentBranch: "main", ForkPoint: p1.ID})
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: anchor})

	a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Aside tangent")
	a1.Timestamp = t0.Add(2 * time.Second)
	a1.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1})

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "Deep primary answer")
	mDeep.Timestamp = t0.Add(3 * time.Second)
	mDeep.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: mDeep})

	join := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Aside distilled to digest")
	join.Timestamp = t0.Add(4 * time.Second)
	join.GraphID = mainGID
	join.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1.ID,
		Mode:          thinkgraph.BranchJoinAsideDigest,
		DigestID:      uuid.NewV7(),
	})
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: join})

	tl, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline failed: %v", err)
	}
	if len(tl) != 3 || tl[0].ID != p1.ID || tl[1].ID != mDeep.ID || tl[2].ID != join.ID {
		t.Fatalf("expected BranchJoinAsideDigest not to splice raw aside turns onto main, got %+v", tl)
	}
}
