package thinkgraph_test

import (
	"context"
	"encoding/json"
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

func TestDigestKind_NormalizationAndHelpers(t *testing.T) {
	cases := []struct {
		raw       thinkgraph.DigestKind
		wantKind  thinkgraph.DigestKind
		wantAside bool
	}{
		{raw: "", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "main", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "  MAIN ", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "unknown", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "aside", wantKind: thinkgraph.DigestKindAside, wantAside: true},
		{raw: "  ASIDE ", wantKind: thinkgraph.DigestKindAside, wantAside: true},
	}

	for _, tc := range cases {
		if got := thinkgraph.NormalizeDigestKind(tc.raw); got != tc.wantKind {
			t.Errorf("NormalizeDigestKind(%q) = %q, want %q", tc.raw, got, tc.wantKind)
		}
		meta := thinkgraph.DigestMeta{ID: uuid.NewV7(), Kind: tc.raw}
		if meta.EffectiveKind() != tc.wantKind || meta.IsAside() != tc.wantAside {
			t.Errorf("DigestMeta{Kind: %q}: EffectiveKind=%q IsAside=%v, want %q/%v",
				tc.raw, meta.EffectiveKind(), meta.IsAside(), tc.wantKind, tc.wantAside)
		}
	}
}

func TestFileLedgerAndRehydrator_DigestKindRoundTripAndLegacyAsideInference(t *testing.T) {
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

	// 1. Seed main and aside events on disk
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

	// 2. Save explicit main and aside digests via FileLedger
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

	// 3. Write three LEGACY digest Markdown files WITHOUT any `kind:` key in frontmatter:
	// - legacyJoinRefID: referenced by EventBranchJoin.DigestID -> must infer DigestKindAside
	// - legacyAsideEventsID: SummarizedEvents all live on PrefixAside -> must infer DigestKindAside
	// - legacyMainEventsID: SummarizedEvents live on PrefixChat -> must stay DigestKindMain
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

	// 4. Rebuild into a fresh BadgerDB and verify all 5 digest kinds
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
