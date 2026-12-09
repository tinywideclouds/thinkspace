package bundle_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type compactTestSpace struct{}

func (compactTestSpace) Config() thinkstate.Config {
	cfg := thinkstate.Config{
		Name:         "golang",
		SystemPrompt: "Architect rules.",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "gemini-4-carbon"},
			Worker:  thinkstate.WorkerConfig{Model: "gemini-4-hydrogen"},
		},
	}
	cfg.ApplyDefaults()
	return cfg
}
func (compactTestSpace) Verifier() thinkstate.Verifier                           { return nil }
func (compactTestSpace) Mapbook() thinkstate.Mapbook                             { return nil }
func (compactTestSpace) Patcher() workbench.Patcher                              { return nil }
func (compactTestSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (compactTestSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestBundleAssembler_SkipsContextCompactedNodesRespectsPinnedContextAndSplicesJoinedAside(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-compact",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-compact",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	t0 := time.Now().UTC().Add(-5 * time.Minute)

	// P1 -> M_deep (compacted via BranchJoinMainDigest) + Aside [A1 -> A1_reply] -> Join -> P2 (catalyst)
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1: Design storage engine")
	p1.Timestamp = t0
	p1.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p1})

	anchor := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Fork aside")
	anchor.Timestamp = t0.Add(time.Second)
	anchor.GraphID = asideGID
	anchor.Data, _ = json.Marshal(thinkgraph.BranchAnchor{ParentBranch: "main", ForkPoint: p1.ID})
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: anchor})

	a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "ASIDE_PROMPT_VERBATIM: Use striped locks")
	a1.Timestamp = t0.Add(2 * time.Second)
	a1.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1})

	a1Reply := thinkgraph.NewEvent(thinkgraph.EventModel, "ASIDE_REPLY_VERBATIM: 256-way striped mutexes work cleanly")
	a1Reply.Timestamp = t0.Add(3 * time.Second)
	a1Reply.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1Reply})

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS")
	mDeep.Timestamp = t0.Add(4 * time.Second)
	mDeep.GraphID = mainGID
	mDeep.Metadata["context_compacted"] = "true"
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: mDeep})

	digestID := uuid.NewV7()
	_ = graphDB.SaveDigest(ctx, mainAddr, thinkgraph.DigestMeta{
		ID:               digestID,
		Title:            "Storage Engine Treatise Digest",
		Summary:          "DISTILLED_TREATISE_DIGEST_SUMMARY",
		Tags:             []string{"storage"},
		SummarizedEvents: []uuid.UUID{mDeep.ID},
	})

	join := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined with main_digest")
	join.Timestamp = t0.Add(5 * time.Second)
	join.GraphID = mainGID
	join.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:     asideName,
		JoinedGraphID:    asideGID,
		ForkPoint:        p1.ID,
		TipNodeID:        a1Reply.ID,
		Mode:             thinkgraph.BranchJoinMainDigest,
		DigestID:         digestID,
		CompactedNodeIDs: []uuid.UUID{mDeep.ID},
	})
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: join})

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P2: Now implement FileLedger")
	p2.Timestamp = t0.Add(6 * time.Second)
	p2.Tags = []string{"storage"}
	p2.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p2})

	reg := config.NewRegistry()
	space := compactTestSpace{}
	reg.RegisterThinkState("golang", space)
	reg.RegisterConfig("golang", space.Config())

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)

	// 1. UI Timeline read still sees mDeep (not tombstoned/hidden!), while LLM WorkingMemory omits mDeep's raw tokens,
	// includes the distilled Digest in LongTermMemory, and keeps the spliced Aside turns verbatim without structural noise!
	uiTimeline, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline failed: %v", err)
	}
	foundDeepInUI := false
	for _, n := range uiTimeline {
		if n.ID == mDeep.ID {
			foundDeepInUI = true
		}
	}
	if !foundDeepInUI {
		t.Errorf("expected context_compacted node %s to remain visible in UI timeline", mDeep.ID)
	}

	assembled, _, err := assembler.Assemble(ctx, mainAddr, uuid.Nil(), p2.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}

	var wmJoined strings.Builder
	for _, ev := range assembled.Trajectory.WorkingMemory {
		wmJoined.WriteString(ev.Content)
		wmJoined.WriteByte('\n')
	}
	wmStr := wmJoined.String()

	if strings.Contains(wmStr, "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS") {
		t.Errorf("expected context_compacted node omitted from WorkingMemory, got:\n%s", wmStr)
	}
	if !strings.Contains(wmStr, "ASIDE_PROMPT_VERBATIM") || !strings.Contains(wmStr, "ASIDE_REPLY_VERBATIM") {
		t.Errorf("expected spliced Aside turns verbatim in WorkingMemory, got:\n%s", wmStr)
	}
	if strings.Contains(wmStr, "Fork aside") || strings.Contains(wmStr, "Rejoined with main_digest") {
		t.Errorf("structural EventBranchAnchor / EventBranchJoin text leaked into WorkingMemory:\n%s", wmStr)
	}
	if !strings.Contains(strings.Join(assembled.Trajectory.LongTermMemory, "\n"), "DISTILLED_TREATISE_DIGEST_SUMMARY") {
		t.Errorf("expected distilled treatise digest in LongTermMemory, got: %+v", assembled.Trajectory.LongTermMemory)
	}

	// 2. Explicit pinned_context="true" overrides context_compacted="true"
	if err := graphDB.SaveMutation(ctx, mainAddr, thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  mDeep.ID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{"pinned_context": "true"},
	}); err != nil {
		t.Fatalf("SaveMutation(pinned_context) failed: %v", err)
	}

	pinnedBundle, _, err := assembler.Assemble(ctx, mainAddr, uuid.Nil(), p2.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble(pinned override) failed: %v", err)
	}
	var pinnedWM strings.Builder
	for _, ev := range pinnedBundle.Trajectory.WorkingMemory {
		pinnedWM.WriteString(ev.Content)
		pinnedWM.WriteByte('\n')
	}
	if !strings.Contains(pinnedWM.String(), "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS") {
		t.Errorf("expected pinned_context='true' to re-include node in WorkingMemory, got:\n%s", pinnedWM.String())
	}
}
