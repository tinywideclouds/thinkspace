package topology_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func setupDiamondTest(t *testing.T) (*topology.DiamondObserver, *thinkgraph.ChatAddress, *thinkgraph.ChatAddress, uuid.UUID, *topology.Broadcaster) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broadcaster, _, parentAddr := setupBroadcasterTest(t)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    parentAddr.ChatID,
		ProjectID: parentAddr.ProjectID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}

	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	return diamond, parentAddr, flowAddr, flowID, broadcaster
}

func TestDiamondObserver_StartFlowAndNilGuard(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	diamond, parentAddr, flowAddr, flowID, broadcaster := setupDiamondTest(t)

	if diamond.LifecycleNode() == nil {
		t.Fatalf("expected non-nil LifecycleNode()")
	}

	nilParentDiamond := topology.NewDiamondObserver(logger, broadcaster, nil, flowAddr, flowID)
	if err := nilParentDiamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{}, nil); err == nil {
		t.Errorf("expected StartFlow to error when parentAddress is nil")
	}

	turnID := uuid.NewV7()
	streamer := &mockGraphStreamer{}
	flowCtx := flows.FlowContext{
		FlowID:      flowAddr.SubGraph.Name,
		SpaceID:     parentAddr.ProjectID,
		FlowSummary: "Refactor session topology",
	}

	if err := diamond.StartFlow(ctx, turnID, flowCtx, streamer); err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}

	nodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("expected 1 flow lifecycle node in parent subgraph, got %d (err=%v)", len(nodes), err)
	}

	n := nodes[0]
	if n.ID != flowID || n.Type != flows.EventFlowLifecycle || n.Content != "Refactor session topology" {
		t.Errorf("unexpected lifecycle node fields: %+v", n)
	}
	if n.Edges["parent_id"] != turnID.String() {
		t.Errorf("expected parent_id edge %s, got %v", turnID, n.Edges)
	}

	var payload flows.FlowData
	if err := json.Unmarshal(n.Data, &payload); err != nil {
		t.Fatalf("unmarshal FlowData failed: %v", err)
	}
	if payload.FlowID != flowCtx.FlowID || payload.TaskID != parentAddr.ChatID || payload.TaskPrompt != flowCtx.FlowSummary {
		t.Errorf("unexpected FlowData payload: %+v", payload)
	}
}

func TestDiamondObserver_TaskAndRetryPromptsOnFlowSubGraph(t *testing.T) {
	ctx := context.Background()
	diamond, _, flowAddr, _, broadcaster := setupDiamondTest(t)
	streamer := &mockGraphStreamer{}

	turnID := uuid.NewV7()
	task := flows.SubAgentTask{
		AgentID:       "agent-2",
		ContextDigest: "Context summary",
		Instruction:   "Implement handler",
		TargetFiles:   []string{"src/handler.go"},
	}

	taskID, err := diamond.RecordTask(ctx, turnID, task, streamer)
	if err != nil {
		t.Fatalf("RecordTask failed: %v", err)
	}

	retryID, err := diamond.RecordRetryPrompt(ctx, "agent-2", taskID, "Fix missing return", streamer)
	if err != nil {
		t.Fatalf("RecordRetryPrompt failed: %v", err)
	}

	predA := uuid.NewV7()
	predB := uuid.NewV7()
	multiPredTask := flows.SubAgentTask{
		AgentID:       "wp-join",
		Instruction:   "Wire auth and metrics",
		ParentNodeIDs: []uuid.UUID{predA, predB},
	}
	multiID, err := diamond.RecordTask(ctx, turnID, multiPredTask, streamer)
	if err != nil {
		t.Fatalf("RecordTask(multiPred) failed: %v", err)
	}

	subNodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil || len(subNodes) != 3 {
		t.Fatalf("expected 3 nodes in flow subgraph, got %d (err=%v)", len(subNodes), err)
	}

	if subNodes[0].ID != taskID || subNodes[0].Metadata["agent_id"] != "agent-2" || subNodes[0].Edges["parent_id"] != turnID.String() {
		t.Errorf("unexpected task node: %+v", subNodes[0])
	}
	var decodedTask flows.SubAgentTask
	if err := json.Unmarshal(subNodes[0].Data, &decodedTask); err != nil || decodedTask.Instruction != "Implement handler" {
		t.Errorf("unexpected decoded task payload: %+v (err=%v)", decodedTask, err)
	}

	if subNodes[1].ID != retryID || subNodes[1].Metadata["agent_id"] != "agent-2" || subNodes[1].Edges["parent_id"] != taskID.String() {
		t.Errorf("unexpected retry prompt node: %+v", subNodes[1])
	}
	if subNodes[1].Content != "Fix missing return" {
		t.Errorf("expected retry prompt content 'Fix missing return', got %q", subNodes[1].Content)
	}

	if subNodes[2].ID != multiID || subNodes[2].Edges["parent_0"] != predA.String() || subNodes[2].Edges["parent_1"] != predB.String() {
		t.Errorf("expected multi-predecessor edges parent_0/parent_1, got %+v", subNodes[2].Edges)
	}
}

