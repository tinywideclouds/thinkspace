package bundle_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestRecipeCompiler_PreservesAsideSubGraphInsteadOfClobberingWithActiveMainBranch(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return rcMockVersioner{}
	}, graphDB)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	spaceID := "golang"
	meta, err := svcMgr.CreateChat(ctx, spaceID, "Aside Recipe Compare")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	chatID := meta.ID
	svc := svcMgr.GetService(spaceID)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}

	// Persist ChatMeta with ActiveBranch = "main" (matching live session behavior during an Aside!)
	if err := svcMgr.UpdateChatMeta(spaceID, chatID, func(m *thinkspace.ChatMeta) {
		m.ActiveBranch = thinkgraph.MainSubGraphName
		m.ActiveThinkState = "golang"
		m.BranchGraphIDs = map[string]string{
			thinkgraph.MainSubGraphName: mainGID.String(),
			asideName:                   asideGID.String(),
		}
	}); err != nil {
		t.Fatalf("UpdateChatMeta failed: %v", err)
	}

	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	// Seed completed Turn 1 on main, then fork aside, then add a LATER Turn 2 on main that Aside must NOT see
	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Main P1")
	p1.GraphID = mainGID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, p1)

	m1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Main M1")
	m1.GraphID = mainGID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, m1)

	anchor := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Branched from main")
	anchor.GraphID = asideGID
	anchor.Data, _ = json.Marshal(thinkgraph.BranchAnchor{ParentBranch: "main", ForkPoint: m1.ID})
	_ = svc.Dispatcher().AppendEvent(ctx, asideAddr, anchor)

	asideQ1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Aside Q1: Mosul vs Nineveh")
	asideQ1.GraphID = asideGID
	_ = svc.Dispatcher().AppendEvent(ctx, asideAddr, asideQ1)

	asideR1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Aside R1: Modern Mosul")
	asideR1.GraphID = asideGID
	_ = svc.Dispatcher().AppendEvent(ctx, asideAddr, asideR1)

	asideQ2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Aside Q2: Follow-up on Tell Kuyunjik")
	asideQ2.GraphID = asideGID
	_ = svc.Dispatcher().AppendEvent(ctx, asideAddr, asideQ2)

	// Add a post-fork turn on main that must NEVER leak into Aside Q2's T_now simulation
	mainPostFork := thinkgraph.NewEvent(thinkgraph.EventPrompt, "MAIN_POST_FORK_UNRELATED_PROMPT")
	mainPostFork.GraphID = mainGID
	_ = svc.Dispatcher().AppendEvent(ctx, mainAddr, mainPostFork)

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	goSpace, _ := reg.GetThinkState("golang")
	prov, _ := reg.GetProvenance("golang")

	sentBundle, gd, err := assembler.AssembleForRoleWithRegistry(ctx, asideAddr, uuid.Nil(), asideQ2.ID, "chat", "golang", goSpace, reg)
	if err != nil {
		t.Fatalf("AssembleForRoleWithRegistry(aside) failed: %v", err)
	}

	var workingIDs []uuid.UUID
	for _, n := range gd.Timeline {
		workingIDs = append(workingIDs, n.ID)
	}

	store := svc.RecipeStore(mainAddr)
	rec, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:   uuid.NewV7(),
		CatalystNodeID: asideQ2.ID,
		SubGraphName:   asideName,
		Role:           "chat",
		Model:          "gemini-4-neon",
		ThinkState:     "golang",
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
		WorkingNodeIDs: workingIDs,
	}, sentBundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if err := store.SaveRecipe(rec); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	// Pass mainAddr (just as RecipeAPI.resolveServiceAndChat does when ActiveBranch == "main")!
	compiler := bundle.NewRecipeCompiler(logger, reg, svc, assembler)
	cmp, err := compiler.Compare(ctx, mainAddr, rec.ID.String())
	if err != nil {
		t.Fatalf("compiler.Compare(aside recipe via mainAddr) failed: %v", err)
	}

	if !cmp.Delta.Identical {
		t.Errorf("expected Delta.Identical=true for unmodified Aside recipe even when ActiveBranch=='main', got delta=%+v", cmp.Delta)
	}
	for _, wm := range cmp.AsNow.Trajectory.WorkingMemory {
		if strings.Contains(wm.Content, "MAIN_POST_FORK_UNRELATED_PROMPT") {
			t.Errorf("post-fork main prompt leaked into Aside AsNow simulation: %+v", cmp.AsNow.Trajectory.WorkingMemory)
		}
	}
}
