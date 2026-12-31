package session_test

import (
	"context"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/router"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestChatSession_InitializationAndMetaFallback(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-init-test"
	chatID := "chat-123"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	chatSession, err := session.NewChatSession(
		ctx,
		logger,
		config.NewRegistry(),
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

	if chatSession.ChatID != chatID || chatSession.SpaceID != spaceID {
		t.Errorf("Unexpected coordinates: space=%s chat=%s", chatSession.SpaceID, chatSession.ChatID)
	}
	if chatSession.Meta.ActiveThinkState != "golang" {
		t.Errorf("Expected initialized ActiveThinkState to be 'golang', got %s", chatSession.Meta.ActiveThinkState)
	}
	if !chatSession.AllowGuidedEpic() || chatSession.AllowAgenticEpic() {
		t.Errorf("Unexpected default epic flags: guided=%v agentic=%v", chatSession.AllowGuidedEpic(), chatSession.AllowAgenticEpic())
	}
	if chatSession.Mu() == nil {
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

type partialTimeoutClient struct{}

func (partialTimeoutClient) GenerateContentStream(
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
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "epic-nodes"
	chatID := "chat-hurrian-partial"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, partialTimeoutClient{}, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &testUI{reviewApproved: true}
	runErr := chatSession.RunTurn(ctx, "What did Hurrian Hymn No. 6 sound like? Write it to a file.", ui, ui, testEmitter{})
	if runErr == nil || !errors.Is(runErr, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v", runErr)
	}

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
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-wiki"
	chatID := "chat-wiki-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &streamClient{
		responses: []llm.StreamChunk{
			{Text: "Grounded answer 1"},
			{Text: "Grounded answer on retry"},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &testUI{reviewApproved: true}
	wikiURL := "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh"

	err = chatSession.RunTurnWithOptions(ctx, "Compare Enkidu and Humbaba", session.TurnOptions{
		ContextSources: []cognition.ContextSource{{
			Kind:         "wikipedia",
			Title:        "Epic of Gilgamesh",
			URL:          wikiURL,
			RetrievalURL: wikiURL,
			Description:  "Epic poem from ancient Mesopotamia",
		}},
	}, ui, ui, testEmitter{})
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

	if err := chatSession.RetryTurn(ctx, promptNode.ID, session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RetryTurn failed: %v", err)
	}
	if len(client.capturedBundles) != 2 || len(client.capturedBundles[1].ContextSources) != 1 || client.capturedBundles[1].ContextSources[0].Title != "Epic of Gilgamesh" {
		t.Errorf("expected RetryTurn to preserve ContextSources from persisted prompt metadata, got %+v", client.capturedBundles[1].ContextSources)
	}
}

func TestChatSession_ResolvesDefaultYAMLPipelineFlowPerThinkState(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-pipeline-flow"
	chatID := "chat-pipeline-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err := registry.LoadFS(fstest.MapFS{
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

	conceptCfg, _ := registry.GetConfig("concept")
	registry.RegisterThinkState("concept", &noopThinkState{cfg: conceptCfg})
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "concept" })

	client := &streamClient{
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

	ui := &testUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Explore Raft", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	if len(client.capturedPrompts) != 3 {
		t.Fatalf("expected 3 LLM calls across Manager + PipelineFlow + nested ResearchFlow, got %d", len(client.capturedPrompts))
	}
	if client.capturedPrompts[1] != "Outline research questions for: Explore Raft" {
		t.Errorf("expected PipelineFlow step 1 prompt to be rendered, got %q", client.capturedPrompts[1])
	}
	if client.capturedPrompts[2] != "Investigate thoroughly:\nTopic: Raft consensus invariants" {
		t.Errorf("expected nested ResearchFlow prompt injection, got %q", client.capturedPrompts[2])
	}
}

func TestChatSession_AllowAgenticEpicSettingAndSlashOverrides(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-epic-gate"
	chatID := "chat-epic-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err := registry.LoadFS(fstest.MapFS{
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
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	var epicReceivedPrompt string
	registry.RegisterFlow("epic", &recordingFlow{
		name: "EpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			epicReceivedPrompt = state.Prompt
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Epic finished"}
		},
	})

	var guidedReceivedPrompt string
	registry.RegisterFlow("guided_epic", &recordingFlow{
		name: "GuidedEpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			guidedReceivedPrompt = state.Prompt
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Guided epic finished"}
		},
	})

	client := &streamClient{responses: []llm.StreamChunk{{Text: "Normal response"}}}
	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &testUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Hello", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if len(client.capturedToolNames) != 1 {
		t.Fatalf("expected 1 manager LLM call, got %d", len(client.capturedToolNames))
	}
	if !slices.Contains(client.capturedToolNames[0], "propose_guided_epic") {
		t.Errorf("expected propose_guided_epic enabled by default, got %v", client.capturedToolNames[0])
	}
	if slices.Contains(client.capturedToolNames[0], "propose_epic") {
		t.Errorf("expected autonomous propose_epic withheld when AllowAgenticEpic is false")
	}

	if err := chatSession.RunTurn(ctx, "/epic Build multi-wave orchestrator", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic) failed: %v", err)
	}
	if epicReceivedPrompt != "Build multi-wave orchestrator" {
		t.Errorf("expected /epic command to invoke EpicFlow with stripped goal, got %q", epicReceivedPrompt)
	}

	if err := chatSession.RunTurn(ctx, "/guided Audit session tests", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/guided) failed: %v", err)
	}
	if guidedReceivedPrompt != "Audit session tests" {
		t.Errorf("expected /guided command to invoke GuidedEpicFlow with stripped goal, got %q", guidedReceivedPrompt)
	}
}

