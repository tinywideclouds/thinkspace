package steps_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type failingPatcher struct{}

func (p *failingPatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	return errors.New("invalid patch syntax")
}
func (p *failingPatcher) SystemInstructions() string { return "" }

type failingPatchSpace struct {
	srMockThinkSpace
}

func (s *failingPatchSpace) Patcher() workbench.Patcher { return &failingPatcher{} }

type synthMockVersioner struct {
	*ctMockVersioner
	sandboxEngine *srMockChatEngine
}

func (v *synthMockVersioner) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return v.sandboxEngine.SpawnCandidateSandbox(ctx, chatID, candidateID)
}

func (v *synthMockVersioner) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return v.sandboxEngine.ReadCandidateDiff(ctx, chatID, candidateID)
}

func TestSynthesisStep_PatchFailureFallsBackToSurvivingCandidatesAndPreservesTrace(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	versioner := &ctMockVersioner{}
	combinedVersioner := &synthMockVersioner{
		ctMockVersioner: versioner,
		sandboxEngine:   &srMockChatEngine{},
	}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return combinedVersioner
	}, graphDB)
	svc := svcManager.GetService("golang")

	registry := config.NewRegistry()
	if loadErr := registry.LoadFS(fstest.MapFS{
		"fanout.yaml": &fstest.MapFile{
			Data: []byte(`
fanout:
  type: "flow"
  name: "FanOut"
  retry_prompt: "Retry: {{.ErrorTrace}}"
  review_prompt: "Review: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  refine_prompt: "Refine: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  synthesize_prompt: "Merge candidates"
  synthesis_review_prompt: "Review {{.CandidateID}}"
`),
		},
	}, "."); loadErr != nil {
		t.Fatalf("LoadFS failed: %v", loadErr)
	}
	space := &failingPatchSpace{}
	registry.RegisterThinkState("golang", space)
	registry.RegisterConfig("golang", space.Config())

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-fb",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-fb",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	client := &srMockModelClient{
		responses: []llm.StreamChunk{
			{Text: "bad attempt 1"},
			{Text: "bad attempt 2"},
		},
	}
	turnExecutor := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, assembler, broadcaster)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Synth fallback"}, nil)

	surviving := flows.Candidate{ID: "cand-worker-1", AgentID: "agent-1", Passed: true}
	tracker.RegisterCandidate(surviving)

	spy := &spyGatekeeper{
		reviewDecision:  gate.ContextApprovalDecision{Approved: true},
		selectedBranch:  "candidate/cand-worker-1",
		candidateAccept: true,
		candidateReason: "Picking surviving worker branch",
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	step := steps.NewSynthesisStep(logger, registry, svc, turnExecutor, sess, assembler, broadcaster, runner, tracker, diamond, nil, spy)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{surviving},
			AgentRecords: []flows.AgentRecord{
				{AgentID: "agent-1", CandidateID: "cand-worker-1", Passed: true},
			},
		},
	}, flows.FlowDirective{
		StepID: "synth",
		Action: flows.ActionSynthesize,
	})
	if err != nil {
		t.Fatalf("SynthesisStep.Execute failed: %v", err)
	}
	if !out.Resolved {
		t.Errorf("expected fallback resolution to mark outcome Resolved=true")
	}
	if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-worker-1" {
		t.Errorf("expected surviving worker candidate 'cand-worker-1' to be accepted, got %v", versioner.accepted)
	}

	parentNodes, err := graphDB.GetNodes(ctx, parentAddr, []string{flowID.String()})
	if err != nil || len(parentNodes) != 1 {
		t.Fatalf("GetNodes(flowID) failed: %v", err)
	}
	var state flows.FlowExecutionState
	if err := json.Unmarshal(parentNodes[0].MaterializedState, &state); err != nil {
		t.Fatalf("unmarshal MaterializedState failed: %v", err)
	}
	if !strings.Contains(state.Error, "invalid patch syntax") {
		t.Errorf("expected persisted FlowExecutionState.Error to retain synthesis patch failure reason, got %q", state.Error)
	}
	foundSynthAgent := false
	for _, ag := range state.Agents {
		if ag.AgentID == "synthesis" && strings.Contains(ag.VerificationTrace, "invalid patch syntax") {
			foundSynthAgent = true
		}
	}
	if !foundSynthAgent {
		t.Errorf("expected persisted FlowExecutionState.Agents to include failed synthesis AgentRecord with trace, got %+v", state.Agents)
	}
}

