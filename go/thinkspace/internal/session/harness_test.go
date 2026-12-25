package session_test

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"uuid"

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

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
}

func newInMemoryBadger(t *testing.T) *db.BadgerGraph {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})
	return graphDB
}

func scaffoldChatMeta(t *testing.T, workspaceRoot, spaceID, chatID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}
	metaPath := filepath.Join(workspaceRoot, spaceID, "chats", chatID)
	if err := os.MkdirAll(metaPath, 0755); err != nil {
		t.Fatalf("failed to create chat meta dir: %v", err)
	}
	metaJSON := fmt.Sprintf(`{"id":%q, "name":%q, "active_branch": "main"}`, chatID, chatID)
	if err := os.WriteFile(filepath.Join(metaPath, "meta.json"), []byte(metaJSON), 0644); err != nil {
		t.Fatalf("failed to write meta.json: %v", err)
	}
}

type mockSandbox struct{}

func (mockSandbox) ResolvePath(path string) string                   { return path }
func (mockSandbox) WriteFile(context.Context, string, []byte) error  { return nil }
func (mockSandbox) RemoveFile(context.Context, string) error         { return nil }
func (mockSandbox) ReadFile(context.Context, string) ([]byte, error) { return nil, os.ErrNotExist }
func (mockSandbox) ExecuteCommand(context.Context, string, ...string) (string, error) {
	return "", nil
}
func (mockSandbox) ApplyDraft(context.Context, string) error { return nil }
func (mockSandbox) DeliverForReview(context.Context) error   { return nil }
func (mockSandbox) TearDown(context.Context) error           { return nil }

type mockVersioner struct {
	spawnSandbox bool
}

func (e *mockVersioner) InitWorkbench(context.Context, string) error { return nil }
func (e *mockVersioner) Snapshot(context.Context, string, string) (string, error) {
	return "mock-sha", nil
}
func (e *mockVersioner) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	if e.spawnSandbox {
		return mockSandbox{}, nil
	}
	return nil, nil
}
func (e *mockVersioner) PreviewCandidate(context.Context, string, string) error { return nil }
func (e *mockVersioner) Accept(context.Context, string, string, string) error   { return nil }
func (e *mockVersioner) Reject(context.Context, string, string, string) error   { return nil }
func (e *mockVersioner) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "", nil
}

type noopThinkState struct {
	cfg thinkstate.Config
}

func (s *noopThinkState) Config() thinkstate.Config                               { return s.cfg }
func (s *noopThinkState) Verifier() thinkstate.Verifier                           { return nil }
func (s *noopThinkState) Mapbook() thinkstate.Mapbook                             { return nil }
func (s *noopThinkState) Patcher() workbench.Patcher                              { return nil }
func (s *noopThinkState) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *noopThinkState) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type recordingFlow struct {
	name   string
	onNext func(state flows.FlowState) flows.FlowDirective
}

func (f *recordingFlow) Name() string  { return f.name }
func (f *recordingFlow) MaxSteps() int { return 5 }
func (f *recordingFlow) Next(state flows.FlowState) flows.FlowDirective {
	return f.onNext(state)
}

type streamClient struct {
	responses         []llm.StreamChunk
	idx               int
	capturedSpecs     []thinkstate.ModelSpec
	capturedModels    []string
	capturedPrompts   []string
	capturedBundles   []cognition.ThinkBundle
	capturedToolNames [][]string
}

func (c *streamClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	_ thinkstate.Config,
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

type testUI struct {
	reviewApproved bool
}

func (ui *testUI) StreamTextChunk(*thinkgraph.ChatAddress, uuid.UUID, string) {}
func (ui *testUI) StreamGraphEvent(*thinkgraph.ChatAddress, thinkgraph.Node)  {}
func (ui *testUI) ConfirmTransition(string, string) bool                      { return true }
func (ui *testUI) ChooseNextStep() (flows.FlowStrategy, bool)                 { return flows.StrategyManual, true }
func (ui *testUI) ReviewContext(gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: ui.reviewApproved}
}
func (ui *testUI) ReviewCandidateRoster(_ string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	var branch string
	if len(options) > 0 {
		branch = options[0].BranchRef
	}
	return gate.CandidateReviewSelection{SelectedBranch: branch, Accepted: len(options) > 0}
}

type testEmitter struct{}

func (testEmitter) Emit(string, telemetry.Event) {}

type blockingMainGateUI struct {
	testUI
	mu             sync.Mutex
	streamedEvents map[string][]thinkgraph.Node
}

func (ui *blockingMainGateUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if address == nil {
		return
	}
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ui.streamedEvents == nil {
		ui.streamedEvents = make(map[string][]thinkgraph.Node)
	}
	ui.streamedEvents[address.SubGraph.Name] = append(ui.streamedEvents[address.SubGraph.Name], node)
}

