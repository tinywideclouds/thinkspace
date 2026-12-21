package thinkgraph_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestRehydrator_SyncScenarios(t *testing.T) {
	tempDir := t.TempDir()
	workspaceRoot := tempDir
	spaceID := "test-space"
	chatID := "chat-rehydrate"
	subGraphName := "main"
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)

	chat := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    subGraphName,
			GraphID: graphID,
		},
	}

	ledgerPath := filepath.Join(workspaceRoot, spaceID, "chats", chatID, "ledger")
	logsDir := filepath.Join(ledgerPath, "logs", subGraphName)
	digestsDir := filepath.Join(ledgerPath, "digests")
	_ = os.MkdirAll(logsDir, 0755)
	_ = os.MkdirAll(digestsDir, 0755)

	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	var originalEvents []thinkgraph.Event
	for i := 0; i < 5; i++ {
		event := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("Test prompt %d", i))
		event.Timestamp = time.Now().UTC()
		_ = ledger.AppendEvent(context.Background(), chat, event)
		originalEvents = append(originalEvents, event)
		time.Sleep(1 * time.Millisecond)
	}

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graph, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("Failed to initialize badger: %v", err)
	}
	defer graph.Close()

	graphStore := thinkgraph.NewGraphStore(graph, nil)
	rehydrator := thinkgraph.NewRehydrator(graphStore, workspaceRoot)

	syncRes, err := rehydrator.CheckSync(context.Background(), chat)
	if err != nil {
		t.Fatalf("CheckSync failed: %v", err)
	}
	if syncRes.Status != thinkgraph.SyncStatusMismatch {
		t.Fatalf("Expected Mismatch on cold boot, got %s", syncRes.Status)
	}
	if syncRes.DiskManifest.TotalEvents != 5 {
		t.Errorf("Expected disk manifest to reflect 5 events, got %d", syncRes.DiskManifest.TotalEvents)
	}
	if syncRes.GraphManifest != nil {
		t.Errorf("Expected nil graph manifest on cold boot")
	}

	err = rehydrator.Rebuild(context.Background(), chat)
	if err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}

	syncRes, _ = rehydrator.CheckSync(context.Background(), chat)
	if syncRes.Status != thinkgraph.SyncStatusOK {
		t.Fatalf("Expected OK after rebuild, got %s", syncRes.Status)
	}
	if syncRes.GraphManifest.TotalEvents != 5 {
		t.Errorf("Expected badger to hold 5 events, got %d", syncRes.GraphManifest.TotalEvents)
	}

	timeline, _ := graph.GetSubGraphTimeline(context.Background(), chat, graphID)
	if len(timeline) != 5 {
		t.Fatalf("Expected timeline to have 5 nodes, got %d", len(timeline))
	}
	for i, node := range timeline {
		if node.ID != originalEvents[i].ID {
			t.Errorf("Rebuild corrupted node ordering at index %d", i)
		}
	}

	for i := 0; i < 4; i++ {
		newEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, fmt.Sprintf("New Event %d", i))
		newEvent.Timestamp = time.Now().UTC()
		_ = ledger.AppendEvent(context.Background(), chat, newEvent)
		time.Sleep(1 * time.Millisecond)
	}

	syncRes, _ = rehydrator.CheckSync(context.Background(), chat)
	if syncRes.Status != thinkgraph.SyncStatusBehind {
		t.Fatalf("Expected Behind status after disk advance, got %s", syncRes.Status)
	}

	if err := rehydrator.FastForward(context.Background(), chat, syncRes.GraphManifest, syncRes.DiskManifest); err != nil {
		t.Fatalf("FastForward failed: %v", err)
	}

	ffTimeline, _ := graph.GetSubGraphTimeline(context.Background(), chat, graphID)
	if len(ffTimeline) != 9 {
		t.Fatalf("Expected timeline to have 9 nodes, got %d", len(ffTimeline))
	}
}

