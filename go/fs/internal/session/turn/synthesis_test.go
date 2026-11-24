package turn_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"testing/fstest"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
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

func TestSynthesisStep_PatchFailureFallsBackToSurvivingCandidates(t *testing.T) {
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
	assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	runner := turn.NewSubAgentRunner(logger, svc, turnExecutor, assembler, broadcaster)
	tracker := turn.NewCandidateTracker(svc, parentAddr)
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name, FlowSummary: "Synth fallback"}, nil)

	surviving := flows.Candidate{ID: "cand-worker-1", AgentID: "agent-1", Passed: true}
	tracker.RegisterCandidate(surviving)

	spy := &spyGatekeeper{
		reviewDecision:  turn.ContextApprovalDecision{Approved: true},
		candidateAccept: true,
		candidateReason: "Picking surviving worker branch",
	}
	sess := &stubSessionState{thinkState: "golang", branch: "main"}

	step := turn.NewSynthesisStep(logger, registry, svc, turnExecutor, sess, assembler, broadcaster, runner, tracker, diamond, nil, spy)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State:         flows.FlowState{Candidates: []flows.Candidate{surviving}},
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
}