type asideConcurrentModelClient struct {
	mu              sync.Mutex
	blockMainCh     chan struct{}
	mainStartedCh   chan struct{}
	mainOnce        sync.Once
	capturedSpecs   []thinkstate.ModelSpec
	capturedTools   map[string][]string
	capturedBundles map[string]cognition.ThinkBundle
}

func newAsideConcurrentModelClient() *asideConcurrentModelClient {
	return &asideConcurrentModelClient{
		blockMainCh:     make(chan struct{}),
		mainStartedCh:   make(chan struct{}),
		capturedTools:   make(map[string][]string),
		capturedBundles: make(map[string]cognition.ThinkBundle),
	}
}

func (c *asideConcurrentModelClient) recordTools(key string, reg *tools.Registry) {
	var names []string
	if reg != nil {
		for _, toolName := range []tools.ToolName{
			tools.ScaffoldThinkState,
			tools.EscalateToArchitect,
			tools.ProposeChange,
			tools.ProposeGuidedEpic,
			tools.ProposeEpic,
			tools.CreateDigest,
			tools.InspectWorkspace,
			tools.QueryLens,
		} {
			if _, ok := reg.Get(string(toolName)); ok {
				names = append(names, string(toolName))
			}
		}
	}
	c.capturedTools[key] = names
}

func (c *asideConcurrentModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	prompt := b.Trajectory.Catalyst.Content

	c.mu.Lock()
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedBundles[prompt] = b
	c.recordTools(prompt, registry)
	c.mu.Unlock()

	return func(yield func(llm.StreamChunk, error) bool) {
		if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
			yield(llm.StreamChunk{
				Text: `{"thought":"Distill","digests":[{"topic_name":"Rejoin Digest","tags":["storage","aside"],"summary":"DISTILLED_REJOIN_DIGEST_BODY"}]}`,
			}, nil)
			return
		}

		if model.Name == "gemini-4-carbon" && strings.Contains(prompt, "MAIN_DEEP:") {
			c.mainOnce.Do(func() { close(c.mainStartedCh) })
			select {
			case <-c.blockMainCh:
			case <-ctx.Done():
				yield(llm.StreamChunk{}, ctx.Err())
				return
			}
			yield(llm.StreamChunk{Text: "DEEP_ARCHITECT_TREATISE_OUTPUT"}, nil)
			return
		}

		yield(llm.StreamChunk{Text: "FAST_ASIDE_REPLY_FOR: " + prompt}, nil)
	}
}

func setupAsideSessionTest(t *testing.T, chatID string) (*session.ChatSession, *asideConcurrentModelClient, *db.BadgerGraph) {
	t.Helper()
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang-space"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	reg := config.NewRegistry()
	err := reg.LoadFS(fstest.MapFS{
		"gemini.yaml": &fstest.MapFile{
			Data: []byte(`
gemini:
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
    high: "HIGH"
  models:
    neon:
      wire_name: "gemini-4-neon"
    carbon:
      wire_name: "gemini-4-carbon"
`),
		},
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 9
  type: "core"
  name: "Models & Cognitive Intentions"
  model_tiers:
    chat: "gemini/neon"
    deep: "gemini/carbon"
  intentions:
    simple_chat:
      model: "chat"
      thinking: "low"
    architect:
      model: "deep"
      thinking: "high"
    memory_distillation:
      model: "chat"
      thinking: "low"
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
      system_prompt: "Fast conversational partner."
      tools:
        escalate_to_architect:
          description: "Escalate"
        inspect_workspace:
          description: "Inspect"
        query_lens:
          description: "Query lens"
    manager:
      intention: "architect"
      system_prompt: "Lead Architect."
      tools:
        propose_change:
          description: "Propose change"
        propose_guided_epic:
          description: "Propose guided epic"
        inspect_workspace:
          description: "Inspect"
        query_lens:
          description: "Query lens"
        create_digest:
          description: "Create digest"
    memory_distiller:
      intention: "memory_distillation"
      system_prompt: "Distill conversations."
    worker:
      model: "gemini-4-helium"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	client := newAsideConcurrentModelClient()
	dm := session.NewDigestManager(logger, client, session.DigestConfig{
		BackgroundPrompt: "Tags: {{.ExistingTags}}\nEvents:\n{{.TargetWindow}}",
	})

	chatSess, err := session.NewChatSession(ctx, logger, reg, svcMgr, client, nil, dm, spaceID, chatID)
	if err != nil {
		t.Fatalf("NewChatSession failed: %v", err)
	}
	return chatSess, client, graphDB
}
