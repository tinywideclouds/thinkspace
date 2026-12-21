package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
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

func (n *FlowNode) CompleteWithWarning(ctx context.Context, summary string, warningTrace string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusCompleted, summary, warningTrace, agents, nil, true, streamer)
}

func (n *FlowNode) Fail(ctx context.Context, summary string, errTrace string, agents []flows.AgentRecord, streamer GraphStreamer) error {
	return n.updateState(ctx, flows.FlowStatusFailed, summary, errTrace, agents, nil, true, streamer)
}

// SyncEpicPlan mirrors the latest ticked-off EpicGraphPlan checklist onto EventFlowLifecycle.MaterializedState
// while preserving any live execution status, progress summary, and diagnostic error already on the card.
func (n *FlowNode) SyncEpicPlan(ctx context.Context, plan *flows.EpicGraphPlan, streamer GraphStreamer) error {
	if plan == nil {
		return nil
	}
	if err := n.validate(); err != nil {
		return err
	}

	currentState, err := n.readCurrentState(ctx)
	if err != nil {
		return err
	}
	if currentState.Status == flows.FlowStatusUnspecified {
		currentState.Status = flows.FlowStatusRunning
	}
	if strings.TrimSpace(currentState.Summary) == "" {
		currentState.Summary = plan.Goal
	}
	currentState.EpicPlan = plan.Clone()

	return n.persistState(ctx, currentState, "", streamer)
}

func (n *FlowNode) validate() error {
	if n == nil || n.broadcaster == nil {
		return fmt.Errorf("flow node broadcaster is nil")
	}
	if n.parentAddress == nil {
		return fmt.Errorf("flow node parent subgraph address is nil")
	}
	if n.flowNodeID == uuid.Nil() {
		return fmt.Errorf("flow node ID is zero")
	}
	return nil
}

func (n *FlowNode) readCurrentState(ctx context.Context) (flows.FlowExecutionState, error) {
	var currentState flows.FlowExecutionState
	if n.broadcaster.graph != nil {
		nodes, err := n.broadcaster.graph.GetNodes(ctx, n.parentAddress, []string{n.flowNodeID.String()})
		if err != nil {
			return currentState, fmt.Errorf("reading flow node %s: %w", n.flowNodeID, err)
		}
		if len(nodes) > 0 && len(nodes[0].MaterializedState) > 0 {
			if unmarshalErr := json.Unmarshal(nodes[0].MaterializedState, &currentState); unmarshalErr != nil {
				return currentState, fmt.Errorf("unmarshaling flow execution state: %w", unmarshalErr)
			}
		}
	}
	return currentState, nil
}

func (n *FlowNode) persistState(
	ctx context.Context,
	state flows.FlowExecutionState,
	newContent string,
	streamer GraphStreamer,
) error {
	stateBytes, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshaling updated flow state: %w", err)
	}

	stateMut := thinkgraph.StateMutation{State: stateBytes}
	if newContent != "" {
		stateMut.Content = newContent
	}
	stateMut.TargetID = n.flowNodeID
	stateMut.Type = thinkgraph.MutationState
	stateMut.Timestamp = time.Now().UTC()

	if err := n.broadcaster.MutateAndStream(ctx, n.parentAddress, stateMut, n.flowNodeID, streamer); err != nil {
		return fmt.Errorf("updating flow node state: %w", err)
	}
	return nil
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
	if err := n.validate(); err != nil {
		return err
	}

	currentState, err := n.readCurrentState(ctx)
	if err != nil {
		return err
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

	newContent := ""
	if updateContent && summary != "" {
		newContent = summary
	}
	return n.persistState(ctx, currentState, newContent, streamer)
}