func TestSynthesisStep_VerificationFailureRosterSelectsSurvivingWorkerCandidate(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	versioner := &ctMockVersioner{}
	combinedVersioner := &synthMockVersioner{
		ctMockVersioner: versioner,
		sandboxEngine:   &srMockChatEngine{},
	}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return combinedVersioner
	}, graphDB)
	svc := svcManager.GetService("golang")

	registry := config.NewRegistry()
	if loadErr := registry.LoadFS(fstest.MapFS{
		"fanout.yaml": &fstest.MapFile{
			Data: []byte(`
fanout:
  type: "flow"
  name: "FanOut"
  retry_prompt: "Retry: {{.ErrorTrace}}"
  review_prompt: "Review: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  refine_prompt: "Refine: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  synthesize_prompt: "Merge candidates"
  synthesis_review_prompt: "Review {{.CandidateID}}"
`),
		},
	}, "."); loadErr != nil {
		t.Fatalf("LoadFS failed: %v", loadErr)
	}

	space := &srMockThinkSpace{
		errsToReturn: []error{
			errors.New("[VERIFY] go test ./...: FAILED attempt 1"),
			errors.New("[VERIFY] go test ./...: FAILED attempt 2"),
		},
	}
	registry.RegisterThinkState("golang", space)
	registry.RegisterConfig("golang", space.Config())

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-vfail",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-vfail",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: `{"thought":"Attempt 1","patches":[]}`},
			{Text: `{"thought":"Attempt 2","patches":[]}`},
			{Text: "Synthesis failed tests; review options."},
		},
	}
	turnExecutor := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, assembler, broadcaster)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Synth verify fail"}, nil)

	cand1 := flows.Candidate{ID: "cand-worker-1", AgentID: "agent-1", Passed: true, LeafNodeID: uuid.NewV7()}
	cand2 := flows.Candidate{ID: "cand-worker-2", AgentID: "agent-2", Passed: true, LeafNodeID: uuid.NewV7()}
	tracker.RegisterCandidate(cand1)
	tracker.RegisterCandidate(cand2)

	spy := &spyGatekeeper{
		reviewDecision:  gate.ContextApprovalDecision{Approved: true},
		selectedBranch:  "candidate/cand-worker-2",
		candidateAccept: true,
		candidateReason: "Synthesis broke tests; merging clean agent-2 branch instead",
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	step := steps.NewSynthesisStep(logger, registry, svc, turnExecutor, sess, assembler, broadcaster, runner, tracker, diamond, nil, spy)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{cand1, cand2},
			AgentRecords: []flows.AgentRecord{
				{AgentID: "agent-1", CandidateID: "cand-worker-1", Passed: true},
				{AgentID: "agent-2", CandidateID: "cand-worker-2", Passed: true},
			},
			AutoAccept: true,
		},
	}, flows.FlowDirective{
		StepID:     "synth",
		Action:     flows.ActionSynthesize,
		AutoAccept: true,
	})
	if err != nil {
		t.Fatalf("SynthesisStep(verify fail fallback) failed: %v", err)
	}
	if !out.Resolved || out.Synthesized == nil || out.Synthesized.ID != "cand-worker-2" {
		t.Fatalf("expected winner cand-worker-2 in StepOutcome.Synthesized, got %+v", out)
	}
	if len(spy.lastRoster) != 3 || !spy.lastRoster[0].IsSynthesis || spy.lastRoster[0].Passed {
		t.Errorf("expected 3-item roster starting with failed synthesis option, got %+v", spy.lastRoster)
	}
	if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-worker-2" {
		t.Errorf("expected only cand-worker-2 accepted in versioner, got %v", versioner.accepted)
	}
	synthCandID := "chat-synth-vfail-" + flowAddr.SubGraph.Name + "-synthesis"
	if _, rejectedSynth := versioner.rejected[synthCandID]; !rejectedSynth {
		t.Errorf("expected failed synthesis branch %q to be cleaned up/rejected, got %+v", synthCandID, versioner.rejected)
	}
	if _, rejectedW1 := versioner.rejected["cand-worker-1"]; !rejectedW1 {
		t.Errorf("expected unchosen worker branch cand-worker-1 to be rejected, got %+v", versioner.rejected)
	}
}