func TestChatSession_ChatToArchitectEscalationAndShortcutTurnOptions(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-role-split"
	chatID := "chat-role-split-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err := registry.LoadFS(fstest.MapFS{
		"gemini.yaml": &fstest.MapFile{
			Data: []byte(`
gemini:
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
    medium: "MEDIUM"
    high: "HIGH"
  models:
    helium:
      wire_name: "helium-worker-model"
    neon:
      wire_name: "neon-chat-model"
    carbon:
      wire_name: "carbon-architect-model"
`),
		},
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 9
  type: "core"
  name: "Models & Cognitive Intentions"
  model_tiers:
    fast: "gemini/helium"
    chat: "gemini/neon"
    deep: "gemini/carbon"
  intentions:
    simple_chat:
      model: "chat"
      thinking: "low"
    architect:
      model: "deep"
      thinking: "high"
    code_generation:
      model: "fast"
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
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	var launchedGuidedGoal string
	registry.RegisterFlow("guided_epic", &recordingFlow{
		name: "GuidedEpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			if len(state.InitialTasks) > 0 {
				launchedGuidedGoal = state.InitialTasks[0].Instruction
			}
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Guided Epic completed"}
		},
	})

	client := &streamClient{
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
	ui := &testUI{reviewApproved: true}

	if err := chatSession.RunTurn(ctx, "How should we structure turn models?", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "neon-chat-model" || client.capturedSpecs[0].Thinking != "low" {
		t.Fatalf("expected Turn 1 to use neon-chat-model (low), got %+v", client.capturedSpecs)
	}

	if err := chatSession.RunTurn(ctx, "Great, draft the refactor plan now.", ui, ui, testEmitter{}); err != nil {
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
	}, ui, ui, testEmitter{})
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
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-challenge-policy"
	chatID := "chat-challenge-policy-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry := config.NewRegistry()
	err := registry.LoadFS(fstest.MapFS{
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
	registry.RegisterFlow("epic", &recordingFlow{
		name: "EpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			capturedAuto = state.AutoChallengeBeforeReview
			capturedRetention = state.ChallengeRetention
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Done"}
		},
	})

	_ = svcManager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ChallengeTrigger = "auto_before_review"
		s.ChallengeRetention = "ephemeral"
	})
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, &streamClient{}, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &testUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "/epic Harden parser", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic in golang) failed: %v", err)
	}
	if !capturedAuto || capturedRetention != "ephemeral" {
		t.Errorf("expected golang turn to propagate auto=true retention='ephemeral', got auto=%v retention=%q", capturedAuto, capturedRetention)
	}

	if err := chatSession.RunTurnWithOptions(ctx, "Audit", session.TurnOptions{FlowOverride: "audit_pipe"}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("expected ActionChallenge pipeline step to execute cleanly via TurnRunnerFactory, got: %v", err)
	}

	chatSession.Mu().Lock()
	chatSession.Meta.ActiveThinkState = "concept"
	chatSession.Mu().Unlock()

	if err := chatSession.RunTurn(ctx, "/epic Draft spec suite", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic in concept) failed: %v", err)
	}
	if capturedAuto || capturedRetention != "" {
		t.Errorf("expected concept ThinkState neutrality to keep auto=false retention='', got auto=%v retention=%q", capturedAuto, capturedRetention)
	}
}

