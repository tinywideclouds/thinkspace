package session_test

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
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
	capturedPrompts   []string
	capturedToolNames [][]string
}

func (c *csStreamClient) GenerateContentStream(
	ctx context.Context,
	model string,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedPrompts = append(c.capturedPrompts, bundle.Trajectory.Catalyst.Content)
	var names []string
	if registry != nil {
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
func (ui *csTestUI) ReviewContext(turnContext turn.TurnContext) turn.ContextApprovalDecision {
	return turn.ContextApprovalDecision{Approved: ui.reviewApproved}
}
func (ui *csTestUI) ChooseNextStep() (flows.FlowStrategy, bool) { return flows.StrategyManual, true }
func (ui *csTestUI) ReviewCandidateRoster(prompt string, options []turn.CandidateReviewOption) turn.CandidateReviewSelection {
	var branch string
	if len(options) > 0 {
		branch = options[0].BranchRef
	}
	return turn.CandidateReviewSelection{SelectedBranch: branch, Accepted: len(options) > 0}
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

func TestChatSession_AllowAgentEpicSettingAndSlashEpicOverride(t *testing.T) {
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
        propose_epic:
          description: "Propose epic"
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
	if err := svcManager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) { s.AllowAgentEpic = false }); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	var epicReceivedPrompt string
	registry.RegisterFlow("epic", &csRecordingFlow{
		name: "EpicFlow",
		onNext: func(state flows.FlowState) flows.FlowDirective {
			epicReceivedPrompt = state.Prompt
			return flows.FlowDirective{Action: flows.ActionFinish, Summary: "Epic finished"}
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
	for _, toolName := range client.capturedToolNames[0] {
		if toolName == "propose_epic" {
			t.Errorf("expected propose_epic to be withheld when SpaceSettings.AllowAgentEpic is false")
		}
	}

	if err := chatSession.RunTurn(ctx, "/epic Build multi-wave orchestrator", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(/epic) failed: %v", err)
	}
	if epicReceivedPrompt != "Build multi-wave orchestrator" {
		t.Errorf("expected /epic command to invoke EpicFlow with stripped goal, got %q", epicReceivedPrompt)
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
