package steps_test

import (
	"context"
	"fmt"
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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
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
	t.Cleanup(func() { _ = graphDB.Close() })
	return graphDB
}

func newTestWorkspaceService(t *testing.T, versioner workbench.Versioner, spaceID string) *thinkspace.Service {
	t.Helper()
	svcManager := thinkspace.NewServiceManager(testLogger(), t.TempDir(), func(string) workbench.Versioner {
		return versioner
	}, newInMemoryBadger(t))
	return svcManager.GetService(spaceID)
}

type stubSessionState struct {
	thinkState       string
	horizon          uuid.UUID
	branch           string
	allowGuidedEpic  bool
	allowAgenticEpic bool
	gk               gate.Gatekeeper
	evicted          []string
}

func (s *stubSessionState) ActiveThinkState() string    { return s.thinkState }
func (s *stubSessionState) DigestionHorizon() uuid.UUID { return s.horizon }
func (s *stubSessionState) ActiveBranch() string        { return s.branch }
func (s *stubSessionState) AllowGuidedEpic() bool       { return s.allowGuidedEpic }
func (s *stubSessionState) AllowAgenticEpic() bool      { return s.allowAgenticEpic }
func (s *stubSessionState) WrapPolicyGatekeeper(g gate.Gatekeeper) gate.Gatekeeper {
	if s.gk != nil {
		return s.gk
	}
	return g
}
func (s *stubSessionState) EvictSubGraph(branch string) {
	s.evicted = append(s.evicted, branch)
}

type inlineExecutor struct {
	action flows.FlowAction
	fn     func(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error)
}

func (e *inlineExecutor) Action() flows.FlowAction { return e.action }
func (e *inlineExecutor) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	return e.fn(ctx, execCtx, directive)
}

type ctMockVersioner struct {
	mu        sync.Mutex
	rejectErr error
	accepted  []string
	rejected  map[string]string
}

