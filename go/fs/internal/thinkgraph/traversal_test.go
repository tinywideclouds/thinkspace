package thinkgraph_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type mockGraphRepoForTraversal struct {
	thinkgraph.GraphRepository
	nodesByBranch map[string][]thinkgraph.Node
}

func (m *mockGraphRepoForTraversal) GetNodes(_ context.Context, _ *thinkgraph.ChatAddress, ids []string) ([]thinkgraph.Node, error) {
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	var matched []thinkgraph.Node
	for _, branchNodes := range m.nodesByBranch {
		for _, n := range branchNodes {
			if idSet[n.ID.String()] {
				matched = append(matched, n)
			}
		}
	}
	return matched, nil
}

func (m *mockGraphRepoForTraversal) GetSubGraphTimelinePage(_ context.Context, c *thinkgraph.ChatAddress, _ thinkgraph.GraphID, cursor string, limit int) ([]thinkgraph.Node, string, bool, error) {
	branchNodes, ok := m.nodesByBranch[c.Name]
	if !ok {
		return nil, "", false, nil
	}

	startIdx := len(branchNodes)
	if cursor != "" {
		for i, n := range branchNodes {
			if n.ID.String() == cursor {
				startIdx = i + 1
				break
			}
		}
	}

	endIdx := startIdx - limit
	hasMore := true
	if endIdx <= 0 {
		endIdx = 0
		hasMore = false
	}

	page := branchNodes[endIdx:startIdx]
	var nextCursor string
	if hasMore && endIdx > 0 {
		nextCursor = branchNodes[endIdx-1].ID.String()
	}

	return page, nextCursor, hasMore, nil
}

func (m *mockGraphRepoForTraversal) WalkSubGraphReverse(_ context.Context, c *thinkgraph.ChatAddress, _ thinkgraph.GraphID, startCursor string, fn func(thinkgraph.Node) bool) error {
	branchNodes, ok := m.nodesByBranch[c.Name]
	if !ok {
		return nil
	}

	startIdx := len(branchNodes) - 1
	if startCursor != "" {
		for i, n := range branchNodes {
			if n.ID.String() == startCursor {
				startIdx = i
				break
			}
		}
	}

	for i := startIdx; i >= 0; i-- {
		if !fn(branchNodes[i]) {
			break
		}
	}
	return nil
}

func TestTraversalEngine_ResolveSubGraphID(t *testing.T) {
	ctx := context.Background()

	lifecycleEvent := thinkgraph.NewEvent("flow_lifecycle", "Starting Flow")
	lifecycleEvent.Data = []byte(`{"flow_id":"flow-xyz-123"}`)

	mainNodes := []thinkgraph.Node{
		{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "main-start")},
		{Event: lifecycleEvent},
		{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "main-end")},
	}

	repo := &mockGraphRepoForTraversal{
		nodesByBranch: map[string][]thinkgraph.Node{
			"main": mainNodes,
		},
	}
	engine := thinkgraph.NewTraversalEngine(repo)

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "space",
		SubGraph:  thinkgraph.SubGraph{Name: "main"},
	}

	t.Run("Successfully resolves existing subgraph", func(t *testing.T) {
		graphID, err := engine.ResolveSubGraphID(ctx, chat, "flow-xyz-123")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if graphID.UUID != lifecycleEvent.ID || graphID.Prefix != thinkgraph.PrefixFlow {
			t.Errorf("Expected Flow GraphID %v, got %v", lifecycleEvent.ID, graphID)
		}
	})

	t.Run("Fails cleanly on missing subgraph alias", func(t *testing.T) {
		graphID, err := engine.ResolveSubGraphID(ctx, chat, "flow-not-real")
		if err == nil || !graphID.IsZero() {
			t.Errorf("Expected error and zero GraphID for missing subgraph, got %v (err=%v)", graphID, err)
		}
	})
}

