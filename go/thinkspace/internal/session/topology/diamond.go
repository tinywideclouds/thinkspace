package topology

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

var _ flows.TopologyObserver = (*DiamondObserver)(nil)

// CandidateOutcomeParams describes the verification outcome and lightweight VCS file pointers
// for a candidate branch produced by a worker or synthesis sub-agent.
type CandidateOutcomeParams struct {
	AgentID             string
	ParentNodeID        uuid.UUID
	CandidateID         string
	PatchApplied        bool
	Passed              bool
	VerificationSkipped bool
	BaseRef             string
	TargetRef           string
	Files               []thinkspace.FileChangeRef
	Reason              string
}

// DiamondObserver encapsulates the Diamond DAG graph topology across a parent SubGraph (e.g., main)
// and an isolated flow or epic SubGraph (flow-<uuid> / epic-<uuid>), owning all cross-subgraph
// parent_id / parent_0..N edges and EventFlowLifecycle node state updates.
type DiamondObserver struct {
	mu                 sync.Mutex
	started            bool
	suppressCompletion bool
	logger             *slog.Logger
	broadcaster        *Broadcaster
	parentAddress      *thinkgraph.ChatAddress
	flowAddress        *thinkgraph.ChatAddress
	flowID             uuid.UUID
	lifecycleNode      *FlowNode
	streamer           GraphStreamer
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

func (d *DiamondObserver) Broadcaster() *Broadcaster {
	if d == nil {
		return nil
	}
	return d.broadcaster
}

func (d *DiamondObserver) SetStreamer(streamer GraphStreamer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.streamer = streamer
}

// SetSuppressCompletion prevents OnFlowCompleted from marking the parent EventFlowLifecycle
// node completed prematurely while SubFlowStep transitions from staged Epic waves to final main-branch resolution.
func (d *DiamondObserver) SetSuppressCompletion(suppress bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.suppressCompletion = suppress
}

func (d *DiamondObserver) isCompletionSuppressed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.suppressCompletion
}

func (d *DiamondObserver) defaultStreamer(override GraphStreamer) GraphStreamer {
	if override != nil {
		return override
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.streamer
}

func (d *DiamondObserver) flowSubGraphName() string {
	if d.flowAddress != nil && strings.TrimSpace(d.flowAddress.SubGraph.Name) != "" {
		return strings.TrimSpace(d.flowAddress.SubGraph.Name)
	}
	if d.flowID != uuid.Nil() {
		return thinkgraph.FlowSubGraphName(d.flowID)
	}
	return ""
}

func normalizeGateCandidateIDs(rawIDs []string) string {
	if len(rawIDs) == 0 {
		return ""
	}
	seen := make(map[string]bool, len(rawIDs))
	cleaned := make([]string, 0, len(rawIDs))
	for _, raw := range rawIDs {
		id := strings.TrimSpace(raw)
		id = strings.TrimPrefix(id, "refs/heads/")
		id = strings.TrimPrefix(id, "refs/tags/")
		id = strings.TrimPrefix(id, "candidate/")
		id = strings.TrimPrefix(id, "proposal-")
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cleaned = append(cleaned, id)
	}
	return strings.Join(cleaned, ",")
}

func (d *DiamondObserver) IsStarted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.started
}

