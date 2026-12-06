package session_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type csMockChatEngine struct{}

func (e *csMockChatEngine) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (e *csMockChatEngine) Snapshot(ctx context.Context, chatID, message string) (string, error) {
	return "", nil
}
func (e *csMockChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (e *csMockChatEngine) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (e *csMockChatEngine) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (e *csMockChatEngine) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (e *csMockChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "", nil
}

type csStreamClient struct {
	responses         []llm.StreamChunk
	idx               int
	capturedSpecs     []thinkstate.ModelSpec
	capturedModels    []string
	capturedPrompts   []string
	capturedBundles   []cognition.ThinkBundle
	capturedToolNames [][]string
}

func (c *csStreamClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedModels = append(c.capturedModels, model.Name)
	c.capturedPrompts = append(c.capturedPrompts, b.Trajectory.Catalyst.Content)
	c.capturedBundles = append(c.capturedBundles, b)
	var names []string
	if registry != nil {
		if _, ok := registry.GetEscalateToArchitect(); ok {
			names = append(names, "escalate_to_architect")
		}
		if _, ok := registry.GetProposeGuidedEpic(); ok {
			names = append(names, "propose_guided_epic")
		}
		if _, ok := registry.GetProposeEpic(); ok {
			names = append(names, "propose_epic")
		}
		if _, ok := registry.GetProposeChange(); ok {
			names = append(names, "propose_change")
		}
	}
	c.capturedToolNames = append(c.capturedToolNames, names)
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.idx < len(c.responses) {
			resp := c.responses[c.idx]
			c.idx++
			yield(resp, nil)
		}
	}
}

type csTestUI struct {
	reviewApproved bool
}

func (ui *csTestUI) OnTextChunk(chunk thinkspace.NodeChunk)                                 {}
func (ui *csTestUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {}
func (ui *csTestUI) ReviewContext(turnContext gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: ui.reviewApproved}
}
func (ui *csTestUI) ChooseNextStep() (flows.FlowStrategy, bool) { return flows.StrategyManual, true }
func (ui *csTestUI) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	var branch string
	if len(options) > 0 {
		branch = options[0].BranchRef
	}
	return gate.CandidateReviewSelection{SelectedBranch: branch, Accepted: len(options) > 0}
}
func (ui *csTestUI) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return true
}
func (ui *csTestUI) GetChunkChannel() chan<- thinkspace.NodeChunk { return nil }

type csTestEmitter struct{}

func (e *csTestEmitter) Emit(channel string, event telemetry.Event) {}

func csScaffoldChat(t *testing.T, workspaceRoot, spaceID, chatID string) {
	t.Helper()
	metaPath := filepath.Join(workspaceRoot, spaceID, "chats", chatID)
	if err := os.MkdirAll(metaPath, 0755); err != nil {
		t.Fatalf("failed to create chat meta dir: %v", err)
	}
	metaJSON := fmt.Sprintf(`{"id":"%s", "name":"%s", "active_branch": "main"}`, chatID, chatID)
	if err := os.WriteFile(filepath.Join(metaPath, "meta.json"), []byte(metaJSON), 0644); err != nil {
		t.Fatalf("failed to write meta.json: %v", err)
	}
}

func TestChatSession_InitializationAndMetaFallback(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-init-test"
	chatID := "chat-123"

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

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)

	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}

	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	registry := config.NewRegistry()

	chatSession, err := session.NewChatSession(
		ctx,
		logger,
		registry,
		svcManager,
		nil,
		nil,
		nil,
		spaceID,
		chatID,
	)
	if err != nil {
		t.Fatalf("Failed to initialize ChatSession: %v", err)
	}

	if chatSession.ChatID != chatID {
		t.Errorf("Expected ChatID %s, got %s", chatID, chatSession.ChatID)
	}
	if chatSession.SpaceID != spaceID {
		t.Errorf("Expected SpaceID %s, got %s", spaceID, chatSession.SpaceID)
	}

	if chatSession.Meta.ActiveThinkState != "golang" {
		t.Errorf("Expected initialized ActiveThinkState to be 'golang', got %s", chatSession.Meta.ActiveThinkState)
	}
	if !chatSession.AllowGuidedEpic() {
		t.Errorf("Expected default AllowGuidedEpic() to be true")
	}
	if chatSession.AllowAgenticEpic() {
		t.Errorf("Expected default AllowAgenticEpic() to be false")
	}

	mu := chatSession.Mu()
	if mu == nil {
		t.Errorf("Expected Mu() to return a valid RWMutex pointer")
	}

	originalGraphID := chatSession.GetActiveAddress().GraphID
	chatSession.EvictSubGraph("main")
	chatSession.EvictSubGraph("system")
	chatSession.EvictSubGraph("flow-ephemeral-123")
	if chatSession.GetActiveAddress().GraphID != originalGraphID {
		t.Errorf("EvictSubGraph must not evict active 'main' GraphID")
	}
}

