package api

import (
	"encoding/json"
	"fmt"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func marshalEscalationFlow(flow flows.EscalationFlow) pb.EscalationFlow {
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

func MarshalSyncHistory(recentEvents []thinkgraph.Node, digests []thinkgraph.DigestMeta, focus thinkgraph.AttentionFocus, nextCursor string, hasMore bool, address ProjectionCoordinate) ([]byte, error) {
	pbEvents := ProjectEvents(recentEvents)

	pbDigests := make(map[string]*pb.DigestMeta)
	for _, d := range digests {
		pbDigests[d.ID.String()] = &pb.DigestMeta{
			Id:       d.ID.String(),
			Summary:  d.Summary,
			IsSticky: d.IsSticky,
		}
	}

	pbFocus := &pb.AttentionFocus{
		PrimaryFocus:   focus.PrimaryFocus,
		RelatedContext: focus.RelatedContext,
		DormantLenses:  focus.DormantLenses,
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_SyncHistory{
			SyncHistory: &pb.SyncHistory{
				RecentEvents: pbEvents,
				Digests:      pbDigests,
				Focus:        pbFocus,
				NextCursor:   nextCursor,
				HasMore:      hasMore,
				SpaceId:      address.SpaceID,
				ChatId:       address.ChatID,
				ProjectionId: address.ProjectionID,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalSyncSubGraph(events []thinkgraph.Node, address ProjectionCoordinate) ([]byte, error) {
	pbEvents := ProjectEvents(events)

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_SyncSubGraph{
			SyncSubGraph: &pb.SyncSubGraph{
				Events:       pbEvents,
				SpaceId:      address.SpaceID,
				ChatId:       address.ChatID,
				ProjectionId: address.ProjectionID,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

func MarshalRESTSpaces(spaces []SpaceState) ([]byte, error) {
	var rawSpaces []json.RawMessage
	for _, s := range spaces {
		pbSpace := &pb.SpaceInfo{Id: s.ID, Name: s.Name, IsConfigured: s.IsConfigured}
		b, err := protoMarshaler.Marshal(pbSpace)
		if err != nil {
			return nil, err
		}
		rawSpaces = append(rawSpaces, b)
	}
	if rawSpaces == nil {
		rawSpaces = make([]json.RawMessage, 0)
	}
	return json.Marshal(rawSpaces)
}

func UnmarshalRESTSpaces(data []byte) ([]SpaceState, error) {
	var rawSpaces []json.RawMessage
	if err := json.Unmarshal(data, &rawSpaces); err != nil {
		return nil, err
	}

	var spaces []SpaceState
	for _, raw := range rawSpaces {
		var pbSpace pb.SpaceInfo
		if err := protoUnmarshaler.Unmarshal(raw, &pbSpace); err != nil {
			return nil, err
		}
		spaces = append(spaces, SpaceState{
			ID:           pbSpace.Id,
			Name:         pbSpace.Name,
			IsConfigured: pbSpace.IsConfigured,
		})
	}
	return spaces, nil
}

func MarshalAvailableSpaces(spaces []SpaceState) ([]byte, error) {
	var pbSpaces []*pb.SpaceInfo
	for _, s := range spaces {
		pbSpaces = append(pbSpaces, &pb.SpaceInfo{Id: s.ID, Name: s.Name, IsConfigured: s.IsConfigured})
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_AvailableSpaces{
			AvailableSpaces: &pb.AvailableSpaces{Spaces: pbSpaces},
		},
	}
	return protoMarshaler.Marshal(event)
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

func MarshalStreamedGraphEvent(node thinkgraph.Node, address ProjectionCoordinate) ([]byte, error) {
	pbEvents := ProjectEvents([]thinkgraph.Node{node})
	if len(pbEvents) == 0 {
		return nil, fmt.Errorf("failed to project node into GraphEvent")
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_StreamedGraphEvent{
			StreamedGraphEvent: &pb.StreamedGraphEvent{
				Event:        pbEvents[0],
				SpaceId:      address.SpaceID,
				ChatId:       address.ChatID,
				ProjectionId: address.ProjectionID,
			},
		},
	}
	return protoMarshaler.Marshal(event)
}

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

func MarshalTelemetryEvent(channel string, event telemetry.Event) ([]byte, error) {
	summary := event.Summary
	if summary == "" && event.Payload != nil {
		summary = event.Payload.Summary()
	}

	protoEvent := &pb.TelemetryData{
		Id:        event.ID.String(),
		Type:      event.Type,
		Timestamp: event.Timestamp.Format(time.RFC3339),
		Message:   event.Message,
		Summary:   summary,
	}

	if event.Payload != nil {
		switch p := event.Payload.(type) {
		case flows.FlowTelemetry:
			protoEvent.Payload = &pb.TelemetryData_FlowPayload{
				FlowPayload: &pb.FlowTelemetryPayload{
					FlowId:     p.FlowID,
					TaskId:     p.TaskID,
					AgentCount: int32(p.AgentCount),
				},
			}
		case flows.AgentTelemetry:
			protoEvent.Payload = &pb.TelemetryData_AgentPayload{
				AgentPayload: &pb.AgentTelemetryPayload{
					FlowId:      p.FlowID,
					AgentId:     p.AgentID,
					AgentIndex:  int32(p.AgentIndex),
					Instruction: p.Instruction,
					Attempt:     int32(p.Attempt),
					Trace:       p.Trace,
					CandidateId: p.CandidateID,
					Passed:      p.Passed,
				},
			}
		case flows.TransitionTelemetry:
			protoEvent.Payload = &pb.TelemetryData_TransitionPayload{
				TransitionPayload: &pb.TransitionTelemetryPayload{
					TargetThinkState: p.TargetThinkState,
				},
			}
		case flows.EscalationTelemetry:
			protoEvent.Payload = &pb.TelemetryData_EscalationPayload{
				EscalationPayload: &pb.EscalationTelemetryPayload{
					Objective:       p.Objective,
					ContextBrief:    p.ContextBrief,
					RecommendedFlow: marshalEscalationFlow(p.RecommendedFlow),
				},
			}
		}
	}

	pbEvent := &pb.WSEvent{
		Payload: &pb.WSEvent_TelemetryEvent{
			TelemetryEvent: &pb.TelemetryEvent{
				Channel: channel,
				Event:   protoEvent,
			},
		},
	}
	return protoMarshaler.Marshal(pbEvent)
}
