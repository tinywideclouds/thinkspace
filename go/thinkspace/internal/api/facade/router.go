package facade

import (
	"errors"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
)

// UnmarshalInbound decodes a raw WSEvent JSON frame and delegates payload translation
// to the owning domain slice mapper.
func UnmarshalInbound(data []byte) (*InboundEvent, error) {
	var pbEvent pb.WSEvent
	if err := protoUnmarshaler.Unmarshal(data, &pbEvent); err != nil {
		return nil, err
	}

	switch payload := pbEvent.Payload.(type) {
	case *pb.WSEvent_SubmitPrompt:
		return unmarshalSubmitPrompt(payload.SubmitPrompt), nil
	case *pb.WSEvent_RetryTurn:
		return unmarshalRetryTurn(payload.RetryTurn), nil
	case *pb.WSEvent_CancelTurn:
		return unmarshalCancelTurn(payload.CancelTurn), nil
	case *pb.WSEvent_StartAside:
		return unmarshalStartAside(payload.StartAside), nil
	case *pb.WSEvent_SubmitAsidePrompt:
		return unmarshalSubmitAsidePrompt(payload.SubmitAsidePrompt), nil
	case *pb.WSEvent_RejoinAside:
		return unmarshalRejoinAside(payload.RejoinAside), nil
	case *pb.WSEvent_CancelAsideTurn:
		return unmarshalCancelAsideTurn(payload.CancelAsideTurn), nil
	case *pb.WSEvent_ParkAside:
		return unmarshalParkAside(payload.ParkAside), nil
	case *pb.WSEvent_SelectStrategy:
		return unmarshalSelectStrategy(payload.SelectStrategy), nil
	case *pb.WSEvent_ReviewDecision:
		return unmarshalReviewDecision(payload.ReviewDecision), nil
	case *pb.WSEvent_ApproveContext:
		return unmarshalApproveContext(payload.ApproveContext), nil
	case *pb.WSEvent_ScaffoldDecision:
		return unmarshalScaffoldDecision(payload.ScaffoldDecision), nil
	case *pb.WSEvent_PhaseGateDecision:
		return unmarshalPhaseGateDecision(payload.PhaseGateDecision), nil
	case *pb.WSEvent_PausePhaseGate:
		return unmarshalPausePhaseGate(payload.PausePhaseGate), nil
	case *pb.WSEvent_PlanReviewDecision:
		return unmarshalPlanReviewDecision(payload.PlanReviewDecision), nil
	case *pb.WSEvent_ModelFallbackDecision:
		return unmarshalModelFallbackDecision(payload.ModelFallbackDecision), nil
	case *pb.WSEvent_FlowRecoveryDecision:
		return unmarshalFlowRecoveryDecision(payload.FlowRecoveryDecision), nil
	case *pb.WSEvent_LoadHistory:
		return unmarshalLoadHistory(payload.LoadHistory), nil
	case *pb.WSEvent_LoadSubGraph:
		return unmarshalLoadSubGraph(payload.LoadSubGraph), nil
	case *pb.WSEvent_ForkChat:
		return unmarshalForkChat(payload.ForkChat), nil
	case *pb.WSEvent_InlineEdit:
		return unmarshalInlineEdit(payload.InlineEdit), nil
	case *pb.WSEvent_SwitchBranch:
		return unmarshalSwitchBranch(payload.SwitchBranch), nil
	default:
		return nil, errors.New("unsupported or unknown inbound event type")
	}
}
