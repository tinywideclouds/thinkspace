package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// DiamondObserver encapsulates the Diamond DAG graph topology across a parent SubGraph (e.g., main)
// and an isolated flow SubGraph (flow-<uuid>), owning all cross-subgraph parent_id / parent_0..N edges
// and EventFlowLifecycle node state updates.
type DiamondObserver struct {
	logger        *slog.Logger
	broadcaster   *Broadcaster
	parentAddress *thinkgraph.ChatAddress
	flowAddress   *thinkgraph.ChatAddress
	flowID        uuid.UUID
	lifecycleNode *FlowNode
}

func NewDiamondObserver(
	logger *slog.Logger,
	broadcaster *Broadcaster,
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	flowID uuid.UUID,
) *DiamondObserver {
	return &DiamondObserver{
		logger:        logger,
		broadcaster:   broadcaster,
		parentAddress: parentAddress,
		flowAddress:   flowAddress,
		flowID:        flowID,
		lifecycleNode: NewFlowNode(logger, broadcaster, parentAddress, flowID),
	}
}

func (d *DiamondObserver) LifecycleNode() *FlowNode {
	return d.lifecycleNode
}

// StartFlow anchors the EventFlowLifecycle node on the parent SubGraph linked to turnID.
func (d *DiamondObserver) StartFlow(
	ctx context.Context,
	turnID uuid.UUID,
	flowContext flows.FlowContext,
	streamer GraphStreamer,
) error {
	if d.parentAddress == nil {
		return fmt.Errorf("parent subgraph address is nil")
	}

	ev := thinkgraph.NewEvent(flows.EventFlowLifecycle, flowContext.FlowSummary)
	ev.ID = d.flowID
	ev.Edges = map[string]string{"parent_id": turnID.String()}

	configPayload := flows.FlowData{
		FlowID:     flowContext.FlowID,
		TaskID:     d.parentAddress.ChatID,
		TaskPrompt: flowContext.FlowSummary,
	}
	dataBytes, err := json.Marshal(configPayload)
	if err != nil {
		return fmt.Errorf("marshaling flow config payload: %w", err)
	}
	ev.Data = dataBytes

	return d.broadcaster.AppendAndStream(ctx, d.parentAddress, ev, streamer)
}

// RecordTask appends an agent EventPrompt node onto the flow SubGraph linked to parentNodeID.
func (d *DiamondObserver) RecordTask(
	ctx context.Context,
	parentNodeID uuid.UUID,
	task flows.SubAgentTask,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	taskEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, task.Instruction)
	taskEvent.Metadata["agent_id"] = task.AgentID
	if taskEvent.Edges == nil {
		taskEvent.Edges = make(map[string]string)
	}
	taskEvent.Edges["parent_id"] = parentNodeID.String()

	dataBytes, err := json.Marshal(task)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling sub-agent task data: %w", err)
	}
	taskEvent.Data = dataBytes

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, taskEvent, streamer); err != nil {
		return uuid.Nil(), fmt.Errorf("appending agent task event: %w", err)
	}
	return taskEvent.ID, nil
}

// RecordRetryPrompt appends a retry EventPrompt node onto the flow SubGraph linked to parentNodeID.
func (d *DiamondObserver) RecordRetryPrompt(
	ctx context.Context,
	agentID string,
	parentNodeID uuid.UUID,
	promptContent string,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	retry := thinkgraph.NewEvent(thinkgraph.EventPrompt, promptContent)
	retry.Metadata["agent_id"] = agentID
	if retry.Edges == nil {
		retry.Edges = make(map[string]string)
	}
	retry.Edges["parent_id"] = parentNodeID.String()

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, retry, streamer); err != nil {
		return uuid.Nil(), fmt.Errorf("appending retry prompt event: %w", err)
	}
	return retry.ID, nil
}

