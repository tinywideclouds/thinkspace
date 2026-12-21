package turn_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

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
	bundle cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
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
func (s *realPatchingSpace) Initialize(context.Context, workbench.WorkspaceFS) error {
	return nil
}
func (s *realPatchingSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *realPatchingSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestSubAgentRunner_DraftModeSkipsVerifierAndStampsVerificationSkipped(t *testing.T) {
	ctx := thinkstate.WithVerifyLevel(context.Background(), thinkstate.VerifyLevelNone)
	logger := testLogger()
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-draft-mode",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	_ = service.InitializeChat(ctx, chatAddr)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-draft-mode",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "flow-" + flowID.String(), GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID}},
	}

	// Configure a verifier that would fail if invoked, proving VerifyLevelNone bypasses it completely.
	mockSpace := &srMockThinkSpace{
		errsToReturn: []error{errors.New("verifier must not be called in VerifyLevelNone")},
	}
	modelClient := &srMockModelClient{
		responses: []llm.StreamChunk{{Text: "draft implementation"}},
	}

	turnExecutor := turn.NewTurnExecutor(logger, modelClient, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExecutor, nil, nil)

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession:  chatAddr,
		FlowAddress:  flowAddr,
		Space:        mockSpace,
		FlowContext:  flows.FlowContext{FlowID: "flow-" + flowID.String(), SpaceID: "golang"},
		Task:         flows.SubAgentTask{AgentID: "agent-1", Instruction: "Write draft code"},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if res.Err != nil || !res.PatchApplied || !res.Passed || !res.VerificationSkipped {
		t.Fatalf("expected Draft mode candidate delivered with VerificationSkipped=true, got %+v", res)
	}
	if !engine.sandbox.delivered {
		t.Errorf("expected draft candidate branch delivered to Git for inspection")
	}

	leafNodes, err := graphDB.GetNodes(ctx, flowAddr, []string{res.LeafEventIDs[0].String()})
	if err != nil || len(leafNodes) != 1 {
		t.Fatalf("GetNodes(leaf) failed: %v", err)
	}
	var outcome thinkspace.CandidateResolution
	if err := json.Unmarshal(leafNodes[0].Data, &outcome); err != nil {
		t.Fatalf("unmarshal outcome payload failed: %v", err)
	}
	if outcome.VerificationStatus != thinkspace.VerificationSkipped {
		t.Errorf("expected persisted VerificationStatus=%q, got %q", thinkspace.VerificationSkipped, outcome.VerificationStatus)
	}
}

func TestSubAgentRunner_RetryAndVerificationSuccess(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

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
	logger := testLogger()
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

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

func TestSubAgentRunner_UsesWorkerModelAndHealsBackslashSpace(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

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
			Worker:  thinkstate.WorkerConfig{Family: "gemini", Model: "gemini-4-helium", Thinking: "medium"},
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
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "gemini-4-helium" || client.capturedSpecs[0].Thinking != "medium" {
		t.Errorf("expected worker turn to use Roles.Worker ModelSpec gemini-4-helium (medium), got %+v", client.capturedSpecs)
	}
}

func TestSubAgentRunner_ResolvesModelSpecificPatcher(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	engine := &srMockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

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

type tearDownTrackingSandbox struct {
	*recordingCandidateSandbox
	tornDown bool
}

func (s *tearDownTrackingSandbox) TearDown(context.Context) error {
	s.tornDown = true
	return nil
}

type twoAttemptVerifySpace struct {
	cfg     thinkstate.Config
	patcher workbench.Patcher
	calls   int
}

func (s *twoAttemptVerifySpace) Config() thinkstate.Config     { return s.cfg }
func (s *twoAttemptVerifySpace) Mapbook() thinkstate.Mapbook   { return nil }
func (s *twoAttemptVerifySpace) Patcher() workbench.Patcher    { return s.patcher }
func (s *twoAttemptVerifySpace) Verifier() thinkstate.Verifier { return s }
func (s *twoAttemptVerifySpace) Verify(context.Context, workbench.CommandRunner) error {
	s.calls++
	if s.calls == 1 {
		return errors.New("attempt 1 test failed")
	}
	return nil
}
func (s *twoAttemptVerifySpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *twoAttemptVerifySpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestSubAgentRunner_KeepPrebuiltSandboxAndRetryRefreshesWorkbench(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &srMockChatEngine{}
	}, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-audit-turn",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	_ = service.InitializeChat(ctx, chatAddr)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-audit-turn",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "flow-" + flowID.String(), GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID}},
	}

	prebuilt := &tearDownTrackingSandbox{
		recordingCandidateSandbox: newRecordingCandidateSandbox(t.TempDir()),
	}
	_ = prebuilt.WriteFile(ctx, "docs/spec.md", []byte("Line v0\n"))

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: "### docs/spec.md\n<<<< SEARCH\nLine v0\n====\nLine v1\n>>>> REPLACE"},
			{Text: "### docs/spec.md\n<<<< SEARCH\nLine v1\n====\nLine v2\n>>>> REPLACE"},
		},
	}

	cfg := thinkstate.Config{Name: "concept"}
	cfg.ApplyDefaults()
	space := &twoAttemptVerifySpace{
		cfg:     cfg,
		patcher: generic.NewSearchReplacePatcher(""),
	}

	turnExec := turn.NewTurnExecutor(logger, client, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExec, nil, nil)

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession:          chatAddr,
		FlowAddress:          flowAddr,
		Space:                space,
		PrebuiltSandbox:      prebuilt,
		KeepPrebuiltSandbox:  true,
		DeferResolutionEvent: true,
		FlowContext:          flows.FlowContext{FlowID: "flow-" + flowID.String(), SpaceID: "golang"},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Update spec",
			TargetFiles: []string{"docs/spec.md"},
			RetryPrompt: "Fix: {{.ErrorTrace}}",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if res.Err != nil || !res.Passed {
		t.Fatalf("expected retry against refreshed sandbox Workbench to pass, err=%v passed=%v trace=%q", res.Err, res.Passed, res.Trace)
	}
	if prebuilt.tornDown {
		t.Errorf("expected SubAgentRunner NOT to tear down PrebuiltSandbox when KeepPrebuiltSandbox=true")
	}
	if got := string(prebuilt.files["docs/spec.md"]); !strings.Contains(got, "Line v2") {
		t.Errorf("expected docs/spec.md updated to Line v2 on Attempt 2, got %q", got)
	}
}