// MarkAlreadyStarted marks the EventFlowLifecycle anchor as already persisted on parentAddress
// so resuming an interrupted flow updates the existing lifecycle node in-place without re-appending it.
func (d *DiamondObserver) MarkAlreadyStarted() {
	d.mu.Lock()
	d.started = true
	d.mu.Unlock()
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
	if !d.IsStarted() || d.isCompletionSuppressed() {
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
	effectiveStreamer := d.streamer
	if streamer != nil {
		effectiveStreamer = streamer
	}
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

	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, ev, effectiveStreamer); err != nil {
		return err
	}

	d.mu.Lock()
	d.started = true
	d.mu.Unlock()
	return nil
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

// PromptStrategy appends the strategy-gate system event on the parent SubGraph linked to joinNodeID,
// stamping durable gate metadata (gate_kind, flow_id, candidate_ids) for UI inspection and restart recovery.
func (d *DiamondObserver) PromptStrategy(
	ctx context.Context,
	joinNodeID uuid.UUID,
	streamer GraphStreamer,
	candidateIDs ...string,
) (uuid.UUID, error) {
	yieldEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "Awaiting delegation strategy selection...")
	yieldEv.Edges = map[string]string{"parent_id": joinNodeID.String()}
	yieldEv.Metadata["gate_kind"] = string(flows.GateKindStrategy)
	if flowName := d.flowSubGraphName(); flowName != "" {
		yieldEv.Metadata["flow_id"] = flowName
	}
	if joined := normalizeGateCandidateIDs(candidateIDs); joined != "" {
		yieldEv.Metadata["candidate_ids"] = joined
	}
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
	if flowName := d.flowSubGraphName(); flowName != "" {
		stratEv.Metadata["flow_id"] = flowName
	}
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, stratEv, d.defaultStreamer(streamer)); err != nil {
		return fmt.Errorf("appending strategy choice event: %w", err)
	}
	return nil
}

// PromptManualReview records the manual review checkpoint on the parent SubGraph linked to joinNodeID,
// stamping durable gate metadata (gate_kind, flow_id, candidate_ids) for UI inspection and restart recovery.
func (d *DiamondObserver) PromptManualReview(
	ctx context.Context,
	joinNodeID uuid.UUID,
	streamer GraphStreamer,
	candidateIDs ...string,
) error {
	yieldEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "Awaiting manual review of candidate branches...")
	yieldEv.Edges = map[string]string{"parent_id": joinNodeID.String()}
	yieldEv.Metadata["gate_kind"] = string(flows.GateKindCandidateReview)
	if flowName := d.flowSubGraphName(); flowName != "" {
		yieldEv.Metadata["flow_id"] = flowName
	}
	if joined := normalizeGateCandidateIDs(candidateIDs); joined != "" {
		yieldEv.Metadata["candidate_ids"] = joined
	}
	if err := d.broadcaster.AppendAndStream(ctx, d.parentAddress, yieldEv, d.defaultStreamer(streamer)); err != nil {
		return fmt.Errorf("appending manual review request event: %w", err)
	}
	return nil
}

func firstSummaryLine(raw string) string {
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			runes := []rune(trimmed)
			if len(runes) > 140 {
				return string(runes[:140]) + "..."
			}
			return trimmed
		}
	}
	return ""
}

