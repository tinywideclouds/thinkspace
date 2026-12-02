package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type srMockModelClient struct {
	responses []llm.StreamChunk
}

func (c *srMockModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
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
func (m *srMockThinkSpace) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

func TestSubAgentRunner_RetryAndVerificationSuccess(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	emitter := &teTestEmitter{}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-runner",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := service.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-runner",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	mockSpace := &srMockThinkSpace{
		errsToReturn: []error{errors.New("syntax error on attempt 1")},
	}
	modelClient := &srMockModelClient{
		responses: []llm.StreamChunk{
			{Text: "attempt 1 output"},
			{Text: "attempt 2 output"},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, modelClient, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)
	ui := &teTestUI{}

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession: chatAddr,
		FlowAddress: flowAddr,
		Space:       mockSpace,
		FlowContext: flows.FlowContext{
			FlowID:         "flow-" + flowID.String(),
			SpaceID:        "golang",
			BaseAgentRules: "You are a Go worker",
		},
		Task: flows.SubAgentTask{
			AgentID:       "agent-1",
			ContextDigest: "Digest",
			Instruction:   "Implement feature",
			RetryPrompt:   "Fix error: {{.ErrorTrace}}",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
		Sink:         ui,
		Gatekeeper:   ui,
		Emitter:      emitter,
	})

	if res.Err != nil {
		t.Fatalf("unexpected runner error: %v", res.Err)
	}
	if !res.Passed {
		t.Errorf("expected SubAgentRunner to pass on retry attempt 2")
	}
	expectedBareID := fmt.Sprintf("chat-runner-flow-%s-agent-1", flowID.String())
	if res.Candidate.ID != expectedBareID || res.CandidateID != expectedBareID {
		t.Errorf("expected bare canonical CandidateID %q, got %q", expectedBareID, res.Candidate.ID)
	}
	if res.Candidate.BranchRef() != "candidate/"+expectedBareID {
		t.Errorf("expected BranchRef %q, got %q", "candidate/"+expectedBareID, res.Candidate.BranchRef())
	}
	if !engine.sandbox.delivered {
		t.Errorf("expected candidate sandbox to be delivered for review")
	}
	if res.Record.BaseRef != "main" || res.Record.TargetRef != "candidate/"+expectedBareID || len(res.Record.Files) != 1 || res.Record.Files[0].Path != "src/feature.go" {
		t.Errorf("expected pointer manifest on AgentRecord, got %+v", res.Record)
	}
	if len(res.LeafEventIDs) != 1 {
		t.Fatalf("expected 1 outcome leaf node ID, got %d", len(res.LeafEventIDs))
	}

	leafNodes, err := graphDB.GetNodes(ctx, flowAddr, []string{res.LeafEventIDs[0].String()})
	if err != nil || len(leafNodes) != 1 {
		t.Fatalf("GetNodes(leaf) failed: %v", err)
	}
	if strings.Contains(leafNodes[0].Content, "ACCEPTED") {
		t.Errorf("expected outcome node content not to claim Proposal ACCEPTED, got %q", leafNodes[0].Content)
	}
	if strings.Contains(string(leafNodes[0].Data), "SecretBodyLine") {
		t.Errorf("expected raw diff body to be excluded from outcome node Data, got %s", string(leafNodes[0].Data))
	}

	var outcome thinkspace.CandidateResolution
	if err := json.Unmarshal(leafNodes[0].Data, &outcome); err != nil {
		t.Fatalf("unmarshal outcome payload failed: %v", err)
	}
	if !outcome.Passed ||
		outcome.Accepted ||
		outcome.VerificationStatus != thinkspace.VerificationVerified ||
		outcome.ResolutionStatus != thinkspace.ResolutionPending ||
		outcome.TargetRef != "candidate/"+expectedBareID ||
		len(outcome.Files) != 1 ||
		outcome.Files[0].Additions != 2 {
		t.Errorf("unexpected persisted outcome payload: %+v", outcome)
	}
}

func TestSubAgentRunner_VerificationFailureStillDeliversAndRecordsFilePointers(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-fail-ptr",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := service.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-fail-ptr",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	mockSpace := &srMockThinkSpace{
		errsToReturn: []error{
			errors.New("attempt 1 compile error"),
			errors.New("attempt 2 test failure"),
		},
	}
	modelClient := &srMockModelClient{
		responses: []llm.StreamChunk{
			{Text: "attempt 1"},
			{Text: "attempt 2"},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, modelClient, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession: chatAddr,
		FlowAddress: flowAddr,
		Space:       mockSpace,
		FlowContext: flows.FlowContext{
			FlowID:  "flow-" + flowID.String(),
			SpaceID: "golang",
		},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Write broken code",
			RetryPrompt: "Retry: {{.ErrorTrace}}",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if res.Err != nil {
		t.Fatalf("unexpected system error: %v", res.Err)
	}
	if !res.PatchApplied || res.Passed {
		t.Fatalf("expected patchApplied=true and passed=false, got patchApplied=%v passed=%v", res.PatchApplied, res.Passed)
	}
	if !engine.sandbox.delivered {
		t.Errorf("expected failed candidate sandbox to still be delivered to Git for inspection")
	}

	leafNodes, err := graphDB.GetNodes(ctx, flowAddr, []string{res.LeafEventIDs[0].String()})
	if err != nil || len(leafNodes) != 1 {
		t.Fatalf("GetNodes(leaf) failed: %v", err)
	}
	var outcome thinkspace.CandidateResolution
	if err := json.Unmarshal(leafNodes[0].Data, &outcome); err != nil {
		t.Fatalf("unmarshal outcome payload failed: %v", err)
	}
	if outcome.VerificationStatus != thinkspace.VerificationFailed ||
		outcome.ResolutionStatus != thinkspace.ResolutionPending ||
		outcome.TargetRef == "" ||
		len(outcome.Files) != 1 ||
		outcome.Files[0].Path != "src/feature.go" {
		t.Errorf("expected verify_failed outcome with TargetRef and Files pointers, got %+v", outcome)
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
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedModels = append(c.capturedModels, model.Name)
	c.capturedBundles = append(c.capturedBundles, bundle)
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.idx < len(c.responses) {
			resp := c.responses[c.idx]
			c.idx++
			yield(resp, nil)
		}
	}
}

type realPatchingSpace struct {
	cfg     thinkstate.Config
	patcher workbench.Patcher
}

func (s *realPatchingSpace) Config() thinkstate.Config     { return s.cfg }
func (s *realPatchingSpace) Verifier() thinkstate.Verifier { return nil }
func (s *realPatchingSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *realPatchingSpace) Patcher() workbench.Patcher    { return s.patcher }
func (s *realPatchingSpace) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (s *realPatchingSpace) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *realPatchingSpace) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

func TestSubAgentRunner_UsesWorkerModelAndHealsBackslashSpace(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-worker-model",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := service.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-worker-model",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	cfg := thinkstate.Config{
		Name: "golang",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "gemini-4-neon", Thinking: "low"},
			Worker:  thinkstate.WorkerConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "medium"},
		},
	}
	cfg.ApplyDefaults()

	space := &realPatchingSpace{
		cfg:     cfg,
		patcher: golang.NewGoASTPatcher("", false),
	}

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: `{"thought":"Writing server","patches":[{"file":"src/main.go","action":"full_replace","code":"package main\n// comment\ with space\nfunc main() {}"}]}`},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, client, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)
	ui := &teTestUI{}

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession: chatAddr,
		FlowAddress: flowAddr,
		Space:       space,
		FlowContext: flows.FlowContext{
			FlowID:  "flow-" + flowID.String(),
			SpaceID: "golang",
		},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Build server",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
		Sink:         ui,
		Gatekeeper:   ui,
	})

	if res.Err != nil {
		t.Fatalf("unexpected runner error: %v", res.Err)
	}
	if !res.PatchApplied || !res.Passed {
		t.Fatalf("expected healer + patcher to succeed, got patchApplied=%v passed=%v trace=%q", res.PatchApplied, res.Passed, res.Trace)
	}
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "gemini-4-hydrogen" || client.capturedSpecs[0].Thinking != "medium" {
		t.Errorf("expected worker turn to use Roles.Worker ModelSpec gemini-4-hydrogen (medium), got %+v", client.capturedSpecs)
	}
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
func (s *recordingCandidateSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	s.files[path] = data
	full := s.ResolvePath(path)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0644)
}
func (s *recordingCandidateSandbox) RemoveFile(ctx context.Context, path string) error {
	delete(s.files, path)
	if err := os.Remove(s.ResolvePath(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
func (s *recordingCandidateSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if data, ok := s.files[path]; ok {
		return data, nil
	}
	return os.ReadFile(s.ResolvePath(path))
}
func (s *recordingCandidateSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	return "", nil
}
func (s *recordingCandidateSandbox) ApplyDraft(ctx context.Context, message string) error { return nil }
func (s *recordingCandidateSandbox) DeliverForReview(ctx context.Context) error {
	s.delivered = true
	return nil
}
func (s *recordingCandidateSandbox) TearDown(ctx context.Context) error { return nil }

func TestSubAgentRunner_ResolvesModelSpecificPatcher(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-model-patcher",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := service.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-model-patcher",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	cfg := thinkstate.Config{
		Name: "golang",
		Options: map[string]any{
			"format_imports": true,
		},
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "gemini-3.8-flash"},
			Worker: thinkstate.WorkerConfig{
				Model:               "custom-sr-worker",
				PatchFormat:         thinkstate.PatchFormatASTJSON,
				PatcherInstructions: "Use AST JSON",
				ModelPatchFormats: map[string]string{
					"custom-sr-worker": thinkstate.PatchFormatSearchReplace,
				},
				ModelPatcherInstructions: map[string]string{
					"custom-sr-worker": "Use SEARCH/REPLACE blocks",
				},
			},
		},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)

	sandbox := newRecordingCandidateSandbox(t.TempDir())
	if err := sandbox.WriteFile(ctx, "src/go.mod", []byte("module testapp\n\ngo 1.24\n")); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: "### src/main.go\n<<<< NEW FILE\npackage main\nfunc main(){fmt.Println(\"poly-patch\")}\n>>>> END FILE"},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, client, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession:     chatAddr,
		FlowAddress:     flowAddr,
		Space:           space,
		PrebuiltSandbox: sandbox,
		FlowContext: flows.FlowContext{
			FlowID:  "flow-" + flowID.String(),
			SpaceID: "golang",
		},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Write main.go",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if res.Err != nil {
		t.Fatalf("unexpected runner error: %v", res.Err)
	}
	if !res.PatchApplied || !res.Passed {
		t.Fatalf("expected model-resolved search_replace patcher to apply and pass, got patchApplied=%v passed=%v trace=%q", res.PatchApplied, res.Passed, res.Trace)
	}
	if len(client.capturedBundles) != 1 || client.capturedBundles[0].Rules.FormattingConstraints != "Use SEARCH/REPLACE blocks" {
		t.Errorf("expected worker bundle FormattingConstraints to use model override instructions, got %q", client.capturedBundles[0].Rules.FormattingConstraints)
	}
	written := string(sandbox.files["src/main.go"])
	if !strings.Contains(written, `import "fmt"`) || !strings.Contains(written, `"poly-patch"`) {
		t.Errorf("expected search_replace patcher + goimports hook to format src/main.go, got:\n%s", written)
	}
}