func TestDiamondObserver_OnStepCompletedSyncsEpicPlan(t *testing.T) {
	ctx := context.Background()
	diamond, parentAddr, flowAddr, flowID, broadcaster := setupDiamondTest(t)

	if err := diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      flowAddr.SubGraph.Name,
		FlowSummary: "Epic test",
	}, nil); err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}

	plan := &flows.EpicGraphPlan{
		Goal: "Build Epic",
		Packages: []flows.WorkPackage{
			{ID: "wp-1", Title: "Core", Instruction: "Do core", Status: flows.WorkPackageCompleted},
		},
	}

	err := diamond.OnStepCompleted(ctx, &flows.ExecutionContext{
		State: flows.FlowState{EpicPlan: plan},
	}, flows.FlowDirective{StepID: "wave_0"}, flows.StepOutcome{})
	if err != nil {
		t.Fatalf("OnStepCompleted failed: %v", err)
	}

	nodes, err := broadcaster.Graph().GetNodes(ctx, parentAddr, []string{flowID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}

	var execState flows.FlowExecutionState
	if err := json.Unmarshal(nodes[0].MaterializedState, &execState); err != nil {
		t.Fatalf("unmarshal MaterializedState failed: %v", err)
	}
	if execState.EpicPlan == nil || len(execState.EpicPlan.Packages) != 1 || execState.EpicPlan.Packages[0].Status != flows.WorkPackageCompleted {
		t.Errorf("expected synced EpicPlan in EventFlowLifecycle.MaterializedState, got %+v", execState.EpicPlan)
	}
}

func TestDiamondObserver_JoinAndParentGateNodes(t *testing.T) {
	ctx := context.Background()
	diamond, parentAddr, flowAddr, _, broadcaster := setupDiamondTest(t)
	streamer := &mockGraphStreamer{}

	leaf1 := uuid.NewV7()
	leaf2 := uuid.NewV7()

	joinState := flows.FlowExecutionState{
		Status:  flows.FlowStatusCompleted,
		Summary: "2 candidates ready",
	}
	joinID, err := diamond.JoinBranches(ctx, "2 candidates ready", joinState, []string{leaf1.String(), leaf2.String()}, streamer)
	if err != nil {
		t.Fatalf("JoinBranches failed: %v", err)
	}

	subNodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil || len(subNodes) != 1 {
		t.Fatalf("expected 1 join node in flow subgraph, got %d (err=%v)", len(subNodes), err)
	}
	if subNodes[0].ID != joinID || subNodes[0].Edges["parent_0"] != leaf1.String() || subNodes[0].Edges["parent_1"] != leaf2.String() {
		t.Errorf("unexpected join edges: %+v", subNodes[0].Edges)
	}

	optionsID, err := diamond.PromptStrategy(ctx, joinID, streamer, "candidate/cand-1", "cand-2")
	if err != nil {
		t.Fatalf("PromptStrategy failed: %v", err)
	}
	if err := diamond.RecordStrategyChoice(ctx, optionsID, flows.StrategyRefine, true, streamer); err != nil {
		t.Fatalf("RecordStrategyChoice failed: %v", err)
	}
	if err := diamond.PromptManualReview(ctx, joinID, streamer, "candidate/cand-1", "cand-2", "cand-1"); err != nil {
		t.Fatalf("PromptManualReview failed: %v", err)
	}

	parentNodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil || len(parentNodes) != 3 {
		t.Fatalf("expected 3 gate nodes in parent subgraph, got %d (err=%v)", len(parentNodes), err)
	}

	if parentNodes[0].ID != optionsID || parentNodes[0].Edges["parent_id"] != joinID.String() {
		t.Errorf("expected PromptStrategy to link cross-subgraph to joinID, got %+v", parentNodes[0])
	}
	if parentNodes[0].Metadata["gate_kind"] != string(flows.GateKindStrategy) ||
		parentNodes[0].Metadata["flow_id"] != flowAddr.SubGraph.Name ||
		parentNodes[0].Metadata["candidate_ids"] != "cand-1,cand-2" {
		t.Errorf("expected PromptStrategy gate metadata, got %+v", parentNodes[0].Metadata)
	}

	if parentNodes[1].Edges["parent_id"] != optionsID.String() || !strings.Contains(parentNodes[1].Content, "refine") {
		t.Errorf("expected RecordStrategyChoice to link to optionsID, got %+v", parentNodes[1])
	}

	if parentNodes[2].Edges["parent_id"] != joinID.String() || !strings.Contains(parentNodes[2].Content, "manual review") {
		t.Errorf("expected PromptManualReview to link to joinID, got %+v", parentNodes[2])
	}
	if parentNodes[2].Metadata["gate_kind"] != string(flows.GateKindCandidateReview) ||
		parentNodes[2].Metadata["flow_id"] != flowAddr.SubGraph.Name ||
		parentNodes[2].Metadata["candidate_ids"] != "cand-1,cand-2" {
		t.Errorf("expected deduplicated PromptManualReview gate metadata, got %+v", parentNodes[2].Metadata)
	}
}

