package thinkgraph_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestLedgerSnapshotReader_ReplayStateAsOf_BitemporalIsolation(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)

	chat := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-bitemporal",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	t0 := time.Now().UTC().Add(-20 * time.Millisecond)
	prompt1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Original prompt v1")
	prompt1.Timestamp = t0
	prompt1.Tags = []string{"initial"}
	if err := ledger.AppendEvent(ctx, chat, prompt1); err != nil {
		t.Fatalf("AppendEvent(prompt1) failed: %v", err)
	}

	t1 := t0.Add(10 * time.Millisecond)
	reply1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Model answer to v1")
	reply1.Timestamp = t1
	if err := ledger.AppendEvent(ctx, chat, reply1); err != nil {
		t.Fatalf("AppendEvent(reply1) failed: %v", err)
	}

	digestEarly := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Early architectural decision",
		IsSticky: true,
	}
	if err := ledger.SaveDigest(ctx, chat, digestEarly); err != nil {
		t.Fatalf("SaveDigest(early) failed: %v", err)
	}

	watermarkSent := time.Now().UTC().UnixNano()
	time.Sleep(5 * time.Millisecond)

	tEdit := time.Now().UTC()
	if err := ledger.SaveMutation(ctx, chat, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  prompt1.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: tEdit,
		},
		Content: "Amended prompt v2",
	}); err != nil {
		t.Fatalf("SaveMutation(Content) failed: %v", err)
	}

	if err := ledger.SaveMutation(ctx, chat, thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  reply1.ID,
			Type:      thinkgraph.MutationTombstone,
			Timestamp: tEdit.Add(time.Millisecond),
		},
	}); err != nil {
		t.Fatalf("SaveMutation(Tombstone) failed: %v", err)
	}

	digestLate := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Later background compression",
		IsSticky: false,
	}
	if err := ledger.SaveDigest(ctx, chat, digestLate); err != nil {
		t.Fatalf("SaveDigest(late) failed: %v", err)
	}

	promptLate := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Future turn prompt")
	promptLate.Timestamp = time.Now().UTC()
	if err := ledger.AppendEvent(ctx, chat, promptLate); err != nil {
		t.Fatalf("AppendEvent(promptLate) failed: %v", err)
	}

	reader := thinkgraph.NewLedgerSnapshotReader(workspaceRoot)

	sentSnap, err := reader.ReplayStateAsOf(ctx, chat, watermarkSent)
	if err != nil {
		t.Fatalf("ReplayStateAsOf(sent) failed: %v", err)
	}
	if len(sentSnap.Timeline) != 2 {
		t.Fatalf("expected 2 timeline nodes at T_sent, got %d", len(sentSnap.Timeline))
	}
	if sentSnap.Timeline[0].Content != "Original prompt v1" {
		t.Errorf("expected original unedited content at T_sent, got %q", sentSnap.Timeline[0].Content)
	}
	if sentSnap.Timeline[1].ID != reply1.ID || sentSnap.Timeline[1].Tombstoned {
		t.Errorf("expected reply1 to still be alive at T_sent, got %+v", sentSnap.Timeline[1])
	}
	if len(sentSnap.Digests) != 1 || sentSnap.Digests[0].ID != digestEarly.ID {
		t.Errorf("expected only digestEarly at T_sent, got %+v", sentSnap.Digests)
	}

	nowSnap, err := reader.ReplayStateAsOf(ctx, chat, 0)
	if err != nil {
		t.Fatalf("ReplayStateAsOf(now) failed: %v", err)
	}
	if len(nowSnap.Timeline) != 2 {
		t.Fatalf("expected 2 live timeline nodes at T_now (edited prompt1 + promptLate), got %d", len(nowSnap.Timeline))
	}
	if nowSnap.Timeline[0].Content != "Amended prompt v2" || nowSnap.Timeline[1].Content != "Future turn prompt" {
		t.Errorf("unexpected T_now timeline: %+v", nowSnap.Timeline)
	}
	if len(nowSnap.Digests) != 2 {
		t.Errorf("expected 2 digests at T_now, got %d", len(nowSnap.Digests))
	}
}

func TestLedgerSnapshotReader_DiamondBranchJoinSpliceParityWithTraversalEngine(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	graphDB := newMemGraphRepo()
	store := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(nil, store, ledger)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-diamond-parity",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-diamond-parity",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	baseTime := time.Now().UTC().Add(-10 * time.Minute)
	nextTime := func(step int) time.Time {
		return baseTime.Add(time.Duration(step) * time.Second)
	}

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1")
	p1.Timestamp = nextTime(1)
	_ = dispatcher.AppendEvent(ctx, mainAddr, p1)

	anchorEv := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Aside forked")
	anchorEv.Timestamp = nextTime(2)
	anchorEv.Data, _ = json.Marshal(thinkgraph.BranchAnchor{
		ParentBranch: thinkgraph.MainSubGraphName,
		ForkPoint:    p1.ID,
	})
	_ = dispatcher.AppendEvent(ctx, asideAddr, anchorEv)

	a1Prompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "A1")
	a1Prompt.Timestamp = nextTime(3)
	_ = dispatcher.AppendEvent(ctx, asideAddr, a1Prompt)

	a1Model := thinkgraph.NewEvent(thinkgraph.EventModel, "A1_reply")
	a1Model.Timestamp = nextTime(4)
	_ = dispatcher.AppendEvent(ctx, asideAddr, a1Model)

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "M_deep")
	mDeep.Timestamp = nextTime(5)
	_ = dispatcher.AppendEvent(ctx, mainAddr, mDeep)

	joinEv := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined aside")
	joinEv.Timestamp = nextTime(6)
	joinEv.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1Model.ID,
		Mode:          thinkgraph.BranchJoinSplice,
	})
	_ = dispatcher.AppendEvent(ctx, mainAddr, joinEv)

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P2")
	p2.Timestamp = nextTime(7)
	_ = dispatcher.AppendEvent(ctx, mainAddr, p2)

	liveTimeline, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline failed: %v", err)
	}

	snap, err := thinkgraph.NewLedgerSnapshotReader(workspaceRoot).ReplayStateAsOf(ctx, mainAddr, 0)
	if err != nil {
		t.Fatalf("ReplayStateAsOf failed: %v", err)
	}
	if len(snap.Timeline) != len(liveTimeline) {
		t.Fatalf("expected snapshot timeline len %d matching live TraversalEngine, got %d", len(liveTimeline), len(snap.Timeline))
	}
	for i := range liveTimeline {
		if snap.Timeline[i].ID != liveTimeline[i].ID {
			t.Errorf("parity mismatch at index %d: snapshot=%s live=%s", i, snap.Timeline[i].ID, liveTimeline[i].ID)
		}
	}
}