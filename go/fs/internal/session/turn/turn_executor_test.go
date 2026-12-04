package turn_test

import (
	"context"
	"errors"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type teTestModelClient struct {
	responses      []llm.StreamChunk
	callIndex      int
	capturedSpec   thinkstate.ModelSpec
	capturedModel  string
	capturedBundle cognition.ThinkBundle
}

func (client *teTestModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	client.capturedSpec = model
	client.capturedModel = model.Name
	client.capturedBundle = bundle
	return func(yield func(llm.StreamChunk, error) bool) {
		for client.callIndex < len(client.responses) {
			resp := client.responses[client.callIndex]
			client.callIndex++
			if !yield(resp, nil) {
				return
			}
		}
	}
}

type teTestChatEngine struct{}

func (engine *teTestChatEngine) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (engine *teTestChatEngine) Snapshot(ctx context.Context, chatID, message string) (string, error) {
	return "mock-sha", nil
}
func (engine *teTestChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (engine *teTestChatEngine) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (engine *teTestChatEngine) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (engine *teTestChatEngine) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (engine *teTestChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "+ mock diff", nil
}

type teTestThinkSpace struct{}

func (space *teTestThinkSpace) Config() thinkstate.Config {
	cfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "test-manager"},
			Worker:  thinkstate.WorkerConfig{Model: "test-worker"},
		},
		Timeouts: thinkstate.TimeoutsConfig{TurnSeconds: 300},
	}
	cfg.ApplyDefaults()
	return cfg
}
func (space *teTestThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (space *teTestThinkSpace) Mapbook() thinkstate.Mapbook   { return space }
func (space *teTestThinkSpace) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (space *teTestThinkSpace) Patcher() workbench.Patcher { return nil }
func (space *teTestThinkSpace) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (space *teTestThinkSpace) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

type teTestUI struct {
	streamedNodes []thinkgraph.Node
	chunks        []thinkspace.NodeChunk
}

func (ui *teTestUI) OnTextChunk(chunk thinkspace.NodeChunk) {
	ui.chunks = append(ui.chunks, chunk)
}
func (ui *teTestUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	ui.streamedNodes = append(ui.streamedNodes, node)
}
func (ui *teTestUI) ConfirmTransition(targetThinkState string, reasoning string) bool { return true }
func (ui *teTestUI) ChooseNextStep() (flows.FlowStrategy, bool) {
	return flows.StrategyManual, false
}
func (ui *teTestUI) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	var branch string
	if len(options) > 0 {
		branch = options[0].BranchRef
	}
	return gate.CandidateReviewSelection{SelectedBranch: branch, Accepted: len(options) > 0}
}
func (ui *teTestUI) ReviewContext(ctxData gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: true}
}
func (ui *teTestUI) GetChunkChannel() chan<- thinkspace.NodeChunk { return nil }

type teInteractiveFallbackUI struct {
	teTestUI
	decisions    []gate.ModelFallbackDecision
	capturedReqs []gate.ModelFallbackRequest
}

func (ui *teInteractiveFallbackUI) ResolveModelFallback(req gate.ModelFallbackRequest) gate.ModelFallbackDecision {
	ui.capturedReqs = append(ui.capturedReqs, req)
	if len(ui.decisions) == 0 {
		return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
	}
	next := ui.decisions[0]
	ui.decisions = ui.decisions[1:]
	return next
}

type teTestEmitter struct {
	events []telemetry.Event
}

func (emitter *teTestEmitter) Emit(channel string, event telemetry.Event) {
	emitter.events = append(emitter.events, event)
}

func setupExecutorTest(t *testing.T, spaceID, chatID string) (*turn.TurnExecutor, *thinkspace.Service, *teTestModelClient) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &teTestChatEngine{} }, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}

	client := &teTestModelClient{}
	workspaceService := svcManager.GetService(spaceID)

	executor := turn.NewTurnExecutor(logger, client, workspaceService)

	return executor, workspaceService, client
}