func TestTraversalEngine_GetTimelinePage(t *testing.T) {
	ctx := context.Background()

	mainNodes := make([]thinkgraph.Node, 3)
	for i := 0; i < 3; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("main-%d", i))
		ev.Timestamp = time.Now().Add(time.Duration(i) * time.Second)
		mainNodes[i] = thinkgraph.Node{Event: ev}
	}

	branchANodes := make([]thinkgraph.Node, 3)

	anchorEv := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Forked")
	anchorEv.Timestamp = time.Now().Add(10 * time.Second)
	anchorEv.Data, _ = json.Marshal(thinkgraph.BranchAnchor{
		ParentBranch: "main",
		ForkPoint:    mainNodes[2].ID,
	})
	branchANodes[0] = thinkgraph.Node{Event: anchorEv}

	for i := 1; i < 3; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("branchA-%d", i-1))
		ev.Timestamp = time.Now().Add(time.Duration(i+10) * time.Second)
		branchANodes[i] = thinkgraph.Node{Event: ev}
	}

	repo := &mockGraphRepoForTraversal{
		nodesByBranch: map[string][]thinkgraph.Node{
			"main":    mainNodes,
			"branchA": branchANodes,
		},
	}
	engine := thinkgraph.NewTraversalEngine(repo)

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "space",
		SubGraph:  thinkgraph.SubGraph{Name: "branchA"},
	}

	page, nextCursor, hasMore, err := engine.GetTimelinePage(ctx, chat, "", 4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(page) != 4 {
		t.Fatalf("expected 4 nodes, got %d", len(page))
	}
	if page[3].Content != "branchA-1" || page[2].Content != "branchA-0" || page[1].Type != thinkgraph.EventBranchAnchor || page[0].Content != "main-2" {
		t.Errorf("Unexpected timeline stitching order across branches")
	}
	if !hasMore || nextCursor != mainNodes[1].ID.String() {
		t.Errorf("Expected hasMore=true and nextCursor=main-1, got hasMore=%v cursor=%q", hasMore, nextCursor)
	}
}

func TestTraversalEngine_GetTimelinePage_ExactTotalLimitHasNoMore(t *testing.T) {
	ctx := context.Background()

	mainNodes := make([]thinkgraph.Node, 3)
	for i := 0; i < 3; i++ {
		mainNodes[i] = thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("main-%d", i))}
	}

	repo := &mockGraphRepoForTraversal{
		nodesByBranch: map[string][]thinkgraph.Node{
			"main": mainNodes,
		},
	}
	engine := thinkgraph.NewTraversalEngine(repo)
	chat := &thinkgraph.ChatAddress{ChatID: "c", ProjectID: "p", SubGraph: thinkgraph.SubGraph{Name: "main"}}

	page, nextCursor, hasMore, err := engine.GetTimelinePage(ctx, chat, "", 3)
	if err != nil || len(page) != 3 || hasMore {
		t.Fatalf("expected 3 nodes with hasMore=false, got len=%d hasMore=%v cursor=%q err=%v", len(page), hasMore, nextCursor, err)
	}
}

func TestTraversalEngine_GetFullTimeline(t *testing.T) {
	ctx := context.Background()

	mainNodes := []thinkgraph.Node{{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "main-start")}}

	anchorEv := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Forked")
	anchorEv.Data, _ = json.Marshal(thinkgraph.BranchAnchor{
		ParentBranch: "main",
		ForkPoint:    mainNodes[0].ID,
	})

	branchNodes := []thinkgraph.Node{
		{Event: anchorEv},
		{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "branch-1")},
	}

	repo := &mockGraphRepoForTraversal{
		nodesByBranch: map[string][]thinkgraph.Node{
			"main":    mainNodes,
			"branchA": branchNodes,
		},
	}
	engine := thinkgraph.NewTraversalEngine(repo)

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "space",
		SubGraph:  thinkgraph.SubGraph{Name: "branchA"},
	}

	timeline, err := engine.GetFullTimeline(ctx, chat)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(timeline) != 3 || timeline[0].Content != "main-start" || timeline[1].Type != thinkgraph.EventBranchAnchor || timeline[2].Content != "branch-1" {
		t.Errorf("Timeline returned in wrong chronological order: %+v", timeline)
	}
}