type csPartialTimeoutClient struct{}

func (csPartialTimeoutClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if model.Name == "gemini-4-neon" {
			yield(llm.StreamChunk{
				ToolCalls: []llm.ToolCall{{
					Name: "escalate_to_architect",
					Args: map[string]any{
						"objective":     "Write Hurrian Hymn No. 6 to docs/hurrians/hurrian-hymn-no-6.md",
						"assigned_tags": []any{"hurrian", "music"},
						"context_brief": "Answer music question and write file",
					},
				}},
			}, nil)
			return
		}
		if !yield(llm.StreamChunk{Text: "Played on a 9-stringed sammûm box lyre in nīd qabli tuning."}, nil) {
			return
		}
		yield(llm.StreamChunk{}, context.DeadlineExceeded)
	}
}

func TestChatSession_PartialStreamTimeoutSavesModelNodeToDiskLedgerAndRecordsSystemAudit(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "epic-nodes"
	chatID := "chat-hurrian-partial"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	_ = os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755)
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, csPartialTimeoutClient{}, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}
	runErr := chatSession.RunTurn(ctx, "What did Hurrian Hymn No. 6 sound like? Write it to a file.", ui, ui, &csTestEmitter{})
	if runErr == nil || !errors.Is(runErr, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v", runErr)
	}

	// 1. Main timeline saved BOTH the prompt AND the partial EventModel with stream_interrupted="true"
	mainAddr := chatSession.GetActiveAddress()
	mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainTimeline) != 2 {
		t.Fatalf("expected 2 nodes [prompt, partial model] on main timeline, got %d (err=%v)", len(mainTimeline), err)
	}
	promptNode := mainTimeline[0]
	partialModelNode := mainTimeline[1]
	if promptNode.Metadata["delivery_status"] != "" {
		t.Errorf("expected prompt not marked unanswered when partial model response was saved, got %+v", promptNode.Metadata)
	}
	if !strings.Contains(partialModelNode.Content, "9-stringed sammûm box lyre") {
		t.Errorf("expected partial prose preserved on model node, got %q", partialModelNode.Content)
	}
	if partialModelNode.Metadata["stream_interrupted"] != "true" || !strings.Contains(partialModelNode.Metadata["stream_error"], "context deadline exceeded") {
		t.Errorf("expected stream_interrupted=true and stream_error on partial model node, got %+v", partialModelNode.Metadata)
	}

	// 2. Physical .jsonl ledger shard on disk contains the persisted partial model response
	mainLogDir := filepath.Join(
		workspaceRoot,
		spaceID,
		"chats",
		chatID,
		"ledger",
		"logs",
		thinkgraph.ResolveLogDirName(thinkgraph.MainSubGraphName),
	)
	entries, dirErr := os.ReadDir(mainLogDir)
	if dirErr != nil || len(entries) == 0 {
		t.Fatalf("expected main ledger shards in %s: %v", mainLogDir, dirErr)
	}
	var combinedShards strings.Builder
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			rawBytes, rErr := os.ReadFile(filepath.Join(mainLogDir, entry.Name()))
			if rErr != nil {
				t.Fatalf("ReadFile(%s) failed: %v", entry.Name(), rErr)
			}
			combinedShards.Write(rawBytes)
		}
	}
	if !strings.Contains(combinedShards.String(), "9-stringed sammûm box lyre") ||
		!strings.Contains(combinedShards.String(), `"stream_interrupted":"true"`) {
		t.Errorf("expected physical ledger shard to contain partial model node + stream_interrupted metadata, got:\n%s", combinedShards.String())
	}

	// 3. System subgraph recorded the explicit partial-interruption error record linked to catalystID
	sysAddr := chatSession.GetSystemAddress()
	sysTimeline, err := graphDB.GetSubGraphTimeline(ctx, sysAddr, sysAddr.GraphID)
	if err != nil || len(sysTimeline) == 0 {
		t.Fatalf("expected system subgraph audit entry for interrupted turn, got %d (err=%v)", len(sysTimeline), err)
	}
	lastSys := sysTimeline[len(sysTimeline)-1]
	if lastSys.Edges["parent_id"] != promptNode.ID.String() ||
		lastSys.Metadata["partial_response"] != "true" ||
		!strings.Contains(lastSys.Content, "Turn interrupted after partial response") {
		t.Errorf("unexpected system subgraph audit node: %+v", lastSys)
	}
}