type flakyClient struct {
	shouldFail bool
	reply      string
}

func (c *flakyClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.shouldFail {
			yield(llm.StreamChunk{}, errors.New("Error 503: high demand"))
			return
		}
		yield(llm.StreamChunk{Text: c.reply}, nil)
	}
}

func TestChatSession_PreChunkFailureRecordsSystemAuditMarksPromptFailedAndRetryTurnRecoversInPlace(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-retry"
	chatID := "chat-retry-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	flaky := &flakyClient{shouldFail: true, reply: "Song of Release output"}
	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, flaky, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &testUI{reviewApproved: true}
	if err := chatSession.RunTurn(ctx, "Output Song of Release tales", ui, ui, testEmitter{}); err == nil {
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

	flaky.shouldFail = false
	if err := chatSession.RetryTurn(ctx, promptID, session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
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

type flowTurnAndDigestClient struct{}

func (flowTurnAndDigestClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	reg *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
			yield(llm.StreamChunk{
				Text: `{"thought":"Main","digests":[{"topic_name":"Post-Flow Main Digest","tags":["epic"],"summary":"POST_FLOW_MAIN_SUMMARY"}]}`,
			}, nil)
			return
		}
		if reg != nil {
			if _, ok := reg.GetProposeGuidedEpic(); ok {
				yield(llm.StreamChunk{
					ToolCalls: []llm.ToolCall{{
						Name: "propose_guided_epic",
						Args: map[string]any{"goal": "Write Ur III tablet", "assigned_tags": []any{"epic"}},
					}},
				}, nil)
				return
			}
		}
		yield(llm.StreamChunk{Text: "Done"}, nil)
	}
}

func TestChatSession_PostTurnDigestionFiresAfterDelegatedFlowsAndNotifiesManagerObserver(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "concept-space"
	chatID := "chat-post-flow-digest"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "concept" })

	reg := config.NewRegistry()
	err := reg.LoadFS(fstest.MapFS{
		"concept.yaml": &fstest.MapFile{
			Data: []byte(`
concept:
  type: "thinkstate"
  driver: "concept"
  name: "concept"
  memory:
    trigger_threshold: 4
    max_volatile: 8
    active_buffer: 2
  roles:
    manager:
      model: "gemini-4-carbon"
      tools:
        propose_guided_epic:
          description: "Guided epic"
    memory_distiller:
      model: "gemini-4-neon"
      thinking: "low"
    worker:
      model: "gemini-4-helium"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	svc := svcMgr.GetService(spaceID)
	reg.RegisterFlow("guided_epic", &recordingFlow{
		name: "GuidedEpicFlow",
		onNext: func(_ flows.FlowState) flows.FlowDirective {
			mainAddr := &thinkgraph.ChatAddress{
				ProjectID: spaceID,
				ChatID:    chatID,
				SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName},
			}
			_ = svc.AppendModelResponse(ctx, mainAddr, uuid.NewV7(), "Completed Ur III document.", nil, uuid.Nil())
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Finished"}
		},
	})

	dm := session.NewDigestManager(logger, flowTurnAndDigestClient{}, session.DigestConfig{
		BackgroundPrompt: "Events:\n{{.TargetWindow}}",
	})
	mgr := session.NewManager(logger, reg, svcMgr, flowTurnAndDigestClient{}, nil, dm)

	var observed []thinkgraph.DigestMeta
	mgr.SetDigestObserver(func(_ *thinkgraph.ChatAddress, digests []thinkgraph.DigestMeta) {
		observed = append(observed, digests...)
	})

	sess, err := mgr.GetSession(ctx, spaceID, chatID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	sess.SetDigestionRunner(func(fn func()) { fn() })

	ui := &testUI{reviewApproved: true}
	if err := mgr.RunTurn(ctx, spaceID, chatID, "Draft Ur III Part 1", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if err := mgr.RunTurn(ctx, spaceID, chatID, "Draft Ur III Part 2", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}

	if len(observed) != 1 || observed[0].Title != "Post-Flow Main Digest" || observed[0].Kind != thinkgraph.DigestKindMain {
		t.Fatalf("expected post-flow main digestion to create & observe 1 main digest, got %+v", observed)
	}
	if sess.DigestionHorizon(ctx) == uuid.Nil() {
		t.Errorf("expected ChatSession.DigestionHorizon(ctx) to advance after delegated flow turns")
	}
}
func TestChatSession_TurnOptionsContextStrategyAndModelThinkingOverrides(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-overrides"
	chatID := "chat-overrides-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	wbDir := svcManager.GetService(spaceID).WorkbenchDirectory(spaceID)
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module demo\n\ngo 1.27\n"), 0644)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "main.go"), []byte("package main\n\nfunc Exported() {}\n"), 0644)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &streamClient{
		responses: []llm.StreamChunk{
			{Text: "Lean answer"},
			{Text: "Deep override answer"},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}
	ui := &testUI{reviewApproved: true}

	// 1. Short strategy override on Manager omits Mapbook entirely
	err = chatSession.RunTurnWithOptions(ctx, "Quick check", session.TurnOptions{
		RoleOverride:    "manager",
		ContextStrategy: "short",
	}, ui, ui, testEmitter{})
	if err != nil {
		t.Fatalf("Turn 1 (short manager) failed: %v", err)
	}
	if len(client.capturedBundles) != 1 || client.capturedBundles[0].ContextStrategy != "short" || len(client.capturedBundles[0].Mapbook.Maps) != 0 {
		t.Fatalf("expected short strategy with omitted Mapbook on Turn 1, got %+v", client.capturedBundles[0])
	}
	if client.capturedSpecs[0].Name != "gemini-4-carbon" {
		t.Errorf("expected manager model gemini-4-carbon on Turn 1, got %+v", client.capturedSpecs[0])
	}

	// 2. Chat role with ModelOverride="gemini-4-carbon", ThinkingOverride="max", ContextStrategy="long"
	err = chatSession.RunTurnWithOptions(ctx, "Deep chat question", session.TurnOptions{
		RoleOverride:     "chat",
		ContextStrategy:  "long",
		ModelOverride:    "gemini-4-carbon",
		ThinkingOverride: "max",
	}, ui, ui, testEmitter{})
	if err != nil {
		t.Fatalf("Turn 2 (overridden chat) failed: %v", err)
	}
	if len(client.capturedSpecs) != 2 || client.capturedSpecs[1].Name != "gemini-4-carbon" || client.capturedSpecs[1].Thinking != "max" {
		t.Errorf("expected ModelOverride gemini-4-carbon (max) on Turn 2, got %+v", client.capturedSpecs)
	}
	if client.capturedBundles[1].ContextStrategy != "long" || !strings.Contains(client.capturedBundles[1].Mapbook.Maps["Structural"], "func Exported()") {
		t.Errorf("expected long strategy with full AST Mapbook on Turn 2, got strategy=%q mapbook=%+v",
			client.capturedBundles[1].ContextStrategy, client.capturedBundles[1].Mapbook.Maps)
	}
}

func TestChatSession_DeterministicTurnRouterWarmCacheHysteresisAndModelAliasOverride(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "space-router"
	chatID := "chat-router-1"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	wbDir := svcManager.GetService(spaceID).WorkbenchDirectory(spaceID)
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module demo\n\ngo 1.27\n"), 0644)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "server.go"), []byte("package main\n\nfunc Serve() {}\n"), 0644)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &streamClient{
		responses: []llm.StreamChunk{
			{Text: "sync.Once runs an initialization function at most once."},
			{Text: "src/server.go defines Serve()."},
			{Text: "Nil slices have len 0 and cap 0."},
			{Text: "Answered via 'fast' available_models alias override."},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}
	chatSession.SetTurnRouter(router.NewDeterministicRouter())
	ui := &testUI{reviewApproved: true}

	// Turn 1 (Cold cache + standalone concise question) -> quick_exchange ("short", omitted Mapbook, prefix-safe preamble)
	if err := chatSession.RunTurn(ctx, "What does sync.Once guarantee?", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if client.capturedBundles[0].ContextStrategy != "short" || len(client.capturedBundles[0].Mapbook.Maps) != 0 {
		t.Fatalf("expected Turn 1 routed to quick_exchange ('short' without Mapbook), got %+v", client.capturedBundles[0])
	}
	if !strings.HasPrefix(client.capturedBundles[0].Rules.Persona, thinkstate.DefaultShortStrategyPreamble) {
		t.Errorf("expected Turn 1 Persona to start with prefix-safe short preamble")
	}

	// Turn 2 (References workspace path src/server.go) -> simple_chat ("medium", compact Mapbook)
	if err := chatSession.RunTurn(ctx, "What is inside src/server.go?", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if client.capturedBundles[1].ContextStrategy != "medium" || len(client.capturedBundles[1].Mapbook.Maps) == 0 {
		t.Fatalf("expected Turn 2 routed to simple_chat ('medium' with compact Mapbook), got %+v", client.capturedBundles[1])
	}

	// Turn 3 (Brief follow-up while Turn 2's 'medium' prefix is warm) -> stays on simple_chat with CacheAffinityHit=true
	if err := chatSession.RunTurn(ctx, "What about nil slices there?", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 3 failed: %v", err)
	}
	if client.capturedBundles[2].ContextStrategy != "medium" {
		t.Fatalf("expected Turn 3 warm-cache hysteresis to hold 'medium' strategy, got %q", client.capturedBundles[2].ContextStrategy)
	}

	// Turn 4 (Manual Send Options ModelOverride using available_models alias "fast") -> resolves to gemini-4-helium & router_mode="manual"
	if err := chatSession.RunTurnWithOptions(ctx, "Quick check with fast alias", session.TurnOptions{
		ModelOverride: "fast",
	}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Turn 4 failed: %v", err)
	}
	if client.capturedSpecs[3].Name != "gemini-4-helium" {
		t.Errorf("expected ModelOverride 'fast' alias to resolve to gemini-4-helium, got %+v", client.capturedSpecs[3])
	}

	// Verify persisted ContextRecipes carry intention, router_mode, routing_reason, and cache_affinity_hit
	mainAddr := chatSession.GetActiveAddress()
	timeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(timeline) != 8 {
		t.Fatalf("expected 8 nodes across 4 turns, got %d (err=%v)", len(timeline), err)
	}
	store := svcManager.GetService(spaceID).RecipeStore(mainAddr)

	rec1, err := store.LoadRecipe(timeline[1].Metadata["context_recipe_id"])
	if err != nil {
		t.Fatalf("LoadRecipe(turn 1) failed: %v", err)
	}
	if rec1.Intention != router.IntentionQuickExchange || rec1.RouterMode != router.ModeDeterministic || rec1.RoutingReason == "" {
		t.Errorf("unexpected Turn 1 recipe routing provenance: %+v", rec1)
	}

	rec3, err := store.LoadRecipe(timeline[5].Metadata["context_recipe_id"])
	if err != nil {
		t.Fatalf("LoadRecipe(turn 3) failed: %v", err)
	}
	if rec3.Intention != router.IntentionSimpleChat || !rec3.CacheAffinityHit {
		t.Errorf("expected Turn 3 recipe to record simple_chat + CacheAffinityHit=true, got %+v", rec3)
	}

	rec4, err := store.LoadRecipe(timeline[7].Metadata["context_recipe_id"])
	if err != nil {
		t.Fatalf("LoadRecipe(turn 4) failed: %v", err)
	}
	if rec4.RouterMode != router.ModeManual {
		t.Errorf("expected Turn 4 manual override to stamp RouterMode='manual', got %q", rec4.RouterMode)
	}
}

func TestChatSession_ActivateRehydratesColdDiskLedgerAndGetGraphDataSkipsMapbook(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-session-activate"

	// 1. Write 1 turn to disk ledger via a first session
	db1 := newInMemoryBadger(t)
	mgr1 := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, db1)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = mgr1.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	client := &streamClient{responses: []llm.StreamChunk{{Text: "Persisted reply"}}}
	sess1, err := session.NewChatSession(ctx, logger, reg, mgr1, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession(1) failed: %v", err)
	}
	ui := &testUI{reviewApproved: true}
	if err := sess1.RunTurn(ctx, "Persisted question", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	// 2. Cold boot a second ChatSession on a brand-new empty BadgerDB:
	// NewChatSession must NOT silently swallow cold hydration before Activate runs!
	db2 := newInMemoryBadger(t)
	mgr2 := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, db2)
	sess2, err := session.NewChatSession(ctx, logger, reg, mgr2, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession(2) failed: %v", err)
	}

	coldEmitter := &seMockEmitter{}
	snap, err := sess2.Activate(ctx, session.ActivationOptions{PageLimit: 20, DigestLimit: 10}, coldEmitter)
	if err != nil {
		t.Fatalf("sess2.Activate(cold) failed: %v", err)
	}
	if !snap.HydratedFromDisk || len(snap.RecentEvents) != 2 {
		t.Fatalf("expected HydratedFromDisk=true with 2 events, got hydrated=%v events=%d", snap.HydratedFromDisk, len(snap.RecentEvents))
	}
	if len(coldEmitter.events) != 1 || coldEmitter.events[0].Type != "session_hydrating" {
		t.Errorf("expected 'session_hydrating' telemetry on cold ChatSession.Activate, got %+v", coldEmitter.events)
	}

	// 3. Subsequent Activate + GetGraphData on warm BadgerDB emit 0 telemetry and return hydrated nodes
	warmEmitter := &seMockEmitter{}
	warmSnap, err := sess2.Activate(ctx, session.ActivationOptions{PageLimit: 20, DigestLimit: 10}, warmEmitter)
	if err != nil {
		t.Fatalf("sess2.Activate(warm) failed: %v", err)
	}
	if warmSnap.HydratedFromDisk || len(warmEmitter.events) != 0 {
		t.Errorf("expected warm Activate to skip disk hydration and telemetry, got hydrated=%v events=%+v",
			warmSnap.HydratedFromDisk, warmEmitter.events)
	}

	gd, err := sess2.GetGraphData(ctx)
	if err != nil || len(gd.Timeline) != 2 {
		t.Errorf("expected GetGraphData to return 2 post-horizon nodes via ProjectGraphData, got %+v (err=%v)", gd, err)
	}
}
type scaffoldTrackingPluginSpace struct {
	cfg    thinkstate.Config
	onInit func()
}

func (s *scaffoldTrackingPluginSpace) Config() thinkstate.Config     { return s.cfg }
func (s *scaffoldTrackingPluginSpace) Verifier() thinkstate.Verifier { return s }
func (s *scaffoldTrackingPluginSpace) Verify(context.Context, workbench.CommandRunner) error {
	return nil
}
func (s *scaffoldTrackingPluginSpace) Mapbook() thinkstate.Mapbook { return s }
func (s *scaffoldTrackingPluginSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *scaffoldTrackingPluginSpace) Patcher() workbench.Patcher { return &noopPatcher{} }
func (s *scaffoldTrackingPluginSpace) Initialize(_ context.Context, ws workbench.WorkspaceFS) error {
	if s.onInit != nil {
		s.onInit()
	}
	return ws.WriteFile(context.Background(), "tsconfig.json", []byte("{}\n"))
}
func (s *scaffoldTrackingPluginSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type noopPatcher struct{}

func (*noopPatcher) SystemInstructions() string { return "json patches" }
func (*noopPatcher) Apply(_ context.Context, fs workbench.FileWorkspace, _ string) error {
	return fs.WriteFile(context.Background(), "src/ring-buffer.ts", []byte("export class RingBuffer {}\n"))
}

type scaffoldSpyUI struct {
	testUI
	scaffoldCalls int
	lastTarget    string
}

func (ui *scaffoldSpyUI) ConfirmScaffoldWithDecision(req tools.ScaffoldApprovalRequest) tools.ScaffoldApprovalDecision {
	ui.scaffoldCalls++
	ui.lastTarget = req.Spec.ThinkState
	return tools.ScaffoldApprovalDecision{
		Approved:        true,
		SelectedRuntime: thinkstate.RuntimeLocal,
		LocalVerify:     thinkstate.VerifyLevelNone,
	}
}

func TestChatSession_IntakeProposeChangeToUninitializedTypeScriptTriggersDeterministicScaffoldAndResumesWithoutSecondArchitectCall(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "coding"
	chatID := "ts-ring-buffer"
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	initCalls := 0
	registry.RegisterThinkStateFactory("plugin", func(cfg thinkstate.Config) thinkstate.ThinkState {
		return &scaffoldTrackingPluginSpace{
			cfg:    cfg,
			onInit: func() { initCalls++ },
		}
	})

	_, err = registry.RegisterAdvertisedPluginYAML([]byte(`
typescript:
  version: 4
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  local_verify: "safe"
  name: "typescript"
  system_prompt: "TypeScript environment."
  toolchain:
    marker_files:
      - "tsconfig.json"
    verify:
      - cmd: "npx --no-install tsc --noEmit --pretty false"
        safe_local: true
  roles:
    chat:
      intention: "simple_chat"
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`), "127.0.0.1:50099", ".adversarial.spec.ts")
	if err != nil {
		t.Fatalf("RegisterAdvertisedPluginYAML failed: %v", err)
	}

	// Script 3 total LLM calls:
	// 1. intake chat -> escalate_to_architect
	// 2. intake manager -> propose_change(think_state: "typescript") directly WITHOUT calling scaffold_thinkstate
	// 3. typescript worker -> writes src/ring-buffer.ts
	client := &streamClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					Name: "escalate_to_architect",
					Args: map[string]any{
						"objective":     "Create TypeScript RingBuffer in workbench",
						"assigned_tags": []any{"typescript", "ring-buffer"},
						"context_brief": "Create src/ring-buffer.ts",
					},
				}},
			},
			{
				ToolCalls: []llm.ToolCall{{
					Name: "propose_change",
					Args: map[string]any{
						"intention":      "Create RingBuffer in TypeScript",
						"assigned_tags":  []any{"typescript", "ring-buffer"},
						"think_state":    "typescript",
						"context_digest": "RingBuffer contract",
						"instruction":    "Write src/ring-buffer.ts",
					},
				}},
			},
			{
				Text: `{"thought":"Implement RingBuffer","patches":[{"file":"src/ring-buffer.ts","action":"full_replace","code":"export class RingBuffer {}\n"}]}`,
			},
		},
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, client, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}

	ui := &scaffoldSpyUI{testUI: testUI{reviewApproved: true}}
	if err := chatSession.RunTurn(ctx, "Create a ring buffer in TypeScript and save it to our workbench", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	if ui.scaffoldCalls != 1 || ui.lastTarget != "typescript" {
		t.Fatalf("expected deterministic scaffold gate to prompt once for 'typescript', got calls=%d target=%q", ui.scaffoldCalls, ui.lastTarget)
	}
	if initCalls != 1 {
		t.Errorf("expected typescript ThinkState Initialize() to execute once before spawning workers, got %d", initCalls)
	}
	if chatSession.ActiveThinkState() != "typescript" {
		t.Errorf("expected session ActiveThinkState transitioned to 'typescript', got %q", chatSession.ActiveThinkState())
	}

	yamlPath := filepath.Join(workspaceRoot, spaceID, "chats", "configs", "typescript.yaml")
	if _, statErr := os.Stat(yamlPath); statErr != nil {
		t.Errorf("expected typescript.yaml lazily scaffolded at %s: %v", yamlPath, statErr)
	}

	if len(client.capturedSpecs) != 3 {
		t.Errorf("expected 3 LLM calls (chat + architect + worker) with zero redundant architect calls, got %d", len(client.capturedSpecs))
	}
}