func TestTurnExecutor_Execute_UsesExplicitTargetModelSpec(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, _, client := setupExecutorTest(t, "golang", "test-model")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-model",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{{Text: "Worker output"}}

	ui := &teTestUI{}
	wantSpec := thinkstate.ModelSpec{
		Intention: "code_generation",
		Family:    "gemini",
		Name:      "gemini-4-hydrogen",
		Thinking:  "medium",
	}
	_, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), wantSpec, false, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, &teTestEmitter{})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if client.capturedSpec != wantSpec {
		t.Errorf("expected TurnExecutor to dispatch %+v, got %+v", wantSpec, client.capturedSpec)
	}
}

func TestTurnExecutor_StreamsThoughtsToTelemetryWithoutPersistingToResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thoughts")
	responseID := uuid.NewV7()
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thoughts",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{Thought: "**Checking package boundaries**\nReviewing interfaces."},
		{Text: "Clean response."},
	}

	ui := &teTestUI{}
	emitter := &teTestEmitter{}
	_, err := executor.Execute(ctx, address, responseID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, emitter)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	foundThought := false
	for _, ev := range emitter.events {
		if ev.Type == "thought" && strings.Contains(ev.Message, "Checking package boundaries") {
			foundThought = true
		}
	}
	if !foundThought {
		t.Errorf("expected thought telemetry event in emitter, got %+v", emitter.events)
	}

	if len(ui.chunks) != 1 || ui.chunks[0].Text != "Clean response." {
		t.Errorf("expected only answer text streamed to UI chunks, got %+v", ui.chunks)
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) != 1 || timeline[0].Content != "Clean response." {
		t.Errorf("expected persisted model node to exclude thoughts, got %+v (err=%v)", timeline, err)
	}
}

func TestTurnExecutor_Execute_StandardResponse_StreamsChunksAndFinalDurableNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thread")
	responseID := uuid.NewV7()
	parentID := uuid.NewV7()

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thread",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{Text: "Hello "},
		{Text: "world"},
	}

	registry := tools.NewRegistry()
	ui := &teTestUI{}

	signal, err := executor.Execute(ctx, address, responseID, parentID, thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, &teTestEmitter{})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if _, ok := signal.(*signals.SignalTerminal); !ok {
		t.Errorf("Expected SignalTerminal for standard response, got %T", signal)
	}

	if len(ui.chunks) != 2 || ui.chunks[0].Text != "Hello " || ui.chunks[1].Text != "world" {
		t.Fatalf("Expected 2 live text chunks ('Hello ', 'world'), got %+v", ui.chunks)
	}

	if len(ui.streamedNodes) != 1 {
		t.Fatalf("Expected exactly 1 durable node stream (no fake shell node), got %d", len(ui.streamedNodes))
	}

	finalNode := ui.streamedNodes[0]
	if finalNode.ID != responseID || finalNode.Content != "Hello world" {
		t.Errorf("Unexpected final node: %+v", finalNode)
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) == 0 || timeline[len(timeline)-1].ID != responseID {
		t.Errorf("Expected persisted node ID to match responseID (err=%v)", err)
	}
}

func TestTurnExecutor_Execute_RoutesToToolWithoutOrphanShellNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thread")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thread",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{
			ToolCalls: []llm.ToolCall{{
				Name: "scaffold_thinkstate",
				Args: map[string]any{
					"target_think_state": "concept",
					"reasoning":          "Time to plan",
				},
			}},
		},
	}

	registry := tools.NewRegistry()
	registry.Register(tools.NewScaffoldThinkStateTool([]string{"concept"}))

	ui := &teTestUI{}
	signal, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, nil)
	if err != nil {
		t.Fatalf("Expected nil error, got %v", err)
	}

	tr, ok := signal.(*signals.SignalTransition)
	if !ok || tr.TargetThinkState != "concept" {
		t.Fatalf("Expected SignalTransition to concept, got %+v", signal)
	}

	if len(ui.streamedNodes) != 0 {
		t.Errorf("Expected zero streamed UI graph nodes on silent tool yield, got %d", len(ui.streamedNodes))
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) != 0 {
		t.Errorf("Expected zero persisted nodes on direct tool intercept, got %d (err=%v)", len(timeline), err)
	}
}