func TestTraversalEngine_DiamondBranchJoinSplicePaginationAndAsideDigestIsolation(t *testing.T) {
	ctx := context.Background()
	graphDB := newMemGraphRepo()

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

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1: Architect refactor plan")
	p1.Timestamp = nextTime(1)
	p1.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p1})

	anchorEv := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Aside forked from main")
	anchorEv.Timestamp = nextTime(2)
	anchorEv.GraphID = asideGID
	anchorEv.Data, _ = json.Marshal(thinkgraph.BranchAnchor{
		ParentBranch: thinkgraph.MainSubGraphName,
		ForkPoint:    p1.ID,
	})
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: anchorEv})

	a1Prompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "A1: Quick side question on Badger keys")
	a1Prompt.Timestamp = nextTime(3)
	a1Prompt.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1Prompt})

	a1Model := thinkgraph.NewEvent(thinkgraph.EventModel, "A1_reply: Keys use idx:timeline prefix")
	a1Model.Timestamp = nextTime(4)
	a1Model.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1Model})

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "M_deep: Full 3-wave architecture plan")
	mDeep.Timestamp = nextTime(5)
	mDeep.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: mDeep})

	engine := thinkgraph.NewTraversalEngine(graphDB)

	// Before Rejoin: Aside and Main stay strictly isolated
	asideBefore, err := engine.GetFullTimeline(ctx, asideAddr)
	if err != nil || len(asideBefore) != 4 || asideBefore[0].ID != p1.ID || asideBefore[3].ID != a1Model.ID {
		t.Fatalf("expected isolated aside timeline [P1, Anchor, A1, A1_reply], got %+v (err=%v)", asideBefore, err)
	}
	mainBefore, err := engine.GetFullTimeline(ctx, mainAddr)
	if err != nil || len(mainBefore) != 2 || mainBefore[0].ID != p1.ID || mainBefore[1].ID != mDeep.ID {
		t.Fatalf("expected isolated main timeline [P1, M_deep], got %+v (err=%v)", mainBefore, err)
	}

	// Close Diamond on main with EventBranchJoin (BranchJoinSplice) + post-join P2
	joinEv := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined aside into main")
	joinEv.Timestamp = nextTime(6)
	joinEv.GraphID = mainGID
	joinEv.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1Model.ID,
		Mode:          thinkgraph.BranchJoinSplice,
	})
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: joinEv})

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P2: Follow-up after diamond rejoin")
	p2.Timestamp = nextTime(7)
	p2.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p2})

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

	// Cursor pagination across the spliced Aside boundary (page size 2)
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

	// BranchJoinAsideDigest keeps raw aside turns off main timeline
	aside2UUID := uuid.NewV7()
	aside2Name := thinkgraph.AsideSubGraphName(aside2UUID)
	aside2GID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: aside2UUID}
	aside2Addr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-diamond",
		SubGraph:  thinkgraph.SubGraph{Name: aside2Name, GraphID: aside2GID},
	}
	anchor2 := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Fork 2")
	anchor2.Timestamp = nextTime(8)
	anchor2.GraphID = aside2GID
	anchor2.Data, _ = json.Marshal(thinkgraph.BranchAnchor{ParentBranch: "main", ForkPoint: p2.ID})
	_ = graphDB.AppendNode(ctx, aside2Addr, thinkgraph.Node{Event: anchor2})

	a2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Distilled-only aside tangent")
	a2.Timestamp = nextTime(9)
	a2.GraphID = aside2GID
	_ = graphDB.AppendNode(ctx, aside2Addr, thinkgraph.Node{Event: a2})

	joinDigest := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Aside distilled to digest")
	joinDigest.Timestamp = nextTime(10)
	joinDigest.GraphID = mainGID
	joinDigest.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  aside2Name,
		JoinedGraphID: aside2GID,
		ForkPoint:     p2.ID,
		TipNodeID:     a2.ID,
		Mode:          thinkgraph.BranchJoinAsideDigest,
		DigestID:      uuid.NewV7(),
	})
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: joinDigest})

	tlFinal, err := engine.GetFullTimeline(ctx, mainAddr)
	if err != nil || len(tlFinal) != len(wantOrder)+1 {
		t.Fatalf("expected BranchJoinAsideDigest not to splice raw aside turns onto main, got len=%d (err=%v)", len(tlFinal), err)
	}
}