func TestChatSession_ContextSourcesPersistOnPromptDisableToolsAndSurviveRetryTurn(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-wiki"
	chatID := "chat-wiki-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	_ = os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755)
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &csStreamClient{
		responses: []llm.StreamChunk{
			{Text: "Grounded answer 1"},
			{Text: "Grounded answer on retry"},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}
	wikiURL := "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh"

	err = chatSession.RunTurnWithOptions(ctx, "Compare Enkidu and Humbaba", session.TurnOptions{
		ContextSources: []cognition.ContextSource{{
			Kind:         "wikipedia",
			Title:        "Epic of Gilgamesh",
			URL:          wikiURL,
			RetrievalURL: wikiURL,
			Description:  "Epic poem from ancient Mesopotamia",
		}},
	}, ui, ui, &csTestEmitter{})
	if err != nil {
		t.Fatalf("RunTurnWithOptions(ContextSources) failed: %v", err)
	}

	mainAddr := chatSession.GetActiveAddress()
	timeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(timeline) != 2 {
		t.Fatalf("expected [prompt, model] on timeline, got %d (err=%v)", len(timeline), err)
	}
	promptNode := timeline[0]
	if !strings.Contains(promptNode.Metadata["context_sources"], wikiURL) {
		t.Fatalf("expected context_sources metadata on prompt node, got %+v", promptNode.Metadata)
	}

	if len(client.capturedBundles) != 1 || len(client.capturedBundles[0].ContextSources) != 1 || client.capturedBundles[0].ContextSources[0].URL != wikiURL {
		t.Fatalf("expected hydrated ContextSources on bundle, got %+v", client.capturedBundles)
	}
	if len(client.capturedToolNames[0]) != 0 {
		t.Errorf("expected custom FunctionDeclarations suppressed on !w grounded turn, got %v", client.capturedToolNames[0])
	}

	if err := chatSession.RetryTurn(ctx, promptNode.ID, session.TurnOptions{}, ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RetryTurn failed: %v", err)
	}
	if len(client.capturedBundles) != 2 || len(client.capturedBundles[1].ContextSources) != 1 || client.capturedBundles[1].ContextSources[0].Title != "Epic of Gilgamesh" {
		t.Errorf("expected RetryTurn to preserve ContextSources from persisted prompt metadata, got %+v", client.capturedBundles[1].ContextSources)
	}
}

func TestChatSession_ResolvesDefaultYAMLPipelineFlowPerThinkState(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-pipeline-flow"
	chatID := "chat-pipeline-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err = registry.LoadFS(fstest.MapFS{
		"workflow.yaml": &fstest.MapFile{
			Data: []byte(`
plan_then_research:
  type: "flow"
  driver: "pipeline"
  name: "Plan Then Research"
  steps:
    - id: "draft_plan"
      kind: "llm"
      role: "worker"
      subgraph: "flow"
      prompt: "Outline research questions for: {{ .Prompt }}"
    - id: "research_step"
      kind: "flow"
      flow: "research"

research:
  type: "flow"
  name: "Deep Research"
  research_prompt: "Investigate thoroughly:"

concept:
  type: "thinkstate"
  name: "concept"
  default_flow: "plan_then_research"
  roles:
    manager:
      model: "test-manager"
      tools:
        propose_change:
          description: "Delegate research"
    worker:
      model: "test-worker"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "concept" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	client := &csStreamClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					Name: "propose_change",
					Args: map[string]any{
						"intention":      "Research distributed consensus",
						"assigned_tags":  []any{"consensus"},
						"context_digest": "Distributed systems",
						"agent_count":    1,
						"agent_instructions": []any{
							map[string]any{"approach": "raft", "instruction": "Raft consensus invariants"},
						},
					},
				}},
			},
			{Text: "Plan: focus on leader election and log replication."},
			{Text: "Research notes on Raft leader election."},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Explore Raft", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	if len(client.capturedPrompts) != 3 {
		t.Fatalf("expected 3 LLM calls across Manager + PipelineFlow + nested ResearchFlow, got %d", len(client.capturedPrompts))
	}
	if client.capturedPrompts[1] != "Outline research questions for: Explore Raft" {
		t.Errorf("expected PipelineFlow step 1 prompt to be rendered, got %q", client.capturedPrompts[1])
	}
	if client.capturedPrompts[2] != "Investigate thoroughly:\nTopic: [Approach: raft]\nRaft consensus invariants" {
		t.Errorf("expected nested ResearchFlow prompt injection, got %q", client.capturedPrompts[2])
	}
}

func TestChatSession_AllowAgenticEpicSettingAndSlashOverrides(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-epic-gate"
	chatID := "chat-epic-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err = registry.LoadFS(fstest.MapFS{
		"golang.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  name: "golang"
  roles:
    manager:
      model: "test-manager"
      tools:
        propose_change:
          description: "Propose change"
        propose_guided_epic:
          description: "Propose guided epic"
        propose_epic:
          description: "Propose autonomous epic"
    worker:
      model: "test-worker"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	var epicReceivedPrompt string
	registry.RegisterFlow("epic", &csRecordingFlow{
		name: "EpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			epicReceivedPrompt = state.Prompt
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Epic finished"}
		},
	})

	var guidedReceivedPrompt string
	registry.RegisterFlow("guided_epic", &csRecordingFlow{
		name: "GuidedEpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			guidedReceivedPrompt = state.Prompt
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Guided epic finished"}
		},
	})

	client := &csStreamClient{
		responses: []llm.StreamChunk{{Text: "Normal response"}},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Hello", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if len(client.capturedToolNames) != 1 {
		t.Fatalf("expected 1 manager LLM call, got %d", len(client.capturedToolNames))
	}
	if !slices.Contains(client.capturedToolNames[0], "propose_guided_epic") {
		t.Errorf("expected propose_guided_epic to be enabled by default, got %v", client.capturedToolNames[0])
	}
	if slices.Contains(client.capturedToolNames[0], "propose_epic") {
		t.Errorf("expected autonomous propose_epic to be withheld by default when AllowAgenticEpic is false")
	}

	if err := chatSession.RunTurn(ctx, "/epic Build multi-wave orchestrator", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic) failed: %v", err)
	}
	if epicReceivedPrompt != "Build multi-wave orchestrator" {
		t.Errorf("expected /epic command to invoke EpicFlow with stripped goal, got %q", epicReceivedPrompt)
	}

	if err := chatSession.RunTurn(ctx, "/guided Audit session tests", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(/guided) failed: %v", err)
	}
	if guidedReceivedPrompt != "Audit session tests" {
		t.Errorf("expected /guided command to invoke GuidedEpicFlow with stripped goal, got %q", guidedReceivedPrompt)
	}
}

func TestChatSession_ChatToArchitectEscalationAndShortcutTurnOptions(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-role-split"
	chatID := "chat-role-split-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err = registry.LoadFS(fstest.MapFS{
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 3
  type: "core"
  name: "Model Intentions"
  intentions:
    simple_chat:
      family: "gemini"
      name: "neon-chat-model"
      thinking: "low"
    architect:
      family: "gemini"
      name: "carbon-architect-model"
      thinking: "high"
    code_generation:
      family: "gemini"
      name: "hydrogen-worker-model"
      thinking: "medium"
`),
		},
		"golang.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  name: "golang"
  roles:
    chat:
      intention: "simple_chat"
      system_prompt: "You are the chat advisor."
      tools:
        escalate_to_architect:
          description: "Escalate when ready"
    manager:
      intention: "architect"
      system_prompt: "You are the Lead Architect."
      tools:
        propose_guided_epic:
          description: "Launch guided epic"
    worker:
      intention: "code_generation"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	var launchedGuidedGoal string
	registry.RegisterFlow("guided_epic", &csRecordingFlow{
		name: "GuidedEpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			if len(state.InitialTasks) > 0 {
				launchedGuidedGoal = state.InitialTasks[0].Instruction
			}
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Guided Epic completed"}
		},
	})

	client := &csStreamClient{
		responses: []llm.StreamChunk{
			{Text: "Let's clarify the module boundaries first."},
			{
				ToolCalls: []llm.ToolCall{{
					Name: "escalate_to_architect",
					Args: map[string]any{
						"objective":        "Refactor turn step helpers",
						"assigned_tags":    []any{"turn"},
						"context_brief":    "Split pure models from helpers",
						"recommended_flow": "guided_epic",
					},
				}},
			},
			{
				ToolCalls: []llm.ToolCall{{
					Name: "propose_guided_epic",
					Args: map[string]any{
						"goal":          "Phased turn refactor",
						"assigned_tags": []any{"turn"},
						"invariants":    "Keep all existing tests passing",
					},
				}},
			},
			{Text: "Codebase audit complete."},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}
	ui := &csTestUI{reviewApproved: true}

	if err := chatSession.RunTurn(ctx, "How should we structure turn models?", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "neon-chat-model" || client.capturedSpecs[0].Thinking != "low" {
		t.Fatalf("expected Turn 1 to use neon-chat-model (low), got %+v", client.capturedSpecs)
	}

	if err := chatSession.RunTurn(ctx, "Great, draft the refactor plan now.", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if len(client.capturedSpecs) != 3 ||
		client.capturedSpecs[1].Name != "neon-chat-model" ||
		client.capturedSpecs[1].Thinking != "low" ||
		client.capturedSpecs[2].Name != "carbon-architect-model" ||
		client.capturedSpecs[2].Thinking != "high" {
		t.Fatalf("expected Turn 2 to hop neon-chat-model (low) -> carbon-architect-model (high), got %+v", client.capturedSpecs)
	}
	if launchedGuidedGoal != "Phased turn refactor" {
		t.Errorf("expected GuidedEpicFlow to receive goal 'Phased turn refactor', got %q", launchedGuidedGoal)
	}

	err = chatSession.RunTurnWithOptions(ctx, "Review architecture.", session.TurnOptions{
		RoleOverride:      "manager",
		AdditionalContext: "Focus specifically on internal/session/turn.",
	}, ui, ui, &csTestEmitter{})
	if err != nil {
		t.Fatalf("Turn 3 failed: %v", err)
	}
	if len(client.capturedSpecs) != 4 || client.capturedSpecs[3].Name != "carbon-architect-model" || client.capturedSpecs[3].Thinking != "high" {
		t.Fatalf("expected Turn 3 RoleOverride='manager' to use carbon-architect-model (high), got %+v", client.capturedSpecs)
	}
	if !strings.Contains(client.capturedPrompts[3], "Additional Context:\nFocus specifically on internal/session/turn.") {
		t.Errorf("expected Turn 3 catalyst to include AdditionalContext, got %q", client.capturedPrompts[3])
	}
}

func TestChatSession_PropagatesChallengePolicyOnlyForChallengerThinkStates(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-challenge-policy"
	chatID := "chat-challenge-policy-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err = registry.LoadFS(fstest.MapFS{
		"states.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  challenge:
    enabled: true
    default_trigger: "on_demand"
    default_retention: "keep_on_fix"
  roles:
    manager:
      model: "test-manager"
    worker:
      model: "test-worker"

concept:
  type: "thinkstate"
  driver: "concept"
  name: "concept"
  roles:
    manager:
      model: "test-manager"
    worker:
      model: "test-worker"

audit_pipe:
  type: "flow"
  driver: "pipeline"
  name: "Audit Pipeline"
  steps:
    - id: "chal"
      kind: "challenge"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	var capturedAuto bool
	var capturedRetention string
	registry.RegisterFlow("epic", &csRecordingFlow{
		name: "EpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			capturedAuto = state.AutoChallengeBeforeReview
			capturedRetention = state.ChallengeRetention
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Done"}
		},
	})

	if err := svcManager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ChallengeTrigger = "auto_before_review"
		s.ChallengeRetention = "ephemeral"
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}
	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, &csStreamClient{}, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}

	if err := chatSession.RunTurn(ctx, "/epic Harden parser", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic in golang) failed: %v", err)
	}
	if !capturedAuto || capturedRetention != "ephemeral" {
		t.Errorf("expected golang turn to propagate auto=true retention='ephemeral', got auto=%v retention=%q", capturedAuto, capturedRetention)
	}

	if err := chatSession.RunTurnWithOptions(ctx, "Audit", session.TurnOptions{FlowOverride: "audit_pipe"}, ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("expected ActionChallenge pipeline step to execute cleanly via TurnRunnerFactory, got: %v", err)
	}

	chatSession.Mu().Lock()
	chatSession.Meta.ActiveThinkState = "concept"
	chatSession.Mu().Unlock()

	if err := chatSession.RunTurn(ctx, "/epic Draft spec suite", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic in concept) failed: %v", err)
	}
	if capturedAuto || capturedRetention != "" {
		t.Errorf("expected concept ThinkState neutrality to keep auto=false retention='', got auto=%v retention=%q", capturedAuto, capturedRetention)
	}
}

