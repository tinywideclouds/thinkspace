package turn_test

import (
	"context"
	"errors"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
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
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})
	return graphDB
}

func setupExecutorTest(t *testing.T, spaceID, _ string) (*turn.TurnExecutor, *thinkspace.Service, *teTestModelClient) {
	t.Helper()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &teTestChatEngine{}
	}, graphDB)
	if err := os.MkdirAll(filepath.Join(workspaceRoot, spaceID), 0755); err != nil {
		t.Fatalf("failed creating space dir: %v", err)
	}

	client := &teTestModelClient{}
	workspaceService := svcManager.GetService(spaceID)
	executor := turn.NewTurnExecutor(logger, client, workspaceService)

	return executor, workspaceService, client
}

type teTestModelClient struct {
	// responses streams all chunks in a single GenerateContentStream call.
	responses []llm.StreamChunk
	// turns streams one []llm.StreamChunk slice per GenerateContentStream call.
	turns           [][]llm.StreamChunk
	callIndex       int
	turnIndex       int
	capturedSpec    thinkstate.ModelSpec
	capturedModel   string
	capturedBundle  cognition.ThinkBundle
	capturedHasInsp []bool
}

func (client *teTestModelClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	client.capturedSpec = model
	client.capturedModel = model.Name
	client.capturedBundle = bundle
	var hasInsp bool
	if registry != nil {
		_, hasInsp = registry.GetInspectWorkspace()
	}
	client.capturedHasInsp = append(client.capturedHasInsp, hasInsp)

	if len(client.turns) > 0 {
		idx := client.turnIndex
		client.turnIndex++
		return func(yield func(llm.StreamChunk, error) bool) {
			if idx >= len(client.turns) {
				return
			}
			for _, chunk := range client.turns[idx] {
				if !yield(chunk, nil) {
					return
				}
			}
		}
	}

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

type teScriptedStreamClient struct {
	fn func(ctx context.Context, yield func(llm.StreamChunk, error) bool)
}

func (c *teScriptedStreamClient) GenerateContentStream(
	ctx context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		c.fn(ctx, yield)
	}
}

type teTestChatEngine struct{}

func (engine *teTestChatEngine) InitWorkbench(context.Context, string) error { return nil }
func (engine *teTestChatEngine) Snapshot(context.Context, string, string) (string, error) {
	return "mock-sha", nil
}
func (engine *teTestChatEngine) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (engine *teTestChatEngine) PreviewCandidate(context.Context, string, string) error { return nil }
func (engine *teTestChatEngine) Accept(context.Context, string, string, string) error   { return nil }
func (engine *teTestChatEngine) Reject(context.Context, string, string, string) error   { return nil }
func (engine *teTestChatEngine) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "+ mock diff", nil
}

type teTestThinkSpace struct {
	customTimeouts *thinkstate.TimeoutsConfig
}

