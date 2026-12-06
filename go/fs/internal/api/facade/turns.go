package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func MapEscalationFlowToProto(flow flows.EscalationFlow) pb.EscalationFlow {
	switch flow {
	case flows.EscalationFlowAuto:
		return pb.EscalationFlow_ESCALATION_FLOW_AUTO
	case flows.EscalationFlowFanOut:
		return pb.EscalationFlow_ESCALATION_FLOW_FANOUT
	case flows.EscalationFlowGuidedEpic:
		return pb.EscalationFlow_ESCALATION_FLOW_GUIDED_EPIC
	case flows.EscalationFlowEpic:
		return pb.EscalationFlow_ESCALATION_FLOW_EPIC
	default:
		return pb.EscalationFlow_ESCALATION_FLOW_UNSPECIFIED
	}
}

func MapEscalationFlowFromProto(protoFlow pb.EscalationFlow) flows.EscalationFlow {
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

func MarshalChatStream(chunk thinkspace.NodeChunk) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_ChatStream{
			ChatStream: &pb.ChatStream{
				NodeId: chunk.NodeID.String(),
				Text:   chunk.Text,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func unmarshalSubmitPrompt(p *pb.SubmitPrompt) *InboundEvent {
	var sources []cognition.ContextSource
	for _, s := range p.ContextSources {
		if s == nil || strings.TrimSpace(s.Url) == "" {
			continue
		}
		urlStr := strings.TrimSpace(s.Url)
		retrievalURL := strings.TrimSpace(s.RetrievalUrl)
		if retrievalURL == "" {
			retrievalURL = urlStr
		}
		sources = append(sources, cognition.ContextSource{
			Kind:         strings.TrimSpace(s.Kind),
			Title:        strings.TrimSpace(s.Title),
			URL:          urlStr,
			RetrievalURL: retrievalURL,
			Description:  strings.TrimSpace(s.Description),
		})
	}

	return &InboundEvent{
		Type: "submit_prompt",
		SubmitPrompt: &SubmitPrompt{
			Text:              p.Text,
			SpaceID:           p.SpaceId,
			ChatID:            p.ChatId,
			FlowOverride:      MapEscalationFlowFromProto(p.FlowOverride),
			TargetFlow:        strings.TrimSpace(p.TargetFlow),
			RoleOverride:      p.RoleOverride,
			AdditionalContext: p.AdditionalContext,
			ContextSources:    sources,
		},
	}
}

func unmarshalRetryTurn(p *pb.RetryTurn) *InboundEvent {
	return &InboundEvent{
		Type: "retry_turn",
		RetryTurn: &RetryTurn{
			SpaceID:       strings.TrimSpace(p.SpaceId),
			ChatID:        strings.TrimSpace(p.ChatId),
			TargetEventID: strings.TrimSpace(p.TargetEventId),
			RoleOverride:  strings.TrimSpace(p.RoleOverride),
			TargetFlow:    strings.TrimSpace(p.TargetFlow),
		},
	}
}

func unmarshalCancelTurn(p *pb.CancelTurn) *InboundEvent {
	return &InboundEvent{
		Type: "cancel_turn",
		CancelTurn: &CancelTurn{
			SpaceID: strings.TrimSpace(p.SpaceId),
			ChatID:  strings.TrimSpace(p.ChatId),
		},
	}
}
