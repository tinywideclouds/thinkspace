package turn

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// SubFlowStep executes ActionSubFlow directives by spinning up an isolated flow-<uuid> or epic-<uuid> SubGraph,
// CandidateTracker, and DiamondObserver, running the child Flow through FlowRunner, and guaranteeing
// final cleanup of any unresolved candidate branches.
type SubFlowStep struct {
	logger        *slog.Logger
	session       SessionState
	service       *thinkspace.Service
	sink          EventSink
	runnerFactory RunnerFactory
}

func NewSubFlowStep(
	logger *slog.Logger,
	session SessionState,
	service *thinkspace.Service,
	sink EventSink,
	runnerFactory RunnerFactory,
) *SubFlowStep {
	return &SubFlowStep{
		logger:        logger,
		session:       session,
		service:       service,
		sink:          sink,
		runnerFactory: runnerFactory,
	}
}

func (s *SubFlowStep) Action() flows.FlowAction {
	return flows.ActionSubFlow
}

func (s *SubFlowStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	if directive.SubFlow == nil {
		return flows.StepOutcome{}, fmt.Errorf("sub-flow directive has nil SubFlow")
	}
	if s.runnerFactory == nil {
		return flows.StepOutcome{}, fmt.Errorf("sub-flow runner factory is nil")
	}

	parentAddr := execCtx.ParentAddress
	flowID := uuid.NewV7()

	prefix := directive.SubGraphPrefix
	if prefix == "" {
		prefix = thinkgraph.PrefixFlow
	}
	flowName := thinkgraph.FlowSubGraphName(flowID)
	if prefix == thinkgraph.PrefixEpic {
		flowName = thinkgraph.EpicSubGraphName(flowID)
	}

	flowAddress := &thinkgraph.ChatAddress{
		ProjectID: parentAddr.ProjectID,
		ChatID:    parentAddr.ChatID,
		SubGraph: thinkgraph.SubGraph{
			GraphID: thinkgraph.GraphID{Prefix: prefix, UUID: flowID},
			Name:    flowName,
		},
	}

	summary := strings.TrimSpace(directive.Summary)
	if summary == "" {
		summary = execCtx.FlowContext.FlowSummary
	}
	if summary == "" && directive.SubFlowState != nil {
		summary = fmt.Sprintf("Executing %d sub-agent tasks", len(directive.SubFlowState.InitialTasks))
	}

	subFlowCtx := execCtx.FlowContext
	subFlowCtx.FlowID = flowName
	subFlowCtx.SpaceID = parentAddr.ProjectID
	subFlowCtx.FlowSummary = summary

	broadcaster := topology.NewBroadcasterFromService(s.logger, s.service)
	tracker := NewCandidateTracker(s.service, parentAddr)
	diamond := topology.NewDiamondObserver(s.logger, broadcaster, parentAddr, flowAddress, flowID)
	diamond.SetStreamer(s.sink)

	defer func() {
		if finalizeErr := tracker.Finalize(ctx, "Superseded by synthesis"); finalizeErr != nil && s.logger != nil {
			s.logger.ErrorContext(ctx, "failed to finalize candidate tracker after sub-flow", "error", finalizeErr)
		}
		if s.session != nil {
			s.session.EvictSubGraph(flowName)
		}
	}()

	turnID := execCtx.TurnID
	if mgrStep, ok := execCtx.State.StepOutputs["manager"]; ok && mgrStep.NodeID != uuid.Nil() {
		turnID = mgrStep.NodeID
	} else if directive.SubFlowState != nil && len(directive.SubFlowState.InitialTasks) > 0 && len(directive.SubFlowState.InitialTasks[0].ParentNodeIDs) > 0 {
		if predID := directive.SubFlowState.InitialTasks[0].ParentNodeIDs[0]; predID != uuid.Nil() {
			turnID = predID
		}
	}

	subExec := &flows.ExecutionContext{
		ParentAddress:       parentAddr,
		FlowAddress:         flowAddress,
		TurnID:              turnID,
		CatalystID:          execCtx.CatalystID,
		FlowContext:         subFlowCtx,
		Emitter:             execCtx.Emitter,
		EmitLifecycle:       true,
		DeferLifecycleStart: true,
	}

	subState := execCtx.State
	if directive.SubFlowState != nil {
		subState = *directive.SubFlowState
	}

	childRunner := s.runnerFactory(parentAddr, flowAddress, tracker, diamond)
	res, err := childRunner.Run(ctx, directive.SubFlow, subExec, subState)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	return flows.StepOutcome{
		StepID:       directive.StepID,
		Text:         res.Summary,
		Candidates:   res.State.Candidates,
		AgentRecords: res.State.AgentRecords,
		JoinNodeID:   res.State.LastJoinNodeID,
		OptionsID:    res.State.LastOptionsNodeID,
		Strategy:     res.State.UserStrategy,
		AutoAccept:   res.State.AutoAccept,
		Approved:     res.State.PlanApproved,
		Reason:       res.State.ApprovalReason,
		Synthesized:  res.State.Synthesized,
		Resolved:     res.State.ResolutionDone,
		Aborted:      res.State.Aborted,
	}, nil
}