func TestRehydrator_MutationReplay(t *testing.T) {
	tempDir := t.TempDir()
	graphID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "chat-mut",
		ProjectID: "space",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: graphID,
		},
	}

	ledger := thinkgraph.NewFileLedger(1000, tempDir)

	targetEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Should be updated")
	_ = ledger.AppendEvent(context.Background(), chat, targetEv)

	mut := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetEv.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now(),
		},
		Content: "Updated content!",
	}
	_ = ledger.SaveMutation(context.Background(), chat, mut)

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graph, _ := db.NewBadgerGraph(opts)
	defer graph.Close()

	graphStore := thinkgraph.NewGraphStore(graph, nil)
	rehydrator := thinkgraph.NewRehydrator(graphStore, tempDir)
	_ = rehydrator.Rebuild(context.Background(), chat)

	t1, _ := graph.GetSubGraphTimeline(context.Background(), chat, graphID)
	if len(t1) != 1 || t1[0].Content != "Updated content!" {
		t.Fatalf("Mutation was not replayed correctly during rebuild, got: %+v", t1)
	}
}

func TestRehydrator_PrefixRouting(t *testing.T) {
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-prefix"

	chatFlowAgent1 := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-123/agent-1",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixFlow),
		},
	}
	chatFlowAgent2 := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-123/agent-2",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixFlow),
		},
	}

	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Task for agent 1")
	ev1.Metadata = map[string]string{"agent_id": "agent-1"}
	_ = ledger.AppendEvent(context.Background(), chatFlowAgent1, ev1)

	ev2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Task for agent 2")
	ev2.Metadata = map[string]string{"agent_id": "agent-2"}
	_ = ledger.AppendEvent(context.Background(), chatFlowAgent2, ev2)

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graph, _ := db.NewBadgerGraph(opts)
	defer graph.Close()

	graphStore := thinkgraph.NewGraphStore(graph, nil)
	rehydrator := thinkgraph.NewRehydrator(graphStore, workspaceRoot)

	ctx := context.Background()

	syncRes, err := rehydrator.CheckSync(ctx, chatFlowAgent1)
	if err != nil {
		t.Fatalf("unexpected CheckSync error: %v", err)
	}
	if syncRes.Status != thinkgraph.SyncStatusMismatch || syncRes.DiskManifest.TotalEvents != 2 {
		t.Errorf("Expected Mismatch with 2 multiplexed disk events, got %+v", syncRes)
	}

	if err := rehydrator.Rebuild(ctx, chatFlowAgent1); err != nil {
		t.Fatalf("unexpected Rebuild error: %v", err)
	}

	t1, _ := graph.GetSubGraphTimeline(ctx, chatFlowAgent1, chatFlowAgent1.GraphID)
	if len(t1) != 1 || t1[0].Content != "Task for agent 1" {
		t.Errorf("Expected 1 logically separated node for agent-1, got %d", len(t1))
	}

	t2, _ := graph.GetSubGraphTimeline(ctx, chatFlowAgent2, chatFlowAgent2.GraphID)
	if len(t2) != 1 || t2[0].Content != "Task for agent 2" {
		t.Errorf("Expected 1 logically separated node for agent-2, got %d", len(t2))
	}
}

