package api

import (
	"errors"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func mapInboundEscalationFlow(protoFlow pb.EscalationFlow) flows.EscalationFlow {
	switch protoFlow {
	case pb.EscalationFlow_ESCALATION_FLOW_AUTO:
		return flows.EscalationFlowAuto
	case pb.EscalationFlow_ESCALATION_FLOW_FANOUT:
		return flows.EscalationFlowFanOut
	case pb.EscalationFlow_ESCALATION_FLOW_GUIDED_EPIC:
		return flows.EscalationFlowGuidedEpic
	case pb.EscalationFlow_ESCALATION_FLOW_EPIC:
		return flows.EscalationFlowEpic
	default:
		return flows.EscalationFlowUnspecified
	}
}

func UnmarshalInbound(data []byte) (*InboundEvent, error) {
	var pbEvent pb.WSEvent
	if err := protoUnmarshaler.Unmarshal(data, &pbEvent); err != nil {
		return nil, err
	}

	domainEvent := &InboundEvent{}

	switch payload := pbEvent.Payload.(type) {
	case *pb.WSEvent_SubmitPrompt:
		domainEvent.Type = "submit_prompt"
		domainEvent.SubmitPrompt = &SubmitPrompt{
			Text:              payload.SubmitPrompt.Text,
			SpaceID:           payload.SubmitPrompt.SpaceId,
			ChatID:            payload.SubmitPrompt.ChatId,
			FlowOverride:      mapInboundEscalationFlow(payload.SubmitPrompt.FlowOverride),
			RoleOverride:      payload.SubmitPrompt.RoleOverride,
			AdditionalContext: payload.SubmitPrompt.AdditionalContext,
		}
	case *pb.WSEvent_SelectStrategy:
		domainEvent.Type = "select_strategy"
		var strategy flows.FlowStrategy
		switch payload.SelectStrategy.StrategyId {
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
		domainEvent.SelectStrategy = &SelectStrategy{
			StrategyID: strategy,
			AutoAccept: payload.SelectStrategy.AutoAccept,
		}
	case *pb.WSEvent_ReviewDecision:
		domainEvent.Type = "review_decision"
		domainEvent.ReviewDecision = &ReviewDecision{
			Branch:   payload.ReviewDecision.Branch,
			Accepted: payload.ReviewDecision.Accepted,
			Reason:   payload.ReviewDecision.Reason,
		}
	case *pb.WSEvent_ApproveContext:
		domainEvent.Type = "approve_context"

		var indices []int
		for _, idx := range payload.ApproveContext.RetainedHistoryIndices {
			indices = append(indices, int(idx))
		}

		domainEvent.ApproveContext = &ApproveContext{
			Approved:               payload.ApproveContext.Approved,
			RetainedFilePaths:      payload.ApproveContext.RetainedFilePaths,
			RetainedHistoryIndices: indices,
		}
	case *pb.WSEvent_TransitionDecision:
		domainEvent.Type = "transition_decision"
		domainEvent.TransitionDecision = &TransitionDecision{
			Approved: payload.TransitionDecision.Approved,
		}
	case *pb.WSEvent_LoadHistory:
		domainEvent.Type = "load_history"
		domainEvent.LoadHistory = &LoadHistory{
			SpaceID: payload.LoadHistory.SpaceId,
			ChatID:  payload.LoadHistory.ChatId,
			Cursor:  payload.LoadHistory.Cursor,
			Limit:   int(payload.LoadHistory.Limit),
		}
	case *pb.WSEvent_LoadSubGraph:
		domainEvent.Type = "load_sub_graph"
		domainEvent.LoadSubGraph = &LoadSubGraph{
			SpaceID: payload.LoadSubGraph.SpaceId,
			ChatID:  payload.LoadSubGraph.ChatId,
			GraphID: payload.LoadSubGraph.GraphId,
		}
	case *pb.WSEvent_ForkChat:
		domainEvent.Type = "fork_chat"
		domainEvent.ForkChat = &ForkChat{
			SpaceID:       payload.ForkChat.SpaceId,
			ChatID:        payload.ForkChat.ChatId,
			TargetEventID: payload.ForkChat.TargetEventId,
		}
	case *pb.WSEvent_InlineEdit:
		domainEvent.Type = "inline_edit"
		domainEvent.InlineEdit = &InlineEdit{
			SpaceID:       payload.InlineEdit.SpaceId,
			ChatID:        payload.InlineEdit.ChatId,
			TargetEventID: payload.InlineEdit.TargetEventId,
			NewText:       payload.InlineEdit.NewText,
		}
	case *pb.WSEvent_SwitchBranch:
		domainEvent.Type = "switch_branch"
		domainEvent.SwitchBranch = &SwitchBranch{
			SpaceID:      payload.SwitchBranch.SpaceId,
			ChatID:       payload.SwitchBranch.ChatId,
			TargetBranch: payload.SwitchBranch.TargetBranch,
		}
	default:
		return nil, errors.New("unsupported or unknown inbound event type")
	}

	return domainEvent, nil
}
