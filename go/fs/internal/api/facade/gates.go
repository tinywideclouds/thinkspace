package facade

import (
	"encoding/json"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
)

func MarshalRequestStrategy() ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestStrategy{
			RequestStrategy: &pb.RequestStrategy{Active: true},
		},
	}
	return protoMarshaler.Marshal(event)
}

type requestReviewJSON struct {
	RequestReview struct {
		Branch     string                  `json:"branch,omitempty"`
		Prompt     string                  `json:"prompt,omitempty"`
		Candidates []CandidateReviewOption `json:"candidates"`
	} `json:"requestReview"`
}

func MarshalRequestReview(prompt string, options []CandidateReviewOption) ([]byte, error) {
	var firstBranch string
	if len(options) > 0 {
		firstBranch = options[0].BranchRef
	}
	optsCopy := options
	if optsCopy == nil {
		optsCopy = []CandidateReviewOption{}
	}
	var env requestReviewJSON
	env.RequestReview.Branch = firstBranch
	env.RequestReview.Prompt = prompt
	env.RequestReview.Candidates = optsCopy
	return json.Marshal(env)
}

func MarshalRequestTransition(targetThinkState string, reasoning string) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestTransition{
			RequestTransition: &pb.RequestTransition{
				TargetThinkState: targetThinkState,
				Reasoning:        reasoning,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalRequestPhaseGate(state PhaseGateState) ([]byte, error) {
	summaryNodeID := ""
	if state.Request.SummaryNodeID != uuid.Nil() {
		summaryNodeID = state.Request.SummaryNodeID.String()
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_RequestPhaseGate{
			RequestPhaseGate: &pb.RequestPhaseGate{
				PhaseIndex:          int32(state.Request.PhaseIndex),
				TotalPackages:       int32(state.Request.TotalPackages),
				CompletedPackages:   int32(state.Request.CompletedPackages),
				CompletedPackageIds: state.Request.CompletedPackageIDs,
				NextPackageIds:      state.Request.NextPackageIDs,
				Prompt:              state.Request.Prompt,
				SummaryNodeId:       summaryNodeID,
				AutoContinueAt:      state.AutoContinueAt,
				RemainingSeconds:    int32(state.RemainingSeconds),
				Paused:              state.Paused,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func marshalContextStage(stage turn.ContextStage) pb.ContextStage {
	switch stage {
	case turn.ContextStageManager:
		return pb.ContextStage_CONTEXT_STAGE_MANAGER
	case turn.ContextStageWorker:
		return pb.ContextStage_CONTEXT_STAGE_WORKER
	default:
		return pb.ContextStage_CONTEXT_STAGE_UNSPECIFIED
	}
}

func MarshalPreviewContext(ctxData turn.TurnContext) ([]byte, error) {
	var fileContexts []*pb.FileContextMetaData
	for _, fc := range ctxData.FileContexts {
		fileContexts = append(fileContexts, &pb.FileContextMetaData{
			Path:       fc.Path,
			Level:      fc.Level,
			TokenCount: int32(fc.TokenCount),
		})
	}

	pbFocus := &pb.AttentionFocus{
		PrimaryFocus:   ctxData.Focus.PrimaryFocus,
		RelatedContext: ctxData.Focus.RelatedContext,
		DormantLenses:  ctxData.Focus.DormantLenses,
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_PreviewContext{
			PreviewContext: &pb.PreviewContext{
				SpaceId:             ctxData.SpaceID,
				ChatId:              ctxData.ChatID,
				PreviewId:           ctxData.PreviewID,
				Stage:               marshalContextStage(ctxData.Stage),
				ManagerSystemPrompt: ctxData.ManagerSystemPrompt,
				LongTermMemory:      ctxData.LongTermMemory,
				RecentHistory:       ctxData.RecentHistory,
				FileContexts:        fileContexts,
				Focus:               pbFocus,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalSelectStrategy(p *pb.SelectStrategy) *InboundEvent {
	var strategy flows.FlowStrategy
	switch p.StrategyId {
	case pb.DelegationStrategy_DELEGATION_STRATEGY_SKIP:
		strategy = flows.StrategySkip
	case pb.DelegationStrategy_DELEGATION_STRATEGY_MANUAL:
		strategy = flows.StrategyManual
	case pb.DelegationStrategy_DELEGATION_STRATEGY_REVIEW:
		strategy = flows.StrategyReview
	case pb.DelegationStrategy_DELEGATION_STRATEGY_REFINE:
		strategy = flows.StrategyRefine
	default:
		strategy = flows.StrategyManual
	}
	return &InboundEvent{
		Type: "select_strategy",
		SelectStrategy: &SelectStrategy{
			StrategyID: strategy,
			AutoAccept: p.AutoAccept,
		},
	}
}

func unmarshalReviewDecision(p *pb.ReviewDecision) *InboundEvent {
	return &InboundEvent{
		Type: "review_decision",
		ReviewDecision: &ReviewDecision{
			Branch:   p.Branch,
			Accepted: p.Accepted,
			Reason:   p.Reason,
		},
	}
}

func unmarshalApproveContext(p *pb.ApproveContext) *InboundEvent {
	indices := make([]int, 0, len(p.RetainedHistoryIndices))
	for _, idx := range p.RetainedHistoryIndices {
		indices = append(indices, int(idx))
	}
	return &InboundEvent{
		Type: "approve_context",
		ApproveContext: &ApproveContext{
			Approved:               p.Approved,
			RetainedFilePaths:      p.RetainedFilePaths,
			RetainedHistoryIndices: indices,
		},
	}
}

func unmarshalTransitionDecision(p *pb.TransitionDecision) *InboundEvent {
	return &InboundEvent{
		Type: "transition_decision",
		TransitionDecision: &TransitionDecision{
			Approved: p.Approved,
		},
	}
}

func mapInboundPhaseGateAction(protoAction pb.PhaseGateAction) flows.PhaseGateAction {
	switch protoAction {
	case pb.PhaseGateAction_PHASE_GATE_ACTION_STEER:
		return flows.PhaseGateSteer
	case pb.PhaseGateAction_PHASE_GATE_ACTION_STOP:
		return flows.PhaseGateStop
	default:
		return flows.PhaseGateContinue
	}
}

func unmarshalPhaseGateDecision(p *pb.PhaseGateDecision) *InboundEvent {
	return &InboundEvent{
		Type: "phase_gate_decision",
		PhaseGateDecision: &PhaseGateDecision{
			Action:   mapInboundPhaseGateAction(p.Action),
			Guidance: p.Guidance,
		},
	}
}

func unmarshalPausePhaseGate(p *pb.PausePhaseGate) *InboundEvent {
	return &InboundEvent{
		Type: "pause_phase_gate",
		PausePhaseGate: &PausePhaseGate{
			Paused: p.Paused,
		},
	}
}