func TestDiamondObserver_RecordCandidateOutcome_VerifiedSkippedAndFailedWithPointers(t *testing.T) {
	ctx := context.Background()
	diamond, _, flowAddr, _, broadcaster := setupDiamondTest(t)
	streamer := &mockGraphStreamer{}

	gen1 := uuid.NewV7()
	verifiedID, err := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
		AgentID:      "agent-1",
		ParentNodeID: gen1,
		CandidateID:  "cand-verified",
		PatchApplied: true,
		Passed:       true,
		BaseRef:      "main",
		Files: []thinkspace.FileChangeRef{
			{Path: "src/server.go", Status: "modified", Additions: 12, Deletions: 3},
		},
	}, streamer)
	if err != nil {
		t.Fatalf("RecordCandidateOutcome(verified) failed: %v", err)
	}

	gen2 := uuid.NewV7()
	failedID, err := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
		AgentID:      "agent-2",
		ParentNodeID: gen2,
		CandidateID:  "cand-broken",
		PatchApplied: true,
		Passed:       false,
		BaseRef:      "main",
		Files: []thinkspace.FileChangeRef{
			{Path: "src/broken.go", Status: "added", Additions: 18, Deletions: 0},
		},
		Reason: "[VERIFY] go build ./...: FAILED\nsrc/broken.go:9: undefined: missingVar",
	}, streamer)
	if err != nil {
		t.Fatalf("RecordCandidateOutcome(failed) failed: %v", err)
	}

	gen3 := uuid.NewV7()
	skippedID, err := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
		AgentID:             "agent-3",
		ParentNodeID:        gen3,
		CandidateID:         "cand-draft",
		PatchApplied:        true,
		Passed:              true,
		VerificationSkipped: true,
		BaseRef:             "main",
		Files: []thinkspace.FileChangeRef{
			{Path: "src/draft.ts", Status: "added", Additions: 25, Deletions: 0},
		},
	}, streamer)
	if err != nil {
		t.Fatalf("RecordCandidateOutcome(skipped) failed: %v", err)
	}

	subNodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil || len(subNodes) != 3 {
		t.Fatalf("expected 3 outcome nodes in flow subgraph, got %d (err=%v)", len(subNodes), err)
	}

	n1 := subNodes[0]
	if n1.ID != verifiedID || strings.Contains(n1.Content, "ACCEPTED") || !strings.Contains(n1.Content, "Candidate verified (1 file(s) changed)") {
		t.Errorf("expected non-misleading verified headline without 'ACCEPTED', got %q", n1.Content)
	}
	var out1 thinkspace.CandidateResolution
	if err := json.Unmarshal(n1.Data, &out1); err != nil {
		t.Fatalf("unmarshal verified outcome failed: %v", err)
	}
	if !out1.Passed ||
		out1.Accepted ||
		out1.VerificationStatus != thinkspace.VerificationVerified ||
		out1.ResolutionStatus != thinkspace.ResolutionPending ||
		out1.TargetRef != "candidate/cand-verified" ||
		len(out1.Files) != 1 {
		t.Errorf("unexpected verified outcome payload: %+v", out1)
	}

	n2 := subNodes[1]
	if n2.ID != failedID || !strings.Contains(n2.Content, "Candidate verification failed (1 file(s) changed)") {
		t.Errorf("expected verification failed headline with file count, got %q", n2.Content)
	}
	var out2 thinkspace.CandidateResolution
	if err := json.Unmarshal(n2.Data, &out2); err != nil {
		t.Fatalf("unmarshal failed outcome failed: %v", err)
	}
	if out2.Passed ||
		out2.Accepted ||
		out2.VerificationStatus != thinkspace.VerificationFailed ||
		out2.ResolutionStatus != thinkspace.ResolutionPending ||
		out2.TargetRef != "candidate/cand-broken" ||
		len(out2.Files) != 1 ||
		out2.Files[0].Path != "src/broken.go" {
		t.Errorf("expected failed candidate outcome to retain TargetRef and Files pointers for inspection, got %+v", out2)
	}

	n3 := subNodes[2]
	if n3.ID != skippedID || !strings.Contains(n3.Content, "verification skipped") {
		t.Errorf("expected draft/skipped headline, got %q", n3.Content)
	}
	var out3 thinkspace.CandidateResolution
	if err := json.Unmarshal(n3.Data, &out3); err != nil {
		t.Fatalf("unmarshal skipped outcome failed: %v", err)
	}
	if !out3.Passed ||
		out3.Accepted ||
		out3.VerificationStatus != thinkspace.VerificationSkipped ||
		out3.ResolutionStatus != thinkspace.ResolutionPending ||
		out3.TargetRef != "candidate/cand-draft" {
		t.Errorf("expected VerificationSkipped payload on draft candidate, got %+v", out3)
	}
}

