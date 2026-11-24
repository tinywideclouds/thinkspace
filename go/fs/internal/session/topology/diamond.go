package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

var _ flows.TopologyObserver = (*DiamondObserver)(nil)

// DiamondObserver encapsulates the Diamond DAG graph topology across a parent SubGraph (e.g., main)
// and an isolated flow or epic SubGraph (flow-<uuid> / epic-<uuid>), owning all cross-subgraph
// parent_id / parent_0..N edges and EventFlowLifecycle node state updates.
type DiamondObserver struct {
	mu            sync.Mutex
	started       bool
	logger        *slog.Logger
	broadcaster   *Broadcaster
	parentAddress *thinkgraph.ChatAddress
	flowAddress   *thinkgraph.ChatAddress
	flowID        uuid.UUID
	lifecycleNode *FlowNode
	streamer      GraphStreamer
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

func (d *DiamondObserver) SetStreamer(streamer GraphStreamer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.streamer = streamer
}

func (d *DiamondObserver) defaultStreamer(override GraphStreamer) GraphStreamer {
	if override != nil {
		return override
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.streamer
}

func (d *DiamondObserver) IsStarted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.started
}

func (d *DiamondObserver) LifecycleNode() *FlowNode {
	return d.lifecycleNode
}

// OnFlowStarted implements flows.TopologyObserver.
func (d *DiamondObserver) OnFlowStarted(ctx context.Context, execCtx *flows.ExecutionContext) error {
	if execCtx == nil {
		return nil
	}
	return d.StartFlow(ctx, execCtx.TurnID, execCtx.FlowContext, d.defaultStreamer(nil))
}

// OnStepCompleted implements flows.TopologyObserver, syncing the live EpicGraphPlan checklist
// onto EventFlowLifecycle.MaterializedState as waves execute.
func (d *DiamondObserver) OnStepCompleted(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective, outcome flows.StepOutcome) error {
	if execCtx == nil || execCtx.State.EpicPlan == nil || !d.IsStarted() {
		return nil
	}
	return d.lifecycleNode.SyncEpicPlan(ctx, execCtx.State.EpicPlan, d.defaultStreamer(nil))
}

// OnFlowCompleted implements flows.TopologyObserver.
func (d *DiamondObserver) OnFlowCompleted(ctx context.Context, execCtx *flows.ExecutionContext, summary string) error {
	if !d.IsStarted() {
		return nil
	}
	if summary == "" {
		summary = "Flow completed."
	}
	return d.lifecycleNode.Complete(ctx, summary, nil, d.defaultStreamer(nil))
}

// OnFlowFailed implements flows.TopologyObserver.
func (d *DiamondObserver) OnFlowFailed(ctx context.Context, execCtx *flows.ExecutionContext, summary string, errTrace string) error {
	if !d.IsStarted() {
		return nil
	}
	if summary == "" {
		summary = "Flow terminated with error."
	}
	return d.lifecycleNode.Fail(ctx, summary, errTrace, nil, d.defaultStreamer(nil))
}

// StartFlow idempotently anchors the EventFlowLifecycle node on the parent SubGraph linked to turnID.
func (d *DiamondObserver) StartFlow(
	ctx context.Context,
	turnID uuid.UUID,
	flowContext flows.FlowContext,
	streamer GraphStreamer,
) error {
	if d.parentAddress == nil {
		return fmt.Errorf("parent subgraph address is nil")
	}

	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return nil
	}
	d.started = true
	d.mu.Unlock()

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

	return d.broadcaster.AppendAndStream(ctx, d.parentAddress, ev, d.defaultStreamer(streamer))
}

// RecordTask appends an agent EventPrompt node onto the flow/epic SubGraph linked to its causal parent(s).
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

	if len(task.ParentNodeIDs) == 1 && task.ParentNodeIDs[0] != uuid.Nil() {
		taskEvent.Edges["parent_id"] = task.ParentNodeIDs[0].String()
	} else if len(task.ParentNodeIDs) > 1 {
		for idx, pID := range task.ParentNodeIDs {
			if pID != uuid.Nil() {
				taskEvent.Edges[fmt.Sprintf("parent_%d", idx)] = pID.String()
			}
		}
	} else if parentNodeID != uuid.Nil() {
		taskEvent.Edges["parent_id"] = parentNodeID.String()
	}

	dataBytes, err := json.Marshal(task)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling sub-agent task data: %w", err)
	}
	taskEvent.Data = dataBytes

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, taskEvent, d.defaultStreamer(streamer)); err != nil {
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

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, retry, d.defaultStreamer(streamer)); err != nil {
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

	if err := d.broadcaster.AppendWithStateAndStream(ctx, d.flowAddress, joinEvent, stateBytes, d.defaultStreamer(streamer)); err != nil {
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
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, yieldEv, d.defaultStreamer(streamer)); err != nil {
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
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, stratEv, d.defaultStreamer(streamer)); err != nil {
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
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, yieldEv, d.defaultStreamer(streamer)); err != nil {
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
	resEvent := thinkgraph.NewEvent(thinkspace.EventCandidateResolution, fmt.Sprintf("Proposal %s. Reason: %s", statusStr, reason))
	if agentID != "" {
		resEvent.Metadata["agent_id"] = agentID
	}
	if resEvent.Edges == nil {
		resEvent.Edges = make(map[string]string)
	}
	if parentNodeID != uuid.Nil() {
		resEvent.Edges["parent_id"] = parentNodeID.String()
	}

	resPayload := thinkspace.CandidateResolution{
		CandidateID: candidateID,
		Accepted:    accepted,
		Reason:      reason,
	}
	resBytes, err := json.Marshal(resPayload)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling resolution payload: %w", err)
	}
	resEvent.Data = resBytes

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, resEvent, d.defaultStreamer(streamer)); err != nil {
		return uuid.Nil(), fmt.Errorf("appending candidate resolution event: %w", err)
	}
	return resEvent.ID, nil
}