func TestSynthesisStep_AutoAcceptRecordsOutcomePointersAndStripsDiffsFromLifecycleNode(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	versioner := &ctMockVersioner{}
	sbEngine := &srMockChatEngine{
		diffOutput: strings.Join([]string{
			"diff --git a/src/merged.go b/src/merged.go",
			"new file mode 100644",
			"--- /dev/null",
			"+++ b/src/merged.go",
			"@@ -0,0 +1,2 @@",
			"+package merged",
			"+funcSynthSecretDiffLine() {}",
		}, "\n"),
	}
	combinedVersioner := &synthMockVersioner{
		ctMockVersioner: versioner,
		sandboxEngine:   sbEngine,
	}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return combinedVersioner
	}, graphDB)
	svc := svcManager.GetService("golang")

	registry := config.NewRegistry()
	if loadErr := registry.LoadFS(fstest.MapFS{
		"fanout.yaml": &fstest.MapFile{
			Data: []byte(`
fanout:
  type: "flow"
  name: "FanOut"
  retry_prompt: "Retry: {{.ErrorTrace}}"
  review_prompt: "Review: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  refine_prompt: "Refine: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  synthesize_prompt: "Merge candidates"
  synthesis_review_prompt: "Review {{.CandidateID}}"
`),
		},
	}, "."); loadErr != nil {
		t.Fatalf("LoadFS failed: %v", loadErr)
	}
	space := &srMockThinkSpace{}
	registry.RegisterThinkState("golang", space)
	registry.RegisterConfig("golang", space.Config())

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-ok",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-ok",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: `{"thought":"Merged best parts","patches":[]}`},
			{Text: "Synthesis summary for user."},
		},
	}
	turnExecutor := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, assembler, broadcaster)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Synth ok"}, nil)

	cand1 := flows.Candidate{ID: "cand-w1", AgentID: "agent-1", Passed: true}
	tracker.RegisterCandidate(cand1)

	spy := &spyGatekeeper{
		reviewDecision: gate.ContextApprovalDecision{Approved: false}, // Must not block synthesis after user chose Refine!
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	step := steps.NewSynthesisStep(logger, registry, svc, turnExecutor, sess, assembler, broadcaster, runner, tracker, diamond, nil, spy)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{cand1},
			AgentRecords: []flows.AgentRecord{
				{AgentID: "agent-1", CandidateID: "cand-w1", Passed: true, StateDelta: "worker raw diff"},
			},
			AutoAccept: true,
		},
	}, flows.FlowDirective{
		StepID:     "synth",
		Action:     flows.ActionSynthesize,
		AutoAccept: true,
	})
	if err != nil {
		t.Fatalf("SynthesisStep(AutoAccept) failed: %v", err)
	}
	if spy.reviewCalled {
		t.Errorf("expected SynthesisStep not to trigger redundant worker ReviewContext gate")
	}
	if !out.Resolved || out.Synthesized == nil {
		t.Fatalf("expected resolved synthesized candidate, got %+v", out)
	}

	subNodes, err := graphDB.GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}
	var outcomes []thinkspace.CandidateResolution
	for _, n := range subNodes {
		if n.Type == thinkspace.EventCandidateResolution {
			var cr thinkspace.CandidateResolution
			if err := json.Unmarshal(n.Data, &cr); err == nil {
				outcomes = append(outcomes, cr)
			}
		}
	}
	if len(outcomes) != 2 {
		t.Fatalf("expected 2 EventCandidateResolution nodes (outcome + resolution), got %+v", outcomes)
	}
	if outcomes[0].VerificationStatus != thinkspace.VerificationVerified ||
		outcomes[0].ResolutionStatus != thinkspace.ResolutionPending ||
		len(outcomes[0].Files) != 1 ||
		outcomes[0].Files[0].Path != "src/merged.go" {
		t.Errorf("expected first node to be verified outcome with file pointers, got %+v", outcomes[0])
	}
	if !outcomes[1].Accepted || outcomes[1].ResolutionStatus != thinkspace.ResolutionAccepted {
		t.Errorf("expected second node to be accepted proposal resolution, got %+v", outcomes[1])
	}

	parentNodes, err := graphDB.GetNodes(ctx, parentAddr, []string{flowID.String()})
	if err != nil || len(parentNodes) != 1 {
		t.Fatalf("GetNodes(flowID) failed: %v", err)
	}
	rawMat := string(parentNodes[0].MaterializedState)
	if strings.Contains(rawMat, "funcSynthSecretDiffLine") || strings.Contains(rawMat, "worker raw diff") {
		t.Errorf("expected raw diffs stripped from synthesis LifecycleNode MaterializedState, got: %s", rawMat)
	}
}