type cancelSpySandbox struct {
	srMockSandbox
	tornDown     bool
	tearDownCtxE error
	teardownFail error
}

func (s *cancelSpySandbox) TearDown(ctx context.Context) error {
	s.tornDown = true
	s.tearDownCtxE = ctx.Err()
	return s.teardownFail
}

func TestSubAgentRunner_PropagatesContextCancellationWithoutDeliveringAndLogsTeardownErrors(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &srMockChatEngine{}
	}, graphDB)
	svc := svcMgr.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-cancel-sub",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(context.Background(), chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-cancel-sub",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "flow-" + flowID.String(),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	cancelClient := &teScriptedStreamClient{
		fn: func(streamCtx context.Context, yield func(llm.StreamChunk, error) bool) {
			cancelRun()
			<-streamCtx.Done()
			yield(llm.StreamChunk{}, streamCtx.Err())
		},
	}

	sb := &cancelSpySandbox{teardownFail: errors.New("worktree busy")}
	turnExecutor := turn.NewTurnExecutor(logger, cancelClient, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, nil, nil)

	res := runner.Run(runCtx, turn.SubAgentRunRequest{
		ChatSession:     chatAddr,
		FlowAddress:     flowAddr,
		Space:           &srMockThinkSpace{},
		PrebuiltSandbox: sb,
		FlowContext:     flows.FlowContext{FlowID: flowAddr.SubGraph.Name, SpaceID: "golang"},
		Task:            flows.SubAgentTask{AgentID: "agent-1", Instruction: "Cancelled task"},
		AgentIndex:      1,
		ParentNodeID:    uuid.NewV7(),
	})

	if !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("expected SubAgentResult.Err to wrap context.Canceled, got: %v", res.Err)
	}
	if sb.delivered {
		t.Errorf("cancelled sub-agent must NOT deliver partial/empty sandbox for review")
	}
	if !sb.tornDown || sb.tearDownCtxE != nil {
		t.Errorf("expected TearDown called with live detached cleanup context, tornDown=%v ctxErr=%v", sb.tornDown, sb.tearDownCtxE)
	}
	if !strings.Contains(logBuf.String(), "failed to teardown sandbox") {
		t.Errorf("expected TearDown error to be logged, got:\n%s", logBuf.String())
	}
}

type concurrentSafeModelClient struct{}

func (c *concurrentSafeModelClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: "concurrent output"}, nil)
	}
}

type concurrentSafeChatEngine struct{}

func (m *concurrentSafeChatEngine) InitWorkbench(context.Context, string) error { return nil }
func (m *concurrentSafeChatEngine) Snapshot(context.Context, string, string) (string, error) {
	return "", nil
}
func (m *concurrentSafeChatEngine) PreviewCandidate(context.Context, string, string) error {
	return nil
}
func (m *concurrentSafeChatEngine) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "+ concurrent diff", nil
}
func (m *concurrentSafeChatEngine) Accept(context.Context, string, string, string) error { return nil }
func (m *concurrentSafeChatEngine) Reject(context.Context, string, string, string) error { return nil }
func (m *concurrentSafeChatEngine) SpawnCandidateSandbox(_ context.Context, _, candidateID string) (workbench.CandidateSandbox, error) {
	return &srMockSandbox{candidateID: candidateID}, nil
}

type threadSafeEmitter struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (e *threadSafeEmitter) Emit(_ string, event telemetry.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
}

func TestSubAgentRunner_ConcurrentRaceSafety(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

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
				Emitter:      &threadSafeEmitter{},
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