type csFlakyClient struct {
	failFirst bool
	reply     string
}

func (c *csFlakyClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.failFirst {
			c.failFirst = false
			yield(llm.StreamChunk{}, errors.New("Error 503: high demand"))
			return
		}
		yield(llm.StreamChunk{Text: c.reply}, nil)
	}
}

func TestChatSession_PreChunkFailureRecordsSystemAuditMarksPromptFailedAndRetryTurnRecoversInPlace(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "space-retry"
	chatID := "chat-retry-1"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &csMockChatEngine{} }, graphDB)
	_ = os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755)
	csScaffoldChat(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	flaky := &csFlakyClient{failFirst: true, reply: "Song of Release output"}
	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, flaky, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &csTestUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Output Song of Release tales", ui, ui, &csTestEmitter{}); err == nil {
		t.Fatalf("expected first RunTurn to fail with 503")
	}

	mainAddr := chatSession.GetActiveAddress()
	mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainTimeline) != 1 {
		t.Fatalf("expected 1 unanswered prompt on main timeline, got %d (err=%v)", len(mainTimeline), err)
	}
	promptID := mainTimeline[0].ID
	if mainTimeline[0].Metadata["delivery_status"] != "failed" || !strings.Contains(mainTimeline[0].Metadata["delivery_error"], "503") {
		t.Errorf("expected delivery_status=failed with 503 error on prompt, got %+v", mainTimeline[0].Metadata)
	}

	sysAddr := chatSession.GetSystemAddress()
	sysTimeline, err := graphDB.GetSubGraphTimeline(ctx, sysAddr, sysAddr.GraphID)
	if err != nil || len(sysTimeline) == 0 || sysTimeline[len(sysTimeline)-1].Edges["parent_id"] != promptID.String() {
		t.Errorf("expected system subgraph failure audit linked to prompt %s, got %+v (err=%v)", promptID, sysTimeline, err)
	}

	if err := chatSession.RetryTurn(ctx, promptID, session.TurnOptions{}, ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RetryTurn failed: %v", err)
	}

	afterRetry, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(afterRetry) != 2 {
		t.Fatalf("expected 2 nodes [prompt, model] after RetryTurn without duplicate prompt, got %d", len(afterRetry))
	}
	if afterRetry[0].ID != promptID || afterRetry[0].Metadata["delivery_status"] != "" {
		t.Errorf("expected failed badge to clear on retried prompt, got %+v", afterRetry[0].Metadata)
	}
	if afterRetry[1].Type != thinkgraph.EventModel || afterRetry[1].Content != "Song of Release output" {
		t.Errorf("unexpected model response after RetryTurn: %+v", afterRetry[1])
	}
}

type csRecordingFlow struct {
	name   string
	onNext func(state flows.FlowState) flows.FlowDirective
}

func (f *csRecordingFlow) Name() string  { return f.name }
func (f *csRecordingFlow) MaxSteps() int { return 5 }
func (f *csRecordingFlow) Next(state flows.FlowState) flows.FlowDirective {
	return f.onNext(state)
}
