package steps_test

import (
	"context"
	"iter"
	"log/slog"
	"os"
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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type ctMockVersioner struct {
	mu        sync.Mutex
	rejectErr error
	accepted  []string
	rejected  map[string]string
}

func (m *ctMockVersioner) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (m *ctMockVersioner) Snapshot(ctx context.Context, chatID, msg string) (string, error) {
	return "", nil
}
func (m *ctMockVersioner) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (m *ctMockVersioner) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (m *ctMockVersioner) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "", nil
}
func (m *ctMockVersioner) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accepted = append(m.accepted, candidateID)
	return nil
}
func (m *ctMockVersioner) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejectErr != nil {
		return m.rejectErr
	}
	if m.rejected == nil {
		m.rejected = make(map[string]string)
	}
	m.rejected[candidateID] = reason
	return nil
}

func newTestWorkspaceService(t *testing.T, versioner workbench.Versioner, spaceID string) *thinkspace.Service {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return versioner }, graphDB)
	return svcManager.GetService(spaceID)
}

type spyGatekeeper struct {
	reviewCalled     bool
	lastTurnContext  gate.TurnContext
	reviewDecision   gate.ContextApprovalDecision
	strategy         flows.FlowStrategy
	autoAccept       bool
	lastCanChallenge bool
	lastCanMerge     bool
	selectedBranch   string
	selectedBranches []string
	candidateAccept  bool
	candidateReason  string
	lastRosterPrompt string
	lastRoster       []gate.CandidateReviewOption
	transitionAccept bool
}

func (s *spyGatekeeper) ReviewContext(turnContext gate.TurnContext) gate.ContextApprovalDecision {
	s.reviewCalled = true
	s.lastTurnContext = turnContext
	return s.reviewDecision
}

func (s *spyGatekeeper) ChooseNextStep() (flows.FlowStrategy, bool) {
	return s.strategy, s.autoAccept
}

func (s *spyGatekeeper) ChooseNextStepWithCapabilities(canChallenge bool, canMerge bool) (flows.FlowStrategy, bool, string) {
	s.lastCanChallenge = canChallenge
	s.lastCanMerge = canMerge
	return s.strategy, s.autoAccept, ""
}

func (s *spyGatekeeper) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	s.lastRosterPrompt = prompt
	s.lastRoster = append([]gate.CandidateReviewOption(nil), options...)

	selected := ""
	var multi []string
	if s.candidateAccept {
		if len(s.selectedBranches) > 0 {
			multi = append([]string(nil), s.selectedBranches...)
			selected = multi[0]
		} else if s.selectedBranch != "" {
			selected = s.selectedBranch
			multi = []string{selected}
		} else if len(options) > 0 {
			selected = options[0].BranchRef
			multi = []string{selected}
		}
	}
	return gate.CandidateReviewSelection{
		SelectedBranch:   selected,
		SelectedBranches: multi,
		Accepted:         s.candidateAccept,
		Reason:           s.candidateReason,
	}
}

func (s *spyGatekeeper) ConfirmTransition(targetThinkState string, reasoning string) bool {
	return s.transitionAccept
}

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
	thinkBundle cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	client.capturedSpec = model
	client.capturedModel = model.Name
	client.capturedBundle = thinkBundle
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
func (space *teTestThinkSpace) EnrichBundle(ctx context.Context, b *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

type teTestUI struct {
	streamedNodes []thinkgraph.Node
	chunks        []string
}

func (ui *teTestUI) StreamTextChunk(_ *thinkgraph.ChatAddress, _ uuid.UUID, text string) {
	ui.chunks = append(ui.chunks, text)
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

type srMockModelClient struct {
	responses []llm.StreamChunk
}

func (c *srMockModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		for _, resp := range c.responses {
			if !yield(resp, nil) {
				return
			}
		}
	}
}

type srMockSandbox struct {
	candidateID string
	delivered   bool
}

func (m *srMockSandbox) ResolvePath(path string) string                                { return path }
func (m *srMockSandbox) WriteFile(ctx context.Context, path string, data []byte) error { return nil }
func (m *srMockSandbox) RemoveFile(ctx context.Context, path string) error             { return nil }
func (m *srMockSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	return []byte("mock file content"), nil
}
func (m *srMockSandbox) ExecuteCommand(ctx context.Context, cmd string, args ...string) (string, error) {
	return "", nil
}
func (m *srMockSandbox) ApplyDraft(ctx context.Context, message string) error { return nil }
func (m *srMockSandbox) DeliverForReview(ctx context.Context) error           { m.delivered = true; return nil }
func (m *srMockSandbox) TearDown(ctx context.Context) error                   { return nil }

type srMockChatEngine struct {
	mu         sync.Mutex
	sandbox    *srMockSandbox
	diffOutput string
}

func (m *srMockChatEngine) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (m *srMockChatEngine) Snapshot(ctx context.Context, chatID, msg string) (string, error) {
	return "", nil
}
func (m *srMockChatEngine) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (m *srMockChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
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
func (m *srMockChatEngine) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (m *srMockChatEngine) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (m *srMockChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sandbox = &srMockSandbox{candidateID: candidateID}
	return m.sandbox, nil
}

type srMockPatcher struct{}

func (p *srMockPatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	return nil
}
func (p *srMockPatcher) SystemInstructions() string { return "" }

type srMockThinkSpace struct {
	errsToReturn []error
	verifyCalls  int
}

func (m *srMockThinkSpace) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (m *srMockThinkSpace) Config() thinkstate.Config     { return thinkstate.Config{} }
func (m *srMockThinkSpace) Patcher() workbench.Patcher    { return &srMockPatcher{} }
func (m *srMockThinkSpace) Verifier() thinkstate.Verifier { return m }
func (m *srMockThinkSpace) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	if m.verifyCalls < len(m.errsToReturn) {
		err := m.errsToReturn[m.verifyCalls]
		m.verifyCalls++
		return err
	}
	m.verifyCalls++
	return nil
}
func (m *srMockThinkSpace) Mapbook() thinkstate.Mapbook { return m }
func (m *srMockThinkSpace) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (m *srMockThinkSpace) EnrichBundle(ctx context.Context, b *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

type modelCapturingClient struct {
	capturedSpecs   []thinkstate.ModelSpec
	capturedModels  []string
	capturedBundles []cognition.ThinkBundle
	responses       []llm.StreamChunk
	idx             int
}

func (c *modelCapturingClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedModels = append(c.capturedModels, model.Name)
	c.capturedBundles = append(c.capturedBundles, b)
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.idx < len(c.responses) {
			resp := c.responses[c.idx]
			c.idx++
			yield(resp, nil)
		}
	}
}