type concurrentSafeModelClient struct{}

func (c *concurrentSafeModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: "concurrent output"}, nil)
	}
}

type concurrentSafeChatEngine struct{}

func (m *concurrentSafeChatEngine) InitWorkbench(ctx context.Context, chatID string) error {
	return nil
}
func (m *concurrentSafeChatEngine) Snapshot(ctx context.Context, chatID string, msg string) (string, error) {
	return "", nil
}
func (m *concurrentSafeChatEngine) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (m *concurrentSafeChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "+ concurrent diff", nil
}
func (m *concurrentSafeChatEngine) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (m *concurrentSafeChatEngine) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (m *concurrentSafeChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return &srMockSandbox{candidateID: candidateID}, nil
}

type threadSafeEmitter struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (e *threadSafeEmitter) Emit(channel string, event telemetry.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
}

func TestSubAgentRunner_ConcurrentRaceSafety(t *testing.T) {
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
		return &concurrentSafeChatEngine{}
	}, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-race",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := service.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-race",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, &concurrentSafeModelClient{}, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)

	const numAgents = 4
	var wg sync.WaitGroup
	results := make([]turn.SubAgentResult, numAgents)

	for i := 0; i < numAgents; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			agentEmitter := &threadSafeEmitter{}
			results[idx] = runner.Run(ctx, turn.SubAgentRunRequest{
				ChatSession: chatAddr,
				FlowAddress: flowAddr,
				Space:       &srMockThinkSpace{},
				FlowContext: flows.FlowContext{
					FlowID:         "flow-" + flowID.String(),
					SpaceID:        "golang",
					BaseAgentRules: "You are a Go worker",
				},
				Task: flows.SubAgentTask{
					AgentID:     fmt.Sprintf("agent-%d", idx+1),
					Instruction: "Concurrent task",
				},
				AgentIndex:   idx + 1,
				ParentNodeID: uuid.NewV7(),
				Emitter:      agentEmitter,
			})
		}(i)
	}
	wg.Wait()

	for i, res := range results {
		if res.Err != nil {
			t.Errorf("agent %d failed: %v", i+1, res.Err)
		}
		if !res.Passed {
			t.Errorf("agent %d expected to pass", i+1)
		}
		wantID := fmt.Sprintf("chat-race-flow-%s-agent-%d", flowID.String(), i+1)
		if res.CandidateID != wantID {
			t.Errorf("agent %d expected CandidateID %q, got %q", i+1, wantID, res.CandidateID)
		}
	}
}