func (space *teTestThinkSpace) Config() thinkstate.Config {
	timeouts := thinkstate.TimeoutsConfig{TurnSeconds: 300, IdleSeconds: 60}
	if space.customTimeouts != nil {
		timeouts = *space.customTimeouts
	}
	cfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "test-manager"},
			Worker:  thinkstate.WorkerConfig{Model: "test-worker"},
		},
		Timeouts: timeouts,
	}
	cfg.ApplyDefaults()
	return cfg
}
func (space *teTestThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (space *teTestThinkSpace) Mapbook() thinkstate.Mapbook   { return space }
func (space *teTestThinkSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (space *teTestThinkSpace) Patcher() workbench.Patcher                              { return nil }
func (space *teTestThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (space *teTestThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type teCapturedChunk struct {
	address *thinkgraph.ChatAddress
	nodeID  uuid.UUID
	text    string
}

type teTestUI struct {
	streamedNodes []thinkgraph.Node
	chunks        []teCapturedChunk
}

func (ui *teTestUI) StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) {
	ui.chunks = append(ui.chunks, teCapturedChunk{address: address, nodeID: nodeID, text: text})
}
func (ui *teTestUI) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	ui.streamedNodes = append(ui.streamedNodes, node)
}
func (ui *teTestUI) ConfirmTransition(string, string) bool      { return true }
func (ui *teTestUI) ChooseNextStep() (flows.FlowStrategy, bool) { return flows.StrategyManual, false }
func (ui *teTestUI) ReviewCandidateRoster(_ string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	var branch string
	if len(options) > 0 {
		branch = options[0].BranchRef
	}
	return gate.CandidateReviewSelection{SelectedBranch: branch, Accepted: len(options) > 0}
}
func (ui *teTestUI) ReviewContext(gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: true}
}

type teTestEmitter struct {
	channels []string
	events   []telemetry.Event
}

func (emitter *teTestEmitter) Emit(channel string, event telemetry.Event) {
	emitter.channels = append(emitter.channels, channel)
	emitter.events = append(emitter.events, event)
}

type srMockSandbox struct {
	candidateID string
	delivered   bool
}

func (m *srMockSandbox) ResolvePath(path string) string                  { return path }
func (m *srMockSandbox) WriteFile(context.Context, string, []byte) error { return nil }
func (m *srMockSandbox) RemoveFile(context.Context, string) error        { return nil }
func (m *srMockSandbox) ApplyDraft(context.Context, string) error        { return nil }
func (m *srMockSandbox) DeliverForReview(context.Context) error          { m.delivered = true; return nil }
func (m *srMockSandbox) TearDown(context.Context) error                  { return nil }
func (m *srMockSandbox) ReadFile(context.Context, string) ([]byte, error) {
	return []byte("mock file content"), nil
}
func (m *srMockSandbox) ExecuteCommand(context.Context, string, ...string) (string, error) {
	return "", nil
}

type srMockChatEngine struct {
	mu         sync.Mutex
	sandbox    *srMockSandbox
	diffOutput string
}

func (m *srMockChatEngine) InitWorkbench(context.Context, string) error              { return nil }
func (m *srMockChatEngine) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (m *srMockChatEngine) PreviewCandidate(context.Context, string, string) error   { return nil }
func (m *srMockChatEngine) Accept(context.Context, string, string, string) error     { return nil }
func (m *srMockChatEngine) Reject(context.Context, string, string, string) error     { return nil }
func (m *srMockChatEngine) ReadCandidateDiff(context.Context, string, string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.diffOutput != "" {
		return m.diffOutput, nil
	}
	return strings.Join([]string{
		"diff --git a/src/feature.go b/src/feature.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/src/feature.go",
		"@@ -0,0 +1,2 @@",
		"+package feature",
		"+func SecretBodyLine() {}",
	}, "\n"), nil
}
func (m *srMockChatEngine) SpawnCandidateSandbox(_ context.Context, _, candidateID string) (workbench.CandidateSandbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sandbox = &srMockSandbox{candidateID: candidateID}
	return m.sandbox, nil
}

type srMockPatcher struct{}

func (p *srMockPatcher) Apply(context.Context, workbench.FileWorkspace, string) error { return nil }
func (p *srMockPatcher) SystemInstructions() string                                   { return "" }

type srMockThinkSpace struct {
	errsToReturn []error
	verifyCalls  int
}

func (m *srMockThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (m *srMockThinkSpace) Config() thinkstate.Config                               { return thinkstate.Config{} }
func (m *srMockThinkSpace) Patcher() workbench.Patcher                              { return &srMockPatcher{} }
func (m *srMockThinkSpace) Verifier() thinkstate.Verifier                           { return m }
func (m *srMockThinkSpace) Verify(context.Context, workbench.CommandRunner) error {
	if m.verifyCalls < len(m.errsToReturn) {
		err := m.errsToReturn[m.verifyCalls]
		m.verifyCalls++
		return err
	}
	m.verifyCalls++
	return nil
}
func (m *srMockThinkSpace) Mapbook() thinkstate.Mapbook { return m }
func (m *srMockThinkSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (m *srMockThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type recordingCandidateSandbox struct {
	rootDir   string
	files     map[string][]byte
	delivered bool
}

func newRecordingCandidateSandbox(rootDir string) *recordingCandidateSandbox {
	return &recordingCandidateSandbox{
		rootDir: rootDir,
		files:   make(map[string][]byte),
	}
}

func (s *recordingCandidateSandbox) ResolvePath(path string) string {
	if path == "." {
		return s.rootDir
	}
	return filepath.Join(s.rootDir, filepath.FromSlash(path))
}
func (s *recordingCandidateSandbox) WriteFile(_ context.Context, path string, data []byte) error {
	s.files[path] = data
	full := s.ResolvePath(path)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0644)
}
func (s *recordingCandidateSandbox) RemoveFile(_ context.Context, path string) error {
	delete(s.files, path)
	if err := os.Remove(s.ResolvePath(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
func (s *recordingCandidateSandbox) ReadFile(_ context.Context, path string) ([]byte, error) {
	if data, ok := s.files[path]; ok {
		return data, nil
	}
	return os.ReadFile(s.ResolvePath(path))
}
func (s *recordingCandidateSandbox) ExecuteCommand(context.Context, string, ...string) (string, error) {
	return "", nil
}
func (s *recordingCandidateSandbox) ApplyDraft(context.Context, string) error { return nil }
func (s *recordingCandidateSandbox) DeliverForReview(context.Context) error {
	s.delivered = true
	return nil
}
func (s *recordingCandidateSandbox) TearDown(context.Context) error { return nil }
