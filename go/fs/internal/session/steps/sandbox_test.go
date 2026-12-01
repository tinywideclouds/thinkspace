package steps_test

import (
	"context"
	"encoding/json"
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
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type sbMockEngine struct {
	mu          sync.Mutex
	diffsByCand map[string]string
}

func (e *sbMockEngine) InitWorkbench(ctx context.Context, baseBranch string) error { return nil }
func (e *sbMockEngine) Snapshot(ctx context.Context, baseBranch, msg string) (string, error) {
	return "", nil
}
func (e *sbMockEngine) PreviewCandidate(ctx context.Context, baseBranch, candidateID string) error {
	return nil
}
func (e *sbMockEngine) Accept(ctx context.Context, baseBranch, candidateID, reason string) error {
	return nil
}
func (e *sbMockEngine) Reject(ctx context.Context, baseBranch, candidateID, reason string) error {
	return nil
}
func (e *sbMockEngine) SpawnCandidateSandbox(ctx context.Context, baseBranch, candidateID string) (workbench.CandidateSandbox, error) {
	return &srMockSandbox{candidateID: candidateID}, nil
}
func (e *sbMockEngine) ReadCandidateDiff(ctx context.Context, baseBranch, candidateID string) (string, error) {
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

type sbAlwaysPassOrFailSpace struct {
	failAll bool
}

func (s *sbAlwaysPassOrFailSpace) Initialize(ctx context.Context, directory string) error { return nil }
func (s *sbAlwaysPassOrFailSpace) Config() thinkstate.Config                              { return thinkstate.Config{} }
func (s *sbAlwaysPassOrFailSpace) Patcher() workbench.Patcher                             { return &srMockPatcher{} }
func (s *sbAlwaysPassOrFailSpace) Verifier() thinkstate.Verifier                          { return s }
func (s *sbAlwaysPassOrFailSpace) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	if s.failAll {
		return errors.New("[VERIFY] go test ./...: FAILED\nsrc/handler.go:4: broken")
	}
	return nil
}
func (s *sbAlwaysPassOrFailSpace) Mapbook() thinkstate.Mapbook { return s }
func (s *sbAlwaysPassOrFailSpace) GenerateLayers(ctx context.Context, root string) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *sbAlwaysPassOrFailSpace) EnrichBundle(ctx context.Context, b *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspaceRoot string) error {
	return nil
}

type sbStaticModelClient struct {
	text string
}

func (c *sbStaticModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: c.text}, nil)
	}
}