func (m *ctMockVersioner) InitWorkbench(context.Context, string) error              { return nil }
func (m *ctMockVersioner) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (m *ctMockVersioner) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (m *ctMockVersioner) PreviewCandidate(context.Context, string, string) error { return nil }
func (m *ctMockVersioner) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "", nil
}
func (m *ctMockVersioner) Accept(_ context.Context, _, candidateID, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accepted = append(m.accepted, candidateID)
	return nil
}
func (m *ctMockVersioner) Reject(_ context.Context, _, candidateID, reason string) error {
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

func (s *spyGatekeeper) ConfirmTransition(string, string) bool {
	return s.transitionAccept
}

type epicSpyGatekeeper struct {
	*spyGatekeeper
	tunedAgentCount     int
	recoveryDecision    flows.NodeRecoveryDecision
	phaseDecision       flows.PhaseGateDecision
	capturedAutoSeconds int
}

func (g *epicSpyGatekeeper) ReviewEpicPlan(plan *flows.EpicGraphPlan) (bool, *flows.EpicGraphPlan, string) {
	cp := plan.Clone()
	if cp != nil && len(cp.Packages) > 0 && g.tunedAgentCount > 0 {
		cp.Packages[0].AgentCount = g.tunedAgentCount
	}
	return g.transitionAccept, cp, "Tuned plan"
}

func (g *epicSpyGatekeeper) RecoverEpicNodes([]flows.WorkPackage, string) flows.NodeRecoveryDecision {
	return g.recoveryDecision
}

func (g *epicSpyGatekeeper) AwaitPhaseGate(_ flows.PhaseGateRequest, autoContinueSeconds int) flows.PhaseGateDecision {
	g.capturedAutoSeconds = autoContinueSeconds
	return g.phaseDecision
}

type teTestModelClient struct {
	responses      []llm.StreamChunk
	callIndex      int
	capturedSpec   thinkstate.ModelSpec
	capturedModel  string
	capturedBundle cognition.ThinkBundle
}

func (client *teTestModelClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	thinkBundle cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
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

type toolInspectingModelClient struct {
	responses       []llm.StreamChunk
	idx             int
	capturedSpecs   []thinkstate.ModelSpec
	capturedModels  []string
	capturedTools   [][]string
	capturedBundles []cognition.ThinkBundle
}

func (c *toolInspectingModelClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	thinkBundle cognition.ThinkBundle,
	registry *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedModels = append(c.capturedModels, model.Name)
	c.capturedBundles = append(c.capturedBundles, thinkBundle)

	var names []string
	if registry != nil {
		for _, candidateTool := range []tools.ToolName{
			tools.ScaffoldThinkState,
			tools.EscalateToArchitect,
			tools.ProposeChange,
			tools.ProposeGuidedEpic,
			tools.ProposeEpic,
			tools.InspectWorkspace,
			tools.QueryLens,
			tools.CreateDigest,
		} {
			if _, ok := registry.Get(string(candidateTool)); ok {
				names = append(names, string(candidateTool))
			}
		}
	}
	c.capturedTools = append(c.capturedTools, names)

	return func(yield func(llm.StreamChunk, error) bool) {
		if c.idx < len(c.responses) {
			resp := c.responses[c.idx]
			c.idx++
			yield(resp, nil)
		}
	}
}

type modelCapturingClient struct {
	capturedSpecs   []thinkstate.ModelSpec
	capturedModels  []string
	capturedBundles []cognition.ThinkBundle
	responses       []llm.StreamChunk
	idx             int
}

func (c *modelCapturingClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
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
func (space *teTestThinkSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (space *teTestThinkSpace) Patcher() workbench.Patcher                              { return nil }
func (space *teTestThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (space *teTestThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type teTestUI struct {
	streamedNodes []thinkgraph.Node
	chunks        []string
}

func (ui *teTestUI) StreamTextChunk(_ *thinkgraph.ChatAddress, _ uuid.UUID, text string) {
	ui.chunks = append(ui.chunks, text)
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

type srMockModelClient struct {
	responses []llm.StreamChunk
}

func (c *srMockModelClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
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

func (m *srMockSandbox) ResolvePath(path string) string                  { return path }
func (m *srMockSandbox) WriteFile(context.Context, string, []byte) error { return nil }
func (m *srMockSandbox) RemoveFile(context.Context, string) error        { return nil }
func (m *srMockSandbox) ReadFile(context.Context, string) ([]byte, error) {
	return []byte("mock file content"), nil
}
func (m *srMockSandbox) ExecuteCommand(context.Context, string, ...string) (string, error) {
	return "", nil
}
func (m *srMockSandbox) ApplyDraft(context.Context, string) error { return nil }
func (m *srMockSandbox) DeliverForReview(context.Context) error   { m.delivered = true; return nil }
func (m *srMockSandbox) TearDown(context.Context) error           { return nil }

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

type sbMockEngine struct {
	mu          sync.Mutex
	diffsByCand map[string]string
}

func (e *sbMockEngine) InitWorkbench(context.Context, string) error              { return nil }
func (e *sbMockEngine) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (e *sbMockEngine) PreviewCandidate(context.Context, string, string) error   { return nil }
func (e *sbMockEngine) Accept(context.Context, string, string, string) error     { return nil }
func (e *sbMockEngine) Reject(context.Context, string, string, string) error     { return nil }
func (e *sbMockEngine) SpawnCandidateSandbox(_ context.Context, _, candidateID string) (workbench.CandidateSandbox, error) {
	return &srMockSandbox{candidateID: candidateID}, nil
}
func (e *sbMockEngine) ReadCandidateDiff(_ context.Context, _, candidateID string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if diff, ok := e.diffsByCand[candidateID]; ok {
		return diff, nil
	}
	return strings.Join([]string{
		"diff --git a/src/handler.go b/src/handler.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/src/handler.go",
		"@@ -0,0 +1,2 @@",
		"+package handler",
		"+func NeverPersistThisRawDiffLine() {}",
	}, "\n"), nil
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

type chalSessionState struct {
	activeState string
	retention   thinkstate.ChallengeRetention
}

func (s *chalSessionState) ActiveThinkState() string                                { return s.activeState }
func (s *chalSessionState) DigestionHorizon() uuid.UUID                             { return uuid.Nil() }
func (s *chalSessionState) ActiveBranch() string                                    { return "main" }
func (s *chalSessionState) AllowGuidedEpic() bool                                   { return true }
func (s *chalSessionState) AllowAgenticEpic() bool                                  { return false }
func (s *chalSessionState) WrapPolicyGatekeeper(gk gate.Gatekeeper) gate.Gatekeeper { return gk }
func (s *chalSessionState) EvictSubGraph(string)                                    {}
func (s *chalSessionState) ChallengeRetention() thinkstate.ChallengeRetention       { return s.retention }

type chalSequenceModelClient struct {
	turns           [][]llm.StreamChunk
	callIdx         int
	capturedSpecs   []thinkstate.ModelSpec
	capturedBundles []cognition.ThinkBundle
}

func (c *chalSequenceModelClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	thinkBundle cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedBundles = append(c.capturedBundles, thinkBundle)
	idx := c.callIdx
	c.callIdx++
	return func(yield func(llm.StreamChunk, error) bool) {
		if idx >= len(c.turns) {
			return
		}
		for _, ch := range c.turns[idx] {
			if !yield(ch, nil) {
				return
			}
		}
	}
}

type scriptedChallengeVerifier struct {
	failOnCall map[int]string
	calls      int
}

func (v *scriptedChallengeVerifier) Verify(context.Context, workbench.CommandRunner) error {
	v.calls++
	if msg, shouldFail := v.failOnCall[v.calls]; shouldFail {
		return fmt.Errorf("%s", msg)
	}
	return nil
}

type scriptedChallengerSpace struct {
	*golang.ThinkState
	ver *scriptedChallengeVerifier
}

func (s *scriptedChallengerSpace) ChallengeVerifier() thinkstate.Verifier {
	return s.ver
}

func (s *scriptedChallengerSpace) Verifier() thinkstate.Verifier {
	return generic.NewNoOpVerifier()
}