// RecordCandidateOutcome appends an EventCandidateResolution node representing a sub-agent's
// verification outcome (verified, verify_skipped, verify_failed, or no_changes) with lightweight VCS file pointers,
// leaving ResolutionStatus as "pending" and Accepted as false until user/flow resolution.
func (d *DiamondObserver) RecordCandidateOutcome(
	ctx context.Context,
	params CandidateOutcomeParams,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	trimmedID := strings.TrimPrefix(strings.TrimSpace(params.CandidateID), "candidate/")
	baseRef := strings.TrimSpace(params.BaseRef)
	if baseRef == "" {
		baseRef = "main"
	}

	targetRef := strings.TrimSpace(params.TargetRef)
	hasChanges := params.PatchApplied || len(params.Files) > 0
	if targetRef == "" && hasChanges && trimmedID != "" {
		targetRef = "candidate/" + trimmedID
	}

	var verStatus string
	var headline string
	switch {
	case !hasChanges && params.Passed:
		verStatus = thinkspace.VerificationNoChanges
		headline = "Candidate completed (no file changes)"
	case !hasChanges && !params.Passed:
		verStatus = thinkspace.VerificationFailed
		headline = "Candidate failed before modifying files"
	case params.VerificationSkipped:
		verStatus = thinkspace.VerificationSkipped
		if len(params.Files) > 0 {
			headline = fmt.Sprintf("Candidate draft ready — verification skipped (%d file(s) changed)", len(params.Files))
		} else {
			headline = "Candidate draft ready — verification skipped"
		}
	case params.Passed:
		verStatus = thinkspace.VerificationVerified
		if len(params.Files) > 0 {
			headline = fmt.Sprintf("Candidate verified (%d file(s) changed)", len(params.Files))
		} else {
			headline = "Candidate verified"
		}
	default:
		verStatus = thinkspace.VerificationFailed
		if len(params.Files) > 0 {
			headline = fmt.Sprintf("Candidate verification failed (%d file(s) changed)", len(params.Files))
		} else {
			headline = "Candidate verification failed"
		}
	}

	content := headline
	if summaryLine := firstSummaryLine(params.Reason); summaryLine != "" && !params.Passed {
		content = fmt.Sprintf("%s: %s", headline, summaryLine)
	}

	resEvent := thinkgraph.NewEvent(thinkspace.EventCandidateResolution, content)
	if params.AgentID != "" {
		resEvent.Metadata["agent_id"] = params.AgentID
	}
	if resEvent.Edges == nil {
		resEvent.Edges = make(map[string]string)
	}
	if params.ParentNodeID != uuid.Nil() {
		resEvent.Edges["parent_id"] = params.ParentNodeID.String()
	}

	resPayload := thinkspace.CandidateResolution{
		CandidateID:        trimmedID,
		Passed:             params.Passed,
		VerificationStatus: verStatus,
		ResolutionStatus:   thinkspace.ResolutionPending,
		Accepted:           false,
		BaseRef:            baseRef,
		TargetRef:          targetRef,
		Files:              params.Files,
		Reason:             params.Reason,
	}
	resBytes, err := json.Marshal(resPayload)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("marshaling candidate outcome payload: %w", err)
	}
	resEvent.Data = resBytes

	if err := d.broadcaster.AppendAndStream(ctx, d.flowAddress, resEvent, d.defaultStreamer(streamer)); err != nil {
		return uuid.Nil(), fmt.Errorf("appending candidate outcome event: %w", err)
	}
	return resEvent.ID, nil
}

// RecordCandidateResolution appends an EventCandidateResolution node onto the flow SubGraph
// when a candidate proposal is explicitly accepted or rejected.
func (d *DiamondObserver) RecordCandidateResolution(
	ctx context.Context,
	agentID string,
	parentNodeID uuid.UUID,
	candidateID string,
	accepted bool,
	reason string,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	return d.RecordCandidateResolutionWithOutcome(ctx, agentID, parentNodeID, candidateID, false, accepted, reason, streamer)
}

func (d *DiamondObserver) RecordCandidateResolutionWithOutcome(
	ctx context.Context,
	agentID string,
	parentNodeID uuid.UUID,
	candidateID string,
	passed bool,
	accepted bool,
	reason string,
	streamer GraphStreamer,
) (uuid.UUID, error) {
	trimmedID := strings.TrimPrefix(strings.TrimSpace(candidateID), "candidate/")
	statusStr := "REJECTED"
	resStatus := thinkspace.ResolutionRejected
	if accepted {
		statusStr = "ACCEPTED"
		resStatus = thinkspace.ResolutionAccepted
	}

	content := fmt.Sprintf("Proposal %s.", statusStr)
	if trimmedReason := strings.TrimSpace(reason); trimmedReason != "" {
		content = fmt.Sprintf("Proposal %s. Reason: %s", statusStr, trimmedReason)
	}

	resEvent := thinkgraph.NewEvent(thinkspace.EventCandidateResolution, content)
	if agentID != "" {
		resEvent.Metadata["agent_id"] = agentID
	}
	if resEvent.Edges == nil {
		resEvent.Edges = make(map[string]string)
	}
	if parentNodeID != uuid.Nil() {
		resEvent.Edges["parent_id"] = parentNodeID.String()
	}

	targetRef := ""
	if trimmedID != "" {
		targetRef = "proposal-" + trimmedID
	}

	verStatus := ""
	if passed {
		verStatus = thinkspace.VerificationVerified
	}

	resPayload := thinkspace.CandidateResolution{
		CandidateID:        trimmedID,
		Passed:             passed,
		VerificationStatus: verStatus,
		ResolutionStatus:   resStatus,
		Accepted:           accepted,
		TargetRef:          targetRef,
		Reason:             reason,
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