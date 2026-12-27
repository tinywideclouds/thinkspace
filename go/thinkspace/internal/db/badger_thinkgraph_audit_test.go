package db_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestBadgerAndThinkGraph_AuditRegressions(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	graph := setupTestGraph(t)
	store := thinkgraph.NewGraphStore(graph, nil)
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(nil, store, ledger)
	rehydrator := thinkgraph.NewRehydrator(store, workspaceRoot)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-audit",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	// 1. Colon-bearing tags ("role:architect") and mixed-case/# tags ("#Auth") must index cleanly without prefix bleed
	evTagged := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Tagged prompt")
	evTagged.Tags = []string{"#Auth", "role:architect"}
	evTagged.GraphID = mainGID
	if err := dispatcher.AppendEvent(ctx, mainAddr, evTagged); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	authHits, err := graph.GetLenses(ctx, mainAddr, "auth")
	if err != nil || len(authHits.Nodes) != 1 || authHits.Nodes[0].ID != evTagged.ID {
		t.Fatalf("expected case/hash-insensitive GetLenses('auth') hit, got %+v (err=%v)", authHits, err)
	}
	colonHits, err := graph.GetLenses(ctx, mainAddr, "role:architect")
	if err != nil || len(colonHits.Nodes) != 1 {
		t.Fatalf("expected GetLenses('role:architect') hit, got %+v (err=%v)", colonHits, err)
	}
	bleedHits, err := graph.GetLenses(ctx, mainAddr, "role")
	if err != nil || len(bleedHits.Nodes) != 0 {
		t.Fatalf("expected GetLenses('role') NOT to prefix-bleed into 'role:architect', got %+v", bleedHits)
	}

	// 2. Two mutations targeting the SAME node at the EXACT SAME nanosecond timestamp must both survive on disk
	fixedTS := time.Now().UTC()
	if err := dispatcher.SaveMutation(ctx, mainAddr, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: evTagged.ID, Type: thinkgraph.MutationContent, Timestamp: fixedTS},
		Content:      "Edited at fixedTS",
	}); err != nil {
		t.Fatalf("SaveMutation(Content) failed: %v", err)
	}
	if err := dispatcher.SaveMutation(ctx, mainAddr, thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: evTagged.ID, Type: thinkgraph.MutationMetadata, Timestamp: fixedTS},
		Metadata:     map[string]string{"pinned_context": "true"},
	}); err != nil {
		t.Fatalf("SaveMutation(Metadata) failed: %v", err)
	}

	// 3. Digest with TagsMutation + SpaceContext + sibling system branch watermark inheritance:
	// Live dual-writes through Dispatcher must keep BadgerDB's artifact watermarks in SyncStatusOK!
	d1 := thinkgraph.DigestMeta{ID: uuid.NewV7(), Title: "Title Only", Summary: "", Tags: []string{"old-tag"}}
	if err := dispatcher.SaveDigest(ctx, mainAddr, d1); err != nil {
		t.Fatalf("SaveDigest failed: %v", err)
	}
	if err := dispatcher.SaveMutation(ctx, mainAddr, thinkgraph.TagsMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: d1.ID, Type: thinkgraph.MutationTags, Timestamp: fixedTS},
		Tags:         []string{"new-tag"},
	}); err != nil {
		t.Fatalf("SaveMutation(Digest TagsMutation) failed: %v", err)
	}
	sc1 := thinkgraph.SpaceContext{ID: uuid.NewV7(), Content: "Rule 1", Tags: []string{"rules"}}
	if err := dispatcher.SaveSpaceContext(ctx, mainAddr, sc1); err != nil {
		t.Fatalf("SaveSpaceContext failed: %v", err)
	}

	sysGID := thinkgraph.NewGraphID(thinkgraph.PrefixSystem)
	sysAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-audit",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.SystemSubGraphName, GraphID: sysGID},
	}
	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "Workspace transitioned to typescript")
	sysEv.GraphID = sysGID
	if err := dispatcher.AppendEvent(ctx, sysAddr, sysEv); err != nil {
		t.Fatalf("AppendEvent(system) failed: %v", err)
	}

	// Both mainAddr and newly created sysAddr must report SyncStatusOK after live dual-writes
	if mainSync, err := rehydrator.CheckSync(ctx, mainAddr); err != nil || mainSync.Status != thinkgraph.SyncStatusOK {
		t.Fatalf("expected SyncStatusOK on mainAddr after live mutations/digests, got %+v (err=%v)", mainSync, err)
	}
	if sysSync, err := rehydrator.CheckSync(ctx, sysAddr); err != nil || sysSync.Status != thinkgraph.SyncStatusOK {
		t.Fatalf("expected SyncStatusOK on newly created sysAddr inheriting chat artifact counts, got %+v (err=%v)", sysSync, err)
	}

	// Writing an out-of-band mutation directly to FileLedger (bypassing Badger) must be caught as SyncStatusMismatch!
	if err := ledger.SaveMutation(ctx, mainAddr, thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{TargetID: evTagged.ID, Type: thinkgraph.MutationMetadata, Timestamp: time.Now().UTC()},
		Metadata:     map[string]string{"transitioned_to": "typescript"},
	}); err != nil {
		t.Fatalf("ledger.SaveMutation failed: %v", err)
	}
	if driftSync, err := rehydrator.CheckSync(ctx, mainAddr); err != nil || driftSync.Status != thinkgraph.SyncStatusMismatch {
		t.Fatalf("expected CheckSync to detect out-of-band disk mutation as SyncStatusMismatch, got %+v (err=%v)", driftSync, err)
	}

	if err := rehydrator.Rebuild(ctx, mainAddr); err != nil {
		t.Fatalf("Rehydrator.Rebuild failed: %v", err)
	}
	if postRebuildSync, err := rehydrator.CheckSync(ctx, mainAddr); err != nil || postRebuildSync.Status != thinkgraph.SyncStatusOK {
		t.Fatalf("expected SyncStatusOK after Rebuild, got %+v (err=%v)", postRebuildSync, err)
	}

	rebuiltNodes, err := graph.GetNodes(ctx, mainAddr, []string{evTagged.ID.String()})
	if err != nil || len(rebuiltNodes) != 1 {
		t.Fatalf("GetNodes after rebuild failed: %v", err)
	}
	if rebuiltNodes[0].Content != "Edited at fixedTS" ||
		rebuiltNodes[0].Metadata["pinned_context"] != "true" ||
		rebuiltNodes[0].Metadata["transitioned_to"] != "typescript" {
		t.Errorf("mutations lost or collided during Rebuild: content=%q meta=%v",
			rebuiltNodes[0].Content, rebuiltNodes[0].Metadata)
	}

	newTagLens, err := graph.GetLenses(ctx, mainAddr, "new-tag")
	if err != nil || len(newTagLens.Digests) != 1 || newTagLens.Digests[0].Summary != "" {
		t.Errorf("expected rehydrated digest under 'new-tag' with empty summary preserved, got %+v (err=%v)", newTagLens.Digests, err)
	}

	// 4. Spliced Aside cursor pagination when caller ChatAddress has zero GraphID
	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-audit",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	zeroMainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-audit-zero",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName},
	}
	zeroAsideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-audit-zero",
		SubGraph:  asideAddr.SubGraph,
	}

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Zero P1")
	_ = graph.AppendNode(ctx, zeroMainAddr, thinkgraph.Node{Event: p1})
	a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Zero Aside A1")
	a1.GraphID = asideGID
	_ = graph.AppendNode(ctx, zeroAsideAddr, thinkgraph.Node{Event: a1})
	join := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Joined")
	join.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     p1.ID,
		TipNodeID:     a1.ID,
		Mode:          thinkgraph.BranchJoinSplice,
	})
	_ = graph.AppendNode(ctx, zeroMainAddr, thinkgraph.Node{Event: join})

	page, _, _, err := thinkgraph.NewTraversalEngine(graph).GetTimelinePage(ctx, zeroMainAddr, a1.ID.String(), 2)
	if err != nil || len(page) != 2 || page[0].ID != p1.ID || page[1].ID != a1.ID {
		t.Errorf("expected zero-GraphID spliced cursor page [P1, A1], got %+v (err=%v)", page, err)
	}
}