func TestSynthesisStep_ZeroTokenAdoptFilesAcrossCandidatesOnGoGitEngine(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcManager.GetService("golang")

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-adopt",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	wbDir := svc.WorkbenchDirectory("golang")
	if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	goModContent := strings.Join([]string{
		"module example.com/synthadopt",
		"",
		"go 1.24",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(goModContent), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, parentAddr, "seed go.mod"); err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	cfg := thinkstate.Config{
		Name: "golang",
		Toolchain: thinkstate.ToolchainConfig{
			MarkerFiles: []string{"go.mod"},
			Verify:      []string{"go build ./...", "go test ./..."},
		},
		Roles: thinkstate.RolesConfig{
			Manager:   thinkstate.ManagerConfig{Family: "gemini", Model: "gemini-4-carbon", Thinking: "high"},
			Worker:    thinkstate.WorkerConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "medium", PatchFormat: "ast_json"},
			Synthesis: thinkstate.RoleConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "high"},
		},
	}
	cfg.ApplyDefaults()
	goSpace := golang.New(cfg)
	registry.RegisterThinkState("golang", goSpace)
	registry.RegisterConfig("golang", cfg)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-synth-adopt",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	addGoSrc := strings.Join([]string{
		"package mathutil",
		"",
		"func Add(a, b int) int { return a + b }",
		"",
	}, "\n")
	addTestGoSrc := strings.Join([]string{
		"package mathutil_test",
		"",
		"import (",
		`	"testing"`,
		`	"example.com/synthadopt/mathutil"`,
		")",
		"",
		"func TestAdd(t *testing.T) {",
		"	if mathutil.Add(2, 3) != 5 {",
		`		t.Fatal("unexpected sum")`,
		"	}",
		"}",
		"",
	}, "\n")

	cand1 := flows.Candidate{
		ID:      "cand-math-impl",
		AgentID: "agent-1",
		Passed:  true,
		Files: map[string]string{
			"src/mathutil/add.go": addGoSrc,
		},
	}
	cand2 := flows.Candidate{
		ID:      "cand-math-tests",
		AgentID: "agent-2",
		Passed:  true,
		Files: map[string]string{
			"src/mathutil/add_test.go": addTestGoSrc,
		},
	}

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: `{
				"thought": "Both candidates are clean and complementary; adopting add.go from cand-math-impl and add_test.go from cand-math-tests without rewriting.",
				"adopt_files": [
					{ "candidate_id": "cand-math-impl", "paths": ["src/mathutil/add.go"] },
					{ "candidate_id": "cand-math-tests", "paths": ["*"] }
				],
				"patches": []
			}`},
			{Text: "Adopted implementation from agent-1 and unit tests from agent-2 cleanly."},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, assembler, broadcaster)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	tracker.RegisterCandidate(cand1)
	tracker.RegisterCandidate(cand2)

	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Zero-token synthesis"}, nil)

	spy := &spyGatekeeper{reviewDecision: gate.ContextApprovalDecision{Approved: true}}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	step := steps.NewSynthesisStep(logger, registry, svc, turnExecutor, sess, assembler, broadcaster, runner, tracker, diamond, nil, spy)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{cand1, cand2},
			AgentRecords: []flows.AgentRecord{
				{AgentID: "agent-1", CandidateID: "cand-math-impl", Passed: true},
				{AgentID: "agent-2", CandidateID: "cand-math-tests", Passed: true},
			},
			AutoAccept: true,
		},
	}, flows.FlowDirective{
		StepID:     "synth",
		Action:     flows.ActionSynthesize,
		AutoAccept: true,
	})
	if err != nil {
		t.Fatalf("SynthesisStep(zero-token adopt_files) failed: %v", err)
	}
	if !out.Resolved || out.Synthesized == nil || !out.Synthesized.Passed {
		t.Fatalf("expected verified synthesized candidate via adopt_files, got %+v", out)
	}
	if client.capturedSpecs[0].Thinking != "high" || client.capturedSpecs[0].Name != "gemini-4-hydrogen" {
		t.Errorf("expected synthesis step to invoke synthesis role spec gemini-4-hydrogen (high), got %+v", client.capturedSpecs[0])
	}

	if _, err := os.Stat(filepath.Join(wbDir, "src", "mathutil", "add.go")); err != nil {
		t.Errorf("expected adopted src/mathutil/add.go on main branch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "mathutil", "add_test.go")); err != nil {
		t.Errorf("expected adopted src/mathutil/add_test.go on main branch: %v", err)
	}
}