func TestRehydrator_DigestKindRoundTripAndLegacyAsideInference(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()
	ledger := thinkgraph.NewFileLedger(100, workspaceRoot)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "space-kind",
		ChatID:    "chat-kind",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "space-kind",
		ChatID:    "chat-kind",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	mainPrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Main prompt")
	mainPrompt.GraphID = mainGID
	if err := ledger.AppendEvent(ctx, mainAddr, mainPrompt); err != nil {
		t.Fatalf("AppendEvent(mainPrompt) failed: %v", err)
	}

	asidePrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Aside prompt")
	asidePrompt.GraphID = asideGID
	if err := ledger.AppendEvent(ctx, asideAddr, asidePrompt); err != nil {
		t.Fatalf("AppendEvent(asidePrompt) failed: %v", err)
	}

	explicitMain := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Kind:             thinkgraph.DigestKindMain,
		Title:            "Explicit Main Digest",
		Summary:          "Main summary",
		Tags:             []string{"core"},
		SummarizedEvents: []uuid.UUID{mainPrompt.ID},
	}
	if err := ledger.SaveDigest(ctx, mainAddr, explicitMain); err != nil {
		t.Fatalf("SaveDigest(explicitMain) failed: %v", err)
	}

	time.Sleep(2 * time.Millisecond)
	explicitAside := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Kind:             thinkgraph.DigestKindAside,
		Title:            "Explicit Aside Digest",
		Summary:          "Aside summary",
		Tags:             []string{"aside"},
		SummarizedEvents: []uuid.UUID{asidePrompt.ID},
	}
	if err := ledger.SaveDigest(ctx, mainAddr, explicitAside); err != nil {
		t.Fatalf("SaveDigest(explicitAside) failed: %v", err)
	}

	digestsDir := filepath.Join(workspaceRoot, mainAddr.ProjectID, "chats", mainAddr.ChatID, "ledger", "digests")
	rawAsideBytes, err := os.ReadFile(filepath.Join(digestsDir, explicitAside.ID.String()+".md"))
	if err != nil {
		t.Fatalf("ReadFile(explicitAside) failed: %v", err)
	}
	if !strings.Contains(string(rawAsideBytes), "kind: aside") {
		t.Errorf("expected 'kind: aside' in YAML frontmatter, got:\n%s", string(rawAsideBytes))
	}

	time.Sleep(2 * time.Millisecond)
	legacyJoinRefID := uuid.NewV7()
	time.Sleep(2 * time.Millisecond)
	legacyAsideEventsID := uuid.NewV7()
	time.Sleep(2 * time.Millisecond)
	legacyMainEventsID := uuid.NewV7()

	joinEv := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined legacy aside")
	joinEv.GraphID = mainGID
	joinEv.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:  asideName,
		JoinedGraphID: asideGID,
		ForkPoint:     mainPrompt.ID,
		TipNodeID:     asidePrompt.ID,
		Mode:          thinkgraph.BranchJoinAsideDigest,
		DigestID:      legacyJoinRefID,
	})
	if err := ledger.AppendEvent(ctx, mainAddr, joinEv); err != nil {
		t.Fatalf("AppendEvent(joinEv) failed: %v", err)
	}

	writeLegacyDigest := func(id uuid.UUID, title string, summarized uuid.UUID) {
		t.Helper()
		md := strings.Join([]string{
			"---",
			"id: " + id.String(),
			"title: " + title,
			"sticky: false",
			"summarizes:",
			"  - " + summarized.String(),
			"tombstoned: false",
			"---",
			"Legacy body for " + title,
			"",
		}, "\n")
		if wErr := os.WriteFile(filepath.Join(digestsDir, id.String()+".md"), []byte(md), 0644); wErr != nil {
			t.Fatalf("WriteFile(legacy digest %s) failed: %v", title, wErr)
		}
	}

	writeLegacyDigest(legacyJoinRefID, "Legacy Join Ref Digest", mainPrompt.ID)
	writeLegacyDigest(legacyAsideEventsID, "Legacy Aside Nodes Digest", asidePrompt.ID)
	writeLegacyDigest(legacyMainEventsID, "Legacy Main Nodes Digest", mainPrompt.ID)

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	rehydrator := thinkgraph.NewRehydrator(thinkgraph.NewGraphStore(graphDB, nil), workspaceRoot)
	if err := rehydrator.Rebuild(ctx, mainAddr); err != nil {
		t.Fatalf("Rehydrator.Rebuild failed: %v", err)
	}

	rehydrated, err := graphDB.GetDigests(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetDigests failed: %v", err)
	}
	if len(rehydrated) != 5 {
		t.Fatalf("expected 5 rehydrated digests, got %d: %+v", len(rehydrated), rehydrated)
	}

	byID := make(map[uuid.UUID]thinkgraph.DigestMeta, len(rehydrated))
	for _, d := range rehydrated {
		byID[d.ID] = d
	}

	if byID[explicitMain.ID].EffectiveKind() != thinkgraph.DigestKindMain {
		t.Errorf("expected explicitMain to be main, got %q", byID[explicitMain.ID].EffectiveKind())
	}
	if byID[explicitAside.ID].EffectiveKind() != thinkgraph.DigestKindAside {
		t.Errorf("expected explicitAside to be aside, got %q", byID[explicitAside.ID].EffectiveKind())
	}
	if byID[legacyJoinRefID].EffectiveKind() != thinkgraph.DigestKindAside {
		t.Errorf("expected legacyJoinRefID (referenced by BranchJoin.DigestID) to infer 'aside', got %q", byID[legacyJoinRefID].EffectiveKind())
	}
	if byID[legacyAsideEventsID].EffectiveKind() != thinkgraph.DigestKindAside {
		t.Errorf("expected legacyAsideEventsID (summarizing PrefixAside events) to infer 'aside', got %q", byID[legacyAsideEventsID].EffectiveKind())
	}
	if byID[legacyMainEventsID].EffectiveKind() != thinkgraph.DigestKindMain {
		t.Errorf("expected legacyMainEventsID (summarizing PrefixChat events) to remain 'main', got %q", byID[legacyMainEventsID].EffectiveKind())
	}
}
