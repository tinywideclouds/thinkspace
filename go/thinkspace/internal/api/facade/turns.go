package facade

import (
	"sort"
	"strings"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

type ChatRuntimeState struct {
	SpaceID               string
	ChatID                string
	MainTurnActive        bool
	MainAwaitingHumanGate bool
	ActiveAsideBranches   []string
	TagWarmTurns          int
}

func MarshalChatRuntimeState(state ChatRuntimeState) ([]byte, error) {
	branches := make([]string, 0, len(state.ActiveAsideBranches))
	for _, b := range state.ActiveAsideBranches {
		if trimmed := strings.TrimSpace(b); trimmed != "" {
			branches = append(branches, trimmed)
		}
	}
	sort.Strings(branches)

	warmTurns := state.TagWarmTurns
	if warmTurns < 0 {
		warmTurns = 0
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_ChatRuntimeState{
			ChatRuntimeState: &pb.ChatRuntimeState{
				SpaceId:               state.SpaceID,
				ChatId:                state.ChatID,
				MainTurnActive:        state.MainTurnActive,
				MainAwaitingHumanGate: state.MainAwaitingHumanGate,
				ActiveAsideBranches:   branches,
				TagWarmTurns:          int32(warmTurns),
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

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

func MarshalChatStream(nodeID uuid.UUID, text string, coordinate ProjectionCoordinate) ([]byte, error) {
	var pbCoord *pb.ProjectionCoordinate
	if coordinate.SpaceID != "" || coordinate.ChatID != "" || coordinate.ProjectionID != "" {
		pbCoord = &pb.ProjectionCoordinate{
			SpaceId:      coordinate.SpaceID,
			ChatId:       coordinate.ChatID,
			ProjectionId: coordinate.ProjectionID,
		}
	}
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_ChatStream{
			ChatStream: &pb.ChatStream{
				NodeId:     nodeID.String(),
				Text:       text,
				Coordinate: pbCoord,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalAsideStarted(spaceID, chatID, asideBranch, forkPoint string) ([]byte, error) {
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_AsideStarted{
			AsideStarted: &pb.AsideStarted{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
				ForkPoint:   forkPoint,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalAsideRejoined(
	spaceID string,
	chatID string,
	asideBranch string,
	parentBranch string,
	joinNodeID string,
	mode thinkgraph.BranchJoinMode,
	digests []thinkgraph.DigestMeta,
) ([]byte, error) {
	pbDigests := make([]*pb.DigestMeta, 0, len(digests))
	for _, d := range digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_AsideRejoined{
			AsideRejoined: &pb.AsideRejoined{
				SpaceId:      spaceID,
				ChatId:       chatID,
				AsideBranch:  asideBranch,
				ParentBranch: parentBranch,
				JoinNodeId:   joinNodeID,
				Mode:         mapBranchJoinModeToProto(mode),
				Digests:      pbDigests,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalDigestsUpserted(
	spaceID string,
	chatID string,
	digests []thinkgraph.DigestMeta,
) ([]byte, error) {
	pbDigests := make([]*pb.DigestMeta, 0, len(digests))
	for _, d := range digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	event := &pb.WSEvent{
		Payload: &pb.WSEvent_DigestsUpserted{
			DigestsUpserted: &pb.DigestsUpserted{
				SpaceId: spaceID,
				ChatId:  chatID,
				Digests: pbDigests,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func mapInboundContextSources(pbSources []*pb.ContextSource) []cognition.ContextSource {
	var sources []cognition.ContextSource
	for _, s := range pbSources {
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
	return sources
}

func unmarshalSubmitPrompt(p *pb.SubmitPrompt) *InboundEvent {
	return &InboundEvent{
		Type: "submit_prompt",
		SubmitPrompt: &SubmitPrompt{
			Text:              p.Text,
			SpaceID:           p.SpaceId,
			ChatID:            p.ChatId,
			FlowOverride:      MapEscalationFlowFromProto(p.FlowOverride),
			TargetFlow:        strings.TrimSpace(p.TargetFlow),
			RoleOverride:      strings.TrimSpace(p.RoleOverride),
			ContextStrategy:   mapContextStrategyFromProto(p.ContextStrategy),
			ModelOverride:     strings.TrimSpace(p.ModelOverride),
			ThinkingOverride:  strings.TrimSpace(p.ThinkingOverride),
			AdditionalContext: p.AdditionalContext,
			ContextSources:    mapInboundContextSources(p.ContextSources),
		},
	}
}

func unmarshalRetryTurn(p *pb.RetryTurn) *InboundEvent {
	return &InboundEvent{
		Type: "retry_turn",
		RetryTurn: &RetryTurn{
			SpaceID:          strings.TrimSpace(p.SpaceId),
			ChatID:           strings.TrimSpace(p.ChatId),
			TargetEventID:    strings.TrimSpace(p.TargetEventId),
			RoleOverride:     strings.TrimSpace(p.RoleOverride),
			TargetFlow:       strings.TrimSpace(p.TargetFlow),
			ContextStrategy:  mapContextStrategyFromProto(p.ContextStrategy),
			ModelOverride:    strings.TrimSpace(p.ModelOverride),
			ThinkingOverride: strings.TrimSpace(p.ThinkingOverride),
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

func unmarshalStartAside(p *pb.StartAside) *InboundEvent {
	return &InboundEvent{
		Type: "start_aside",
		StartAside: &StartAside{
			SpaceID:         strings.TrimSpace(p.SpaceId),
			ChatID:          strings.TrimSpace(p.ChatId),
			ForkPoint:       strings.TrimSpace(p.ForkPoint),
			InitialPrompt:   p.InitialPrompt,
			ContextSources:  mapInboundContextSources(p.ContextSources),
			ContextStrategy: mapContextStrategyFromProto(p.ContextStrategy),
		},
	}
}

func unmarshalSubmitAsidePrompt(p *pb.SubmitAsidePrompt) *InboundEvent {
	return &InboundEvent{
		Type: "submit_aside_prompt",
		SubmitAsidePrompt: &SubmitAsidePrompt{
			SpaceID:           strings.TrimSpace(p.SpaceId),
			ChatID:            strings.TrimSpace(p.ChatId),
			AsideBranch:       strings.TrimSpace(p.AsideBranch),
			Text:              p.Text,
			AdditionalContext: p.AdditionalContext,
			ContextSources:    mapInboundContextSources(p.ContextSources),
			ContextStrategy:   mapContextStrategyFromProto(p.ContextStrategy),
			ModelOverride:     strings.TrimSpace(p.ModelOverride),
			ThinkingOverride:  strings.TrimSpace(p.ThinkingOverride),
		},
	}
}

func unmarshalRejoinAside(p *pb.RejoinAside) *InboundEvent {
	return &InboundEvent{
		Type: "rejoin_aside",
		RejoinAside: &RejoinAside{
			SpaceID:     strings.TrimSpace(p.SpaceId),
			ChatID:      strings.TrimSpace(p.ChatId),
			AsideBranch: strings.TrimSpace(p.AsideBranch),
			Mode:        mapBranchJoinModeFromProto(p.Mode),
		},
	}
}

func unmarshalCancelAsideTurn(p *pb.CancelAsideTurn) *InboundEvent {
	return &InboundEvent{
		Type: "cancel_aside_turn",
		CancelAsideTurn: &CancelAsideTurn{
			SpaceID:     strings.TrimSpace(p.SpaceId),
			ChatID:      strings.TrimSpace(p.ChatId),
			AsideBranch: strings.TrimSpace(p.AsideBranch),
		},
	}
}

func unmarshalParkAside(p *pb.ParkAside) *InboundEvent {
	return &InboundEvent{
		Type: "park_aside",
		ParkAside: &ParkAside{
			SpaceID:     strings.TrimSpace(p.SpaceId),
			ChatID:      strings.TrimSpace(p.ChatId),
			AsideBranch: strings.TrimSpace(p.AsideBranch),
		},
	}
}
