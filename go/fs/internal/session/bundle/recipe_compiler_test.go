package bundle_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type rcMockVersioner struct{}

func (rcMockVersioner) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (rcMockVersioner) Snapshot(ctx context.Context, chatID, message string) (string, error) {
	return "mock-sha", nil
}
func (rcMockVersioner) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (rcMockVersioner) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (rcMockVersioner) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (rcMockVersioner) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (rcMockVersioner) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "+ mock diff", nil
}

func TestRecipeCompiler_EndToEndCaptureAsSentAndSimulateAsNowWithChatYAMLOverride(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return rcMockVersioner{}
	}, graphDB)
	svcManager.SetConfigScaffolder(func(configsDir string) {
		config.ScaffoldDefaults(logger, configsDir)
	})

	baseRegistry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	svc := svcManager.GetService("golang")
	chatAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-recipe-e2e",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	wbDir := svc.WorkbenchDirectory("golang")
	if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	initialGoMod := "module example.com/demo\n\ngo 1.24\n"
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(initialGoMod), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}

	priorPrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Earlier context v1")
	priorPrompt.GraphID = chatAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, chatAddr, priorPrompt); err != nil {
		t.Fatalf("AppendEvent(priorPrompt) failed: %v", err)
	}
	time.Sleep(2 * time.Millisecond)

	priorReply := thinkgraph.NewEvent(thinkgraph.EventModel, "Acknowledged v1 context.")
	priorReply.GraphID = chatAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, chatAddr, priorReply); err != nil {
		t.Fatalf("AppendEvent(priorReply) failed: %v", err)
	}
	time.Sleep(2 * time.Millisecond)

	catalystPrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Check module dependencies")
	catalystPrompt.Tags = []string{"dependencies"}
	catalystPrompt.GraphID = chatAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, chatAddr, catalystPrompt); err != nil {
		t.Fatalf("AppendEvent(catalystPrompt) failed: %v", err)
	}

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), baseRegistry, workspaceRoot)
	effectiveReg := bundle.ResolveEffectiveRegistry(baseRegistry, svc, chatAddr)
	goSpace, ok := effectiveReg.GetThinkState("golang")
	if !ok {
		t.Fatalf("expected golang ThinkState in default registry")
	}
	prov, _ := effectiveReg.GetProvenance("golang")

	sentBundle, graphData, err := assembler.AssembleForRoleWithRegistry(
		ctx,
		chatAddr,
		uuid.Nil(),
		catalystPrompt.ID,
		"manager",
		"golang",
		goSpace,
		effectiveReg,
	)
	if err != nil {
		t.Fatalf("AssembleForRoleWithRegistry failed: %v", err)
	}

	var digestIDs, workingIDs []uuid.UUID
	for _, d := range graphData.Digests {
		digestIDs = append(digestIDs, d.ID)
	}
	for _, n := range graphData.Timeline {
		workingIDs = append(workingIDs, n.ID)
	}

	mgrSpec := goSpace.Config().RoleModelSpec("manager")
	responseID := uuid.NewV7()
	store := svc.RecipeStore(chatAddr)
	savedRecipe, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:   responseID,
		CatalystNodeID: catalystPrompt.ID,
		SubGraphName:   chatAddr.SubGraph.Name,
		Role:           "manager",
		ModelFamily:    mgrSpec.Family,
		Model:          mgrSpec.Name,
		Thinking:       mgrSpec.Thinking,
		ThinkState:     "golang",
		ConfigScope:    string(prov.Scope),
		ConfigRawYAML:  prov.RawYAML,
		PrimaryFocus:   graphData.Focus.PrimaryFocus,
		RelatedContext: graphData.Focus.RelatedContext,
		DormantLenses:  graphData.Focus.DormantLenses,
		DigestIDs:      digestIDs,
		WorkingNodeIDs: workingIDs,
		WorkbenchHeads: svc.WorkbenchHeadsMap(ctx),
	}, sentBundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if err := store.SaveRecipe(savedRecipe); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}
	if err := svc.AppendModelResponseWithMeta(
		ctx,
		chatAddr,
		responseID,
		"Module uses Go 1.24 with zero external dependencies.",
		nil,
		catalystPrompt.ID,
		map[string]string{"context_recipe_id": savedRecipe.ID.String()},
	); err != nil {
		t.Fatalf("AppendModelResponseWithMeta failed: %v", err)
	}

	compiler := bundle.NewRecipeCompiler(logger, baseRegistry, svc, assembler)
	recipeID := savedRecipe.ID.String()

	unchangedCmp, err := compiler.Compare(ctx, chatAddr, recipeID)
	if err != nil {
		t.Fatalf("initial compiler.Compare failed: %v", err)
	}
	if unchangedCmp.Recipe.ConfigScope != string(config.ConfigScopeSpace) {
		t.Errorf("expected T_sent ConfigScope 'space', got %q", unchangedCmp.Recipe.ConfigScope)
	}
	if unchangedCmp.Recipe.Model != "gemini-4-carbon" || unchangedCmp.Recipe.Thinking != "high" {
		t.Errorf("expected T_sent recipe to record gemini-4-carbon (high), got %+v", unchangedCmp.Recipe)
	}
	if unchangedCmp.AsSent.Trajectory.Catalyst.Content != "Check module dependencies" {
		t.Errorf("unexpected T_sent catalyst: %q", unchangedCmp.AsSent.Trajectory.Catalyst.Content)
	}
	if !unchangedCmp.Delta.Identical {
		t.Errorf("expected Delta.Identical=true immediately after turn before any mutations, got %+v", unchangedCmp.Delta)
	}

	// Verify isolated synthesis role simulation also preserves exact role persona without false drift
	synthSpec := goSpace.Config().RoleModelSpec("synthesis")
	synthBundle := assembler.AssembleWorkerBundle(
		ctx,
		chatAddr.ProjectID,
		goSpace,
		goSpace.Config().RoleSystemPrompt("synthesis"),
		"Candidate digest",
		"Merge verified files",
		nil,
	)
	if patcher := thinkstate.ResolvePatcher(goSpace, synthSpec.Name); patcher != nil {
		synthBundle.Rules.FormattingConstraints = patcher.SystemInstructions()
	}
	synthRecipe, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:  uuid.NewV7(),
		SubGraphName:  "flow-test",
		Role:          "synthesis",
		ModelFamily:   synthSpec.Family,
		Model:         synthSpec.Name,
		Thinking:      synthSpec.Thinking,
		ThinkState:    "golang",
		ConfigScope:   string(prov.Scope),
		ConfigRawYAML: prov.RawYAML,
	}, synthBundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle(synthesis) failed: %v", err)
	}
	_ = store.SaveRecipe(synthRecipe)
	synthCmp, err := compiler.Compare(ctx, chatAddr, synthRecipe.ID.String())
	if err != nil {
		t.Fatalf("compiler.Compare(synthesis) failed: %v", err)
	}
	if !synthCmp.Delta.Identical {
		t.Errorf("expected synthesis role Delta.Identical=true before mutations, got %+v", synthCmp.Delta)
	}

	// Apply live graph, digest, file, and chat YAML mutations
	if err := svc.SaveMutation(ctx, chatAddr, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  priorPrompt.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: "Amended earlier context v2",
	}); err != nil {
		t.Fatalf("SaveMutation failed: %v", err)
	}

	if err := svc.AppendDigest(ctx, chatAddr, "Dependencies Invariant", "New architectural invariant added later", []string{"dependencies"}, true, nil); err != nil {
		t.Fatalf("AppendDigest failed: %v", err)
	}

	updatedGoMod := "module example.com/demo\n\ngo 1.27\nrequire golang.org/x/sync v0.12.0\n"
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(updatedGoMod), 0644); err != nil {
		t.Fatalf("WriteFile(updated go.mod) failed: %v", err)
	}

	chatCfgDir := filepath.Join(workspaceRoot, "golang", "chats", chatAddr.ChatID, "configs")
	if err := os.MkdirAll(chatCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll(chatCfgDir) failed: %v", err)
	}
	chatOverrideYAML := `golang:
  version: 3
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Custom per-chat Go 1.27 strict mode rules."
  roles:
    manager:
      intention: "simple_chat"
      system_prompt: "Custom chat manager."
    worker:
      intention: "code_generation"
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "golang.yaml"), []byte(chatOverrideYAML), 0644); err != nil {
		t.Fatalf("WriteFile(chat golang.yaml) failed: %v", err)
	}

	comparison, err := compiler.Compare(ctx, chatAddr, recipeID)
	if err != nil {
		t.Fatalf("compiler.Compare failed: %v", err)
	}

	if comparison.AsSent.Workbench[0].Content != initialGoMod {
		t.Errorf("T_sent workbench file drifted: %q", comparison.AsSent.Workbench[0].Content)
	}
	if len(comparison.AsSent.Trajectory.WorkingMemory) != 2 || comparison.AsSent.Trajectory.WorkingMemory[0].Content != "Earlier context v1" {
		t.Errorf("T_sent working memory drifted: %+v", comparison.AsSent.Trajectory.WorkingMemory)
	}
	if strings.Contains(comparison.AsSent.Rules.Persona, "Custom per-chat Go 1.27") {
		t.Errorf("T_sent persona leaked later chat override")
	}

	if comparison.CurrentConfigScope != string(config.ConfigScopeChat) || !comparison.Delta.ConfigChanged {
		t.Errorf("expected CurrentConfigScope='chat' and ConfigChanged=true, got scope=%q delta=%+v", comparison.CurrentConfigScope, comparison.Delta)
	}
	if !comparison.Delta.PersonaChanged || !strings.Contains(comparison.AsNow.Rules.Persona, "Custom per-chat Go 1.27 strict mode rules.") {
		t.Errorf("expected T_now persona to reflect chat YAML override")
	}
	if !comparison.Delta.WorkingMemoryChanged || comparison.AsNow.Trajectory.WorkingMemory[0].Content != "Amended earlier context v2" {
		t.Errorf("expected WorkingMemoryChanged=true with amended prompt, got %+v", comparison.AsNow.Trajectory.WorkingMemory)
	}
	if comparison.Delta.AddedLongTermCount < 1 {
		t.Errorf("expected AddedLongTermCount >= 1 after new sticky digest, got %d", comparison.Delta.AddedLongTermCount)
	}
	if len(comparison.Delta.FileDeltas) != 1 || comparison.Delta.FileDeltas[0].Path != "src/go.mod" || comparison.Delta.FileDeltas[0].Status != "modified" {
		t.Errorf("expected src/go.mod modified file delta, got %+v", comparison.Delta.FileDeltas)
	}
}