func TestTurnExecutor_Execute_UnknownToolFeedbackAndMaxIterations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, _, client := setupExecutorTest(t, "golang", "test-unknown-tool")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-unknown-tool",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{ToolCalls: []llm.ToolCall{{Name: "hallucinated_tool"}}},
		{Text: "Recovered after tool error"},
	}

	ui := &teTestUI{}
	signal, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "test-manager"}, false, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, nil)
	if err != nil {
		t.Fatalf("expected recovery after unknown tool feedback, got error: %v", err)
	}
	if _, ok := signal.(*signals.SignalTerminal); !ok {
		t.Errorf("expected SignalTerminal, got %T", signal)
	}
	foundToolFeedback := false
	for _, ev := range client.capturedBundle.Trajectory.WorkingMemory {
		if strings.Contains(ev.Content, "hallucinated_tool") && strings.Contains(ev.Content, "not available") {
			foundToolFeedback = true
		}
	}
	if !foundToolFeedback {
		t.Errorf("expected system error feedback for unknown tool in WorkingMemory")
	}
}

func TestTurnExecutor_StampsAssignedTagsOnPromptAndModelNodes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-tags-stamp")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-tags-stamp",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Implement Bearer auth")
	promptEv.GraphID = address.GraphID
	if err := wsService.Dispatcher().AppendEvent(ctx, address, promptEv); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	client.responses = []llm.StreamChunk{
		{
			ToolCalls: []llm.ToolCall{{
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Add Bearer token authentication",
					"assigned_tags":  []any{"auth", "middleware"},
					"context_digest": "Auth context",
					"agent_count":    1,
					"agent_instructions": []any{
						map[string]any{
							"approach":    "middleware",
							"instruction": "Write Bearer middleware",
						},
					},
				},
			}},
		},
	}

	registry := tools.NewRegistry()
	registry.Register(tools.NewProposeChangeTool())

	ui := &teTestUI{}
	sig, err := executor.Execute(ctx, address, uuid.NewV7(), promptEv.ID, thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	dispatchSig, ok := sig.(*signals.SignalDispatchFlow)
	if !ok || len(dispatchSig.Tags) != 2 || dispatchSig.Tags[0] != "auth" {
		t.Fatalf("expected SignalDispatchFlow with [auth middleware], got %+v", sig)
	}
}

type fallbackMockClient struct {
	failModel     string
	seenSpecs     []thinkstate.ModelSpec
	fallbackReply string
}

func (c *fallbackMockClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.seenSpecs = append(c.seenSpecs, model)
	return func(yield func(llm.StreamChunk, error) bool) {
		if model.Name == c.failModel {
			yield(llm.StreamChunk{}, errors.New("Error 503: high demand"))
			return
		}
		yield(llm.StreamChunk{Text: c.fallbackReply}, nil)
	}
}

