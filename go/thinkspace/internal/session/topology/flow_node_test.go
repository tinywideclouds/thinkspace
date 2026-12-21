package topology_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestFlowNode_StateTransitionsAndContentPreservation(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broadcaster, graphDB, parentAddr := setupBroadcasterTest(t)

	flowNodeID := uuid.NewV7()
	initialEv := thinkgraph.NewEvent(flows.EventFlowLifecycle, "Original flow intention")
	initialEv.ID = flowNodeID
	if err := broadcaster.AppendAndStream(ctx, parentAddr, initialEv, nil); err != nil {
		t.Fatalf("failed seeding EventFlowLifecycle node: %v", err)
	}

	flowNode := topology.NewFlowNode(logger, broadcaster, parentAddr, flowNodeID)
	streamer := &mockGraphStreamer{}

	agents := []flows.AgentRecord{
		{AgentID: "agent-1", Instruction: "Draft solution", Passed: true},
	}

	if err := flowNode.SetRunning(ctx, "Agents executing...", agents, streamer); err != nil {
		t.Fatalf("SetRunning failed: %v", err)
	}

	// SyncEpicPlan must preserve live progress Summary ("Agents executing...") instead of clobbering with Goal
	plan := &flows.EpicGraphPlan{
		Goal: "Overarching Epic Goal",
		Packages: []flows.WorkPackage{
			{ID: "wp-1", Title: "Core", Instruction: "Write core", Status: flows.WorkPackageRunning},
		},
	}
	if err := flowNode.SyncEpicPlan(ctx, plan, streamer); err != nil {
		t.Fatalf("SyncEpicPlan failed: %v", err)
	}

	nodes, err := graphDB.GetNodes(ctx, parentAddr, []string{flowNodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v (len=%d)", err, len(nodes))
	}
	if nodes[0].Content != "Original flow intention" {
		t.Errorf("expected SetRunning/SyncEpicPlan to preserve original Content, got %q", nodes[0].Content)
	}

	var state flows.FlowExecutionState
	if err := json.Unmarshal(nodes[0].MaterializedState, &state); err != nil {
		t.Fatalf("unmarshal state failed: %v", err)
	}
	if state.Status != flows.FlowStatusRunning || state.Summary != "Agents executing..." || len(state.Agents) != 1 || state.EpicPlan == nil {
		t.Errorf("expected SyncEpicPlan to preserve running summary & agents while attaching EpicPlan, got %+v", state)
	}

	if err := flowNode.Complete(ctx, "Flow completed cleanly.", nil, streamer); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}

	nodes, err = graphDB.GetNodes(ctx, parentAddr, []string{flowNodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	if nodes[0].Content != "Flow completed cleanly." {
		t.Errorf("expected Complete to update Content, got %q", nodes[0].Content)
	}
	if err := json.Unmarshal(nodes[0].MaterializedState, &state); err != nil {
		t.Fatalf("unmarshal state failed: %v", err)
	}
	if state.Status != flows.FlowStatusCompleted || len(state.Agents) != 1 || state.Agents[0].AgentID != "agent-1" {
		t.Errorf("expected Complete with nil agents to retain existing agent records, got %+v", state)
	}

	if err := flowNode.CompleteWithWarning(ctx, "Accepted with failed synthesis.", "Patch Error: syntax", nil, streamer); err != nil {
		t.Fatalf("CompleteWithWarning failed: %v", err)
	}
	nodes, err = graphDB.GetNodes(ctx, parentAddr, []string{flowNodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	if err := json.Unmarshal(nodes[0].MaterializedState, &state); err != nil {
		t.Fatalf("unmarshal state failed: %v", err)
	}
	if state.Status != flows.FlowStatusCompleted || state.Error != "Patch Error: syntax" {
		t.Errorf("expected CompleteWithWarning to preserve warning trace on COMPLETED state, got %+v", state)
	}

	if err := flowNode.Fail(ctx, "Verification failed.", "exit status 1", nil, streamer); err != nil {
		t.Fatalf("Fail failed: %v", err)
	}

	nodes, err = graphDB.GetNodes(ctx, parentAddr, []string{flowNodeID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	if nodes[0].Content != "Verification failed." {
		t.Errorf("expected Fail to update Content, got %q", nodes[0].Content)
	}
	if err := json.Unmarshal(nodes[0].MaterializedState, &state); err != nil {
		t.Fatalf("unmarshal state failed: %v", err)
	}
	if state.Status != flows.FlowStatusFailed || state.Error != "exit status 1" {
		t.Errorf("expected failed state with error trace, got %+v", state)
	}

	if len(streamer.records) != 5 {
		t.Errorf("expected 5 streamed updates, got %d", len(streamer.records))
	}
}

func TestFlowNode_ValidationErrors(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broadcaster, _, parentAddr := setupBroadcasterTest(t)

	var nilNode *topology.FlowNode
	if err := nilNode.SetRunning(ctx, "x", nil, nil); err == nil {
		t.Errorf("expected error on nil FlowNode")
	}

	nilBroadcasterNode := topology.NewFlowNode(logger, nil, parentAddr, uuid.NewV7())
	if err := nilBroadcasterNode.Complete(ctx, "x", nil, nil); err == nil {
		t.Errorf("expected error when broadcaster is nil")
	}

	nilAddrNode := topology.NewFlowNode(logger, broadcaster, nil, uuid.NewV7())
	if err := nilAddrNode.Fail(ctx, "x", "err", nil, nil); err == nil {
		t.Errorf("expected error when parentAddress is nil")
	}

	zeroIDNode := topology.NewFlowNode(logger, broadcaster, parentAddr, uuid.Nil())
	if err := zeroIDNode.SetRunning(ctx, "x", nil, nil); err == nil {
		t.Errorf("expected error when flowNodeID is zero")
	}

	missingTargetNode := topology.NewFlowNode(logger, broadcaster, parentAddr, uuid.NewV7())
	if err := missingTargetNode.Complete(ctx, "x", nil, nil); err == nil {
		t.Errorf("expected error when target node does not exist in graph")
	}
}