// JoinBranches appends the diamond join node onto the flow SubGraph linking all leaf candidate nodes.
func (d *DiamondObserver) JoinBranches(
	ctx context.Context,
	summary string,
	statePayload flows.FlowExecutionState,
	leafEdgeIDs []string,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	joinEvent := thinkgraph.NewEvent(thinkgraph.EventSystem, summary)
	if joinEvent.Edges == nil {
		joinEvent.Edges = make(map[string]string)
	}
	for idx, edge := range leafEdgeIDs {
		joinEvent.Edges[fmt.Sprintf("parent_%d", idx)] = edge
	}
	joinEvent.Data = []byte(`{}`)

	stateBytes, err := json.Marshal(statePayload)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling join state payload: %w", err)
	}

	if err := d.broadcaster.AppendWithStateAndStream(ctx, d.flowAddress, joinEvent, stateBytes, streamer); err != nil {
		return uuid.Nil(), fmt.Errorf("appending flow join event: %w", err)
	}
	return joinEvent.ID, nil
}

// PromptStrategy appends the strategy-gate system event on the parent SubGraph linked to joinNodeID.
func (d *DiamondObserver) PromptStrategy(
	ctx context.Context,
	joinNodeID uuid.UUID,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	yieldEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "Awaiting delegation strategy selection...")
	yieldEv.Edges = map[string]string{"parent_id": joinNodeID.String()}
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, yieldEv, streamer); err != nil {
		return uuid.Nil(), fmt.Errorf("appending strategy request event: %w", err)
	}
	return yieldEv.ID, nil
}

// RecordStrategyChoice records the chosen strategy on the parent SubGraph linked to optionsNodeID.
func (d *DiamondObserver) RecordStrategyChoice(
	ctx context.Context,
	optionsNodeID uuid.UUID,
	strategy flows.FlowStrategy,
	autoAccept bool,
	streamer GraphStreamer,
) error {
	stratEv := thinkgraph.NewEvent(thinkgraph.EventSystem, fmt.Sprintf("Strategy selected: %s (auto_accept=%v)", strategy, autoAccept))
	stratEv.Edges = map[string]string{"parent_id": optionsNodeID.String()}
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, stratEv, streamer); err != nil {
		return fmt.Errorf("appending strategy choice event: %w", err)
	}
	return nil
}

// PromptManualReview records the manual review checkpoint on the parent SubGraph linked to joinNodeID.
func (d *DiamondObserver) PromptManualReview(
	ctx context.Context,
	joinNodeID uuid.UUID,
	streamer GraphStreamer,
) error {
	yieldEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "Awaiting manual review of candidate branches...")
	yieldEv.Edges = map[string]string{"parent_id": joinNodeID.String()}
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, yieldEv, streamer); err != nil {
		return fmt.Errorf("appending manual review request event: %w", err)
	}
	return nil
}

// RecordCandidateResolution appends an EventCandidateResolution node onto the flow SubGraph.
func (d *DiamondObserver) RecordCandidateResolution(
	ctx context.Context,
	agentID string,
	parentNodeID uuid.UUID,
	candidateID string,
	accepted bool,
	reason string,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	statusStr := "REJECTED"
	if accepted {
		statusStr = "ACCEPTED"
	}
	resEvent := thinkgraph.NewEvent(workspace.EventCandidateResolution, fmt.Sprintf("Proposal %s. Reason: %s", statusStr, reason))
	if agentID != "" {
		resEvent.Metadata["agent_id"] = agentID
	}
	if resEvent.Edges == nil {
		resEvent.Edges = make(map[string]string)
	}
	if parentNodeID != uuid.Nil() {
		resEvent.Edges["parent_id"] = parentNodeID.String()
	}

	resPayload := workspace.CandidateResolution{
		CandidateID: candidateID,
		Accepted:    accepted,
		Reason:      reason,
	}
	resBytes, err := json.Marshal(resPayload)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling resolution payload: %w", err)
	}
	resEvent.Data = resBytes

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, resEvent, streamer); err != nil {
		return uuid.Nil(), fmt.Errorf("appending candidate resolution event: %w", err)
	}
	return resEvent.ID, nil
}