func TestTurnExecutor_FallsBackToSecondaryModelOnPreChunkFailureAndRecordsActualModelInRecipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, wsService, _ := setupExecutorTest(t, "golang", "test-fallback")
	fbClient := &fallbackMockClient{
		failModel:     "gemini-4-neon",
		fallbackReply: "Answered cleanly by fallback model",
	}
	executor := turn.NewTurnExecutor(nil, fbClient, wsService)

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-fallback",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	specWithFallback := thinkstate.ModelSpec{
		Intention:        "simple_chat",
		Family:           "gemini",
		Name:             "gemini-4-neon",
		Thinking:         "low",
		FallbackFamily:   "gemini",
		FallbackName:     "gemini-4-hydrogen",
		FallbackThinking: "low",
	}

	ui := &teTestUI{}
	respID := uuid.NewV7()
	_, err := executor.Execute(ctx, address, respID, uuid.Nil(), specWithFallback, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, nil)
	if err != nil {
		t.Fatalf("expected fallback model to rescue pre-chunk 503, got error: %v", err)
	}

	if len(fbClient.seenSpecs) != 2 || fbClient.seenSpecs[0].Name != "gemini-4-neon" || fbClient.seenSpecs[1].Name != "gemini-4-hydrogen" {
		t.Fatalf("expected [gemini-4-neon -> gemini-4-hydrogen], got %+v", fbClient.seenSpecs)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	recID := nodes[0].Metadata["context_recipe_id"]
	loadedRecipe, err := wsService.RecipeStore(address).LoadRecipe(recID)
	if err != nil {
		t.Fatalf("LoadRecipe(%q) failed: %v", recID, err)
	}
	if loadedRecipe.Model != "gemini-4-hydrogen" {
		t.Errorf("expected ContextRecipe to record actual fallback model 'gemini-4-hydrogen', got %q", loadedRecipe.Model)
	}
}

func TestTurnExecutor_InteractiveModelFallbackGate_RetryPrimaryThenSwitchToFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, wsService, _ := setupExecutorTest(t, "golang", "test-interactive-fb")
	fbClient := &fallbackMockClient{
		failModel:     "gemini-4-carbon",
		fallbackReply: "Fallback model completed architect step",
	}
	executor := turn.NewTurnExecutor(nil, fbClient, wsService)

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-interactive-fb",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	spec := thinkstate.ModelSpec{
		Intention:        "architect",
		Family:           "gemini",
		Name:             "gemini-4-carbon",
		Thinking:         "high",
		FallbackFamily:   "gemini",
		FallbackName:     "gemini-4-hydrogen",
		FallbackThinking: "high",
	}

	ui := &teInteractiveFallbackUI{
		decisions: []gate.ModelFallbackDecision{
			{Action: gate.ModelFallbackRetryPrimary, Scope: gate.FallbackScopeAsk},
			{Action: gate.ModelFallbackUseFallback, Scope: gate.FallbackScopeNextHour},
		},
	}

	respID := uuid.NewV7()
	_, err := executor.Execute(
		turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{Role: "manager"}),
		address,
		respID,
		uuid.Nil(),
		spec,
		true,
		&teTestThinkSpace{},
		cognition.ThinkBundle{},
		tools.NewRegistry(),
		ui,
		ui,
		nil,
	)
	if err != nil {
		t.Fatalf("expected interactive retry -> fallback to succeed, got: %v", err)
	}

	if len(ui.capturedReqs) != 2 || ui.capturedReqs[0].PrimaryModel != "gemini-4-carbon" || ui.capturedReqs[0].FallbackModel != "gemini-4-hydrogen" {
		t.Fatalf("expected 2 interactive fallback requests, got %+v", ui.capturedReqs)
	}
	if len(fbClient.seenSpecs) != 3 ||
		fbClient.seenSpecs[0].Name != "gemini-4-carbon" ||
		fbClient.seenSpecs[1].Name != "gemini-4-carbon" ||
		fbClient.seenSpecs[2].Name != "gemini-4-hydrogen" {
		t.Fatalf("expected model attempts [carbon, carbon, hydrogen], got %+v", fbClient.seenSpecs)
	}

	// Verify user clicking Cancel surfaces the primary failure cleanly
	cancelUI := &teInteractiveFallbackUI{
		decisions: []gate.ModelFallbackDecision{
			{Action: gate.ModelFallbackCancel},
		},
	}
	if _, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), spec, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), cancelUI, cancelUI, nil); err == nil {
		t.Errorf("expected error when user cancels at model fallback prompt")
	}
}
