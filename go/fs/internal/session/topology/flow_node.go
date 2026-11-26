package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// FlowNode manages materialized state transitions on an EventFlowLifecycle node within a parent SubGraph.
type FlowNode struct {
	logger        *slog.Logger
	broadcaster   *Broadcaster
	parentAddress *thinkgraph.ChatAddress
	flowNodeID    uuid.UUID
}

func NewFlowNode(
	logger *slog.Logger,
	broadcaster *Broadcaster,
	parentAddress *thinkgraph.ChatAddress,
	flowNodeID uuid.UUID,
) *FlowNode {
	return &FlowNode{
		logger:        logger,
		broadcaster:   broadcaster,
		parentAddress: parentAddress,
		flowNodeID:    flowNodeID,
	}
}

func (n *FlowNode) SetRunning(ctx context.Context, summary string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusRunning, summary, "", agents, nil, false, streamer)
}

func (n *FlowNode) Complete(ctx context.Context, summary string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusCompleted, summary, "", agents, nil, true, streamer)
}

// CompleteWithWarning marks the flow as completed while retaining diagnostic/verification failure
// details in Error so the UI can inspect why a stage or synthesis attempt failed even after fallback/acceptance.
func (n *FlowNode) CompleteWithWarning(ctx context.Context, summary string, warningTrace string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusCompleted, summary, warningTrace, agents, nil, true, streamer)
}

func (n *FlowNode) Fail(ctx context.Context, summary string, errTrace string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusFailed, summary, errTrace, agents, nil, true, streamer)
}

// SyncEpicPlan mirrors the latest ticked-off EpicGraphPlan checklist onto EventFlowLifecycle.MaterializedState.
func (n *FlowNode) SyncEpicPlan(ctx context.Context, plan *flows.EpicGraphPlan, streamer GraphStreamer) error {
	if plan == nil {
		return nil
	}
	return n.updateState(ctx, flows.FlowStatusRunning, plan.Goal, "", nil, plan.Clone(), false, streamer)
}

func (n *FlowNode) updateState(
	ctx context.Context,
	status flows.FlowStatus,
	summary string,
	errTrace string,
	agents []flows.AgentRecord,
	epicPlan *flows.EpicGraphPlan,
	updateContent bool,
	streamer GraphStreamer,
) error {
	if n == nil || n.broadcaster == nil {
		return fmt.Errorf("flow node broadcaster is nil")
	}
	if n.parentAddress == nil {
		return fmt.Errorf("flow node parent subgraph address is nil")
	}
	if n.flowNodeID == uuid.Nil() {
		return fmt.Errorf("flow node ID is zero")
	}

	var currentState flows.FlowExecutionState
	if n.broadcaster.graph != nil {
		nodes, err := n.broadcaster.graph.GetNodes(ctx, n.parentAddress, []string{n.flowNodeID.String()})
		if err != nil {
			return fmt.Errorf("reading flow node %s: %w", n.flowNodeID, err)
		}
		if len(nodes) > 0 && len(nodes[0].MaterializedState) > 0 {
			if unmarshalErr := json.Unmarshal(nodes[0].MaterializedState, &currentState); unmarshalErr != nil {
				return fmt.Errorf("unmarshaling flow execution state: %w", unmarshalErr)
			}
		}
	}

	currentState.Status = status
	currentState.Summary = summary
	currentState.Error = errTrace
	if agents != nil {
		currentState.Agents = agents
	}
	if epicPlan != nil {
		currentState.EpicPlan = epicPlan
	}

	stateBytes, err := json.Marshal(currentState)
	if err != nil {
		return fmt.Errorf("marshaling updated flow state: %w", err)
	}

	stateMut := thinkgraph.StateMutation{State: stateBytes}
	if updateContent && summary != "" {
		stateMut.Content = summary
	}
	stateMut.TargetID = n.flowNodeID
	stateMut.Type = thinkgraph.MutationState
	stateMut.Timestamp = time.Now().UTC()

	if err := n.broadcaster.MutateAndStream(ctx, n.parentAddress, stateMut, n.flowNodeID, streamer); err != nil {
		return fmt.Errorf("updating flow node state: %w", err)
	}
	return nil
}