func TestSandboxStep_SpawnsParallelWorkersJoinsDiamondAndStripsPersistedDiffs(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	engine := &sbMockEngine{}
	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return engine }, graphDB)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-sb",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	t.Run("PassingParallelBranchesKeepTransientDiffsOutOfLedgerAndApplyBranchInstructionOverrides", func(t *testing.T) {
		registry := config.NewRegistry()
		space := &sbAlwaysPassOrFailSpace{failAll: false}
		registry.RegisterThinkState("golang", space)
		registry.RegisterConfig("golang", space.Config())

		flowID := uuid.NewV7()
		flowAddr := &thinkgraph.ChatAddress{
			ChatID:    "chat-sb",
			ProjectID: "golang",
			SubGraph: thinkgraph.SubGraph{
				Name:    thinkgraph.FlowSubGraphName(flowID),
				GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
			},
		}

		client := &sbStaticModelClient{text: `{"thought":"never persist raw model json","patches":[]}`}
		turnExec := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		broadcaster := topology.NewBroadcasterFromService(logger, svc)
		subRunner := turn.NewSubAgentRunner(logger, svc, turnExec, assembler, broadcaster)
		tracker := candidate.NewCandidateTracker(svc, parentAddr)
		diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}
		gk := &spyGatekeeper{
			reviewDecision: gate.ContextApprovalDecision{
				Approved: true,
				BranchInstructions: map[string]string{
					"agent-1": "Overridden pre-flight instruction A",
				},
			},
		}

		step := steps.NewSandboxStep(logger, sess, registry, svc, assembler, subRunner, tracker, diamond, nil, gk)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			FlowAddress:   flowAddr,
			TurnID:        uuid.NewV7(),
			FlowContext:   flows.FlowContext{FlowID: flowAddr.SubGraph.Name, SpaceID: "golang", FlowSummary: "Parallel handlers"},
		}, flows.FlowDirective{
			StepID: "workers",
			Action: flows.ActionSpawnAgents,
			Tasks: []flows.SubAgentTask{
				{AgentID: "agent-1", Instruction: "Approach A"},
				{AgentID: "agent-2", Instruction: "Approach B"},
			},
		})
		if err != nil {
			t.Fatalf("SandboxStep.Execute failed: %v", err)
		}

		if len(out.Candidates) != 2 || len(out.AgentRecords) != 2 || out.JoinNodeID == uuid.Nil() {
			t.Fatalf("expected 2 candidates, 2 records, and non-nil JoinNodeID, got %+v", out)
		}
		if out.AgentRecords[0].Instruction != "Overridden pre-flight instruction A" {
			t.Errorf("expected BranchInstructions override on agent-1, got %q", out.AgentRecords[0].Instruction)
		}
		if !strings.Contains(out.AgentRecords[0].StateDelta, "NeverPersistThisRawDiffLine") {
			t.Errorf("expected transient StepOutcome.AgentRecords to retain StateDelta in memory")
		}

		parentNodes, err := graphDB.GetNodes(ctx, parentAddr, []string{flowID.String()})
		if err != nil || len(parentNodes) != 1 {
			t.Fatalf("GetNodes(flowID) failed: %v", err)
		}
		rawParentState := string(parentNodes[0].MaterializedState)
		if strings.Contains(rawParentState, "NeverPersistThisRawDiffLine") || strings.Contains(rawParentState, "never persist raw model json") {
			t.Errorf("raw diff or payload leaked into EventFlowLifecycle.MaterializedState: %s", rawParentState)
		}

		joinNodes, err := graphDB.GetNodes(ctx, flowAddr, []string{out.JoinNodeID.String()})
		if err != nil || len(joinNodes) != 1 {
			t.Fatalf("GetNodes(joinID) failed: %v", err)
		}
		var joinState flows.FlowExecutionState
		if err := json.Unmarshal(joinNodes[0].MaterializedState, &joinState); err != nil {
			t.Fatalf("unmarshal join MaterializedState failed: %v", err)
		}
		if len(joinState.Agents) != 2 || joinState.Agents[0].StateDelta != "" || len(joinState.Agents[0].Files) != 1 {
			t.Errorf("expected lean pointer manifest on join node, got %+v", joinState.Agents)
		}

		mutationsDir := filepath.Join(workspaceRoot, "golang", "chats", "chat-sb", "ledger", "mutations")
		entries, err := os.ReadDir(mutationsDir)
		if err != nil || len(entries) == 0 {
			t.Fatalf("expected ledger mutation files in %s, err=%v", mutationsDir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			b, readErr := os.ReadFile(filepath.Join(mutationsDir, entry.Name()))
			if readErr != nil {
				t.Fatalf("ReadFile(%s) failed: %v", entry.Name(), readErr)
			}
			if strings.Contains(string(b), "NeverPersistThisRawDiffLine") {
				t.Errorf("raw diff leaked into physical ledger mutation %s", entry.Name())
			}
		}
	})

	t.Run("SkipsWorkerContextReviewInsideEpicWaveWhileStillRecordingInspectableOutcomes", func(t *testing.T) {
		registry := config.NewRegistry()
		space := &sbAlwaysPassOrFailSpace{failAll: true}
		registry.RegisterThinkState("golang", space)
		registry.RegisterConfig("golang", space.Config())

		flowID := uuid.NewV7()
		flowAddr := &thinkgraph.ChatAddress{
			ChatID:    "chat-sb",
			ProjectID: "golang",
			SubGraph: thinkgraph.SubGraph{
				Name:    thinkgraph.FlowSubGraphName(flowID),
				GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
			},
		}

		client := &sbStaticModelClient{text: "broken attempt"}
		turnExec := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		broadcaster := topology.NewBroadcasterFromService(logger, svc)
		subRunner := turn.NewSubAgentRunner(logger, svc, turnExec, assembler, broadcaster)
		tracker := candidate.NewCandidateTracker(svc, parentAddr)
		diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}
		blockingGK := &spyGatekeeper{reviewDecision: gate.ContextApprovalDecision{Approved: false}}

		step := steps.NewSandboxStep(logger, sess, registry, svc, assembler, subRunner, tracker, diamond, nil, blockingGK)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			FlowAddress:   flowAddr,
			BaseBranch:    "candidate/epic-stage-123",
			TurnID:        uuid.NewV7(),
			FlowContext:   flows.FlowContext{FlowID: flowAddr.SubGraph.Name, SpaceID: "golang", FlowSummary: "Failing build"},
			State:         flows.FlowState{EpicPlan: &flows.EpicGraphPlan{Goal: "Epic"}},
		}, flows.FlowDirective{
			StepID: "workers-fail",
			Action: flows.ActionSpawnAgents,
			Tasks:  []flows.SubAgentTask{{AgentID: "agent-1", Instruction: "Broken code"}},
		})
		if err != nil {
			t.Fatalf("SandboxStep(failed verification) returned unexpected system error: %v", err)
		}
		if blockingGK.reviewCalled {
			t.Errorf("expected Epic wave execution not to block on worker context review gate")
		}
		if len(out.LeafNodeIDs) != 1 {
			t.Fatalf("expected 1 candidate outcome leaf node, got %d", len(out.LeafNodeIDs))
		}

		leafNodes, err := graphDB.GetNodes(ctx, flowAddr, []string{out.LeafNodeIDs[0].String()})
		if err != nil || len(leafNodes) != 1 {
			t.Fatalf("GetNodes(leafID) failed: %v", err)
		}
		var res thinkspace.CandidateResolution
		if err := json.Unmarshal(leafNodes[0].Data, &res); err != nil {
			t.Fatalf("unmarshal leaf CandidateResolution failed: %v", err)
		}
		if res.Passed || res.VerificationStatus != thinkspace.VerificationFailed || res.ResolutionStatus != thinkspace.ResolutionPending {
			t.Errorf("expected verify_failed + pending outcome, got %+v", res)
		}
		if res.TargetRef == "" || len(res.Files) != 1 || res.Files[0].Path != "src/handler.go" {
			t.Errorf("expected failed candidate node to retain TargetRef and Files pointers, got %+v", res)
		}
	})
}