func TestDiamondObserver_RecordCandidateResolution(t *testing.T) {
	ctx := context.Background()
	diamond, _, flowAddr, _, broadcaster := setupDiamondTest(t)
	streamer := &mockGraphStreamer{}

	genID := uuid.NewV7()
	acceptedID, err := diamond.RecordCandidateResolution(ctx, "agent-1", genID, "cand-1", true, "merged by user", streamer)
	if err != nil {
		t.Fatalf("RecordCandidateResolution(accepted) failed: %v", err)
	}

	rejectedID, err := diamond.RecordCandidateResolution(ctx, "", uuid.Nil(), "cand-2", false, "superseded", streamer)
	if err != nil {
		t.Fatalf("RecordCandidateResolution(rejected) failed: %v", err)
	}

	subNodes, err := broadcaster.Graph().GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil || len(subNodes) != 2 {
		t.Fatalf("expected 2 resolution nodes in flow subgraph, got %d (err=%v)", len(subNodes), err)
	}

	n1 := subNodes[0]
	if n1.ID != acceptedID || n1.Metadata["agent_id"] != "agent-1" || n1.Edges["parent_id"] != genID.String() {
		t.Errorf("unexpected accepted resolution node: %+v", n1)
	}
	var res1 thinkspace.CandidateResolution
	if err := json.Unmarshal(n1.Data, &res1); err != nil || !res1.Accepted || res1.ResolutionStatus != thinkspace.ResolutionAccepted || res1.TargetRef != "proposal-cand-1" {
		t.Errorf("unexpected accepted CandidateResolution payload: %+v (err=%v)", res1, err)
	}

	n2 := subNodes[1]
	if n2.ID != rejectedID || n2.Metadata["agent_id"] != "" || len(n2.Edges) != 0 {
		t.Errorf("expected empty agent_id and no parent_id edge when omitted, got %+v", n2)
	}
	var res2 thinkspace.CandidateResolution
	if err := json.Unmarshal(n2.Data, &res2); err != nil || res2.Accepted || res2.ResolutionStatus != thinkspace.ResolutionRejected || res2.TargetRef != "proposal-cand-2" {
		t.Errorf("unexpected rejected CandidateResolution payload: %+v (err=%v)", res2, err)
	}
}

func TestDiamondObserver_UTF8SafeOutcomeHeadlineAndStartFlowAtomicity(t *testing.T) {
	ctx := context.Background()
	diamond, _, flowAddr, _, broadcaster := setupDiamondTest(t)

	// 1. Cancelled StartFlow must NOT flip IsStarted() to true
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := diamond.StartFlow(cancelledCtx, uuid.NewV7(), flows.FlowContext{FlowID: "flow-x"}, nil); err != nil && diamond.IsStarted() {
		t.Fatalf("expected IsStarted() to remain false when StartFlow persistence fails")
	}

	// 2. Multi-byte UTF-8 diagnostic reason straddling byte 140 must produce valid UTF-8 node content
	cuneiformReason := "[VERIFY] " + strings.Repeat("𒀭𒂗𒆤𒆠", 50)
	nodeID, err := diamond.RecordCandidateOutcome(ctx, topology.CandidateOutcomeParams{
		AgentID:      "agent-1",
		ParentNodeID: uuid.NewV7(),
		CandidateID:  "cand-utf8",
		PatchApplied: true,
		Passed:       false,
		Reason:       cuneiformReason,
	}, nil)
	if err != nil {
		t.Fatalf("RecordCandidateOutcome failed: %v", err)
	}

	nodes, err := broadcaster.Graph().GetNodes(ctx, flowAddr, []string{nodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	if !utf8.ValidString(nodes[0].Content) || !strings.HasSuffix(nodes[0].Content, "...") {
		t.Errorf("expected valid UTF-8 truncated outcome headline, got %q", nodes[0].Content)
	}
}