package turn_test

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

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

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
		return &teTestChatEngine{}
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

	// Turn 1: user prompt + model reply so Turn 2 has genuine back-and-forth WorkingMemory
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

	// Turn 2 catalyst
	catalystPrompt := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Check module dependencies")
	catalystPrompt.Tags = []string{"dependencies"}
	catalystPrompt.GraphID = chatAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, chatAddr, catalystPrompt); err != nil {
		t.Fatalf("AppendEvent(catalystPrompt) failed: %v", err)
	}

	client := &teTestModelClient{
		responses: []llm.StreamChunk{{Text: "Module uses Go 1.24 with zero external dependencies."}},
	}
	executor := turn.NewTurnExecutor(logger, client, svc)
	assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), baseRegistry, workspaceRoot)
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	cogStep := turn.NewCognitionStep(logger, sess, baseRegistry, svc, assembler, nil, nil, executor, nil, nil)
	turnID := uuid.NewV7()
	out, err := cogStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: chatAddr,
		TurnID:        turnID,
		CatalystID:    catalystPrompt.ID,
	}, flows.FlowDirective{
		StepID: "mgr",
		Action: flows.ActionRunLLM,
	})
	if err != nil {
		t.Fatalf("CognitionStep.Execute failed: %v", err)
	}

	nodes, err := graphDB.GetNodes(ctx, chatAddr, []string{out.NodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes(responseID) failed: %v", err)
	}
	recipeID := nodes[0].Metadata["context_recipe_id"]
	if recipeID == "" {
		t.Fatalf("expected persisted EventModel node to carry metadata['context_recipe_id'], got %+v", nodes[0].Metadata)
	}

	compiler := turn.NewRecipeCompiler(logger, baseRegistry, svc, assembler)

	// Immediately after Turn 2 completes (before any post-turn edits), T_sent and T_now must be 100% identical
	unchangedCmp, err := compiler.Compare(ctx, chatAddr, recipeID)
	if err != nil {
		t.Fatalf("initial compiler.Compare failed: %v", err)
	}
	if unchangedCmp.Recipe.ConfigScope != string(config.ConfigScopeSpace) {
		t.Errorf("expected T_sent ConfigScope 'space', got %q", unchangedCmp.Recipe.ConfigScope)
	}
	if unchangedCmp.AsSent.Trajectory.Catalyst.Content != "Check module dependencies" {
		t.Errorf("unexpected T_sent catalyst: %q", unchangedCmp.AsSent.Trajectory.Catalyst.Content)
	}
	if !unchangedCmp.Delta.Identical {
		t.Errorf("expected Delta.Identical=true immediately after turn before any mutations, got %+v", unchangedCmp.Delta)
	}

	// Mutate all 4 state dimensions after T_sent:
	// 1. Inline-edit priorPrompt via ContentMutation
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

	// 2. Add a sticky digest
	if err := svc.AppendDigest(ctx, chatAddr, "New architectural invariant added later", []string{"dependencies"}, true, nil); err != nil {
		t.Fatalf("AppendDigest failed: %v", err)
	}

	// 3. Update workbench src/go.mod on disk
	updatedGoMod := "module example.com/demo\n\ngo 1.27\nrequire golang.org/x/sync v0.12.0\n"
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(updatedGoMod), 0644); err != nil {
		t.Fatalf("WriteFile(updated go.mod) failed: %v", err)
	}

	// 4. Create a per-chat YAML override at <space>/chats/<chatID>/configs/golang.yaml
	chatCfgDir := filepath.Join(workspaceRoot, "golang", "chats", chatAddr.ChatID, "configs")
	if err := os.MkdirAll(chatCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll(chatCfgDir) failed: %v", err)
	}
	chatOverrideYAML := `golang:
  version: 1
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Custom per-chat Go 1.27 strict mode rules."
  roles:
    manager:
      model: "simple_chat"
      system_prompt: "Custom chat manager."
    worker:
      model: "code_generation"
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "golang.yaml"), []byte(chatOverrideYAML), 0644); err != nil {
		t.Fatalf("WriteFile(chat golang.yaml) failed: %v", err)
	}

	comparison, err := compiler.Compare(ctx, chatAddr, recipeID)
	if err != nil {
		t.Fatalf("compiler.Compare failed: %v", err)
	}

	// T_sent must remain 100% immune to all 4 post-turn mutations
	if comparison.AsSent.Workbench[0].Content != initialGoMod {
		t.Errorf("T_sent workbench file drifted: %q", comparison.AsSent.Workbench[0].Content)
	}
	if len(comparison.AsSent.Trajectory.WorkingMemory) != 2 || comparison.AsSent.Trajectory.WorkingMemory[0].Content != "Earlier context v1" {
		t.Errorf("T_sent working memory drifted: %+v", comparison.AsSent.Trajectory.WorkingMemory)
	}
	if strings.Contains(comparison.AsSent.Rules.Persona, "Custom per-chat Go 1.27") {
		t.Errorf("T_sent persona leaked later chat override")
	}

	// T_now and Delta must reflect every single post-turn change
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
