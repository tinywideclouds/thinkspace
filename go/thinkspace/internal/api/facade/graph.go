package facade

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func decodeFlowLifecycleNode(n thinkgraph.Node) (flows.FlowData, flows.FlowExecutionState, bool) {
	if n.Type != flows.EventFlowLifecycle {
		return flows.FlowData{}, flows.FlowExecutionState{}, false
	}
	var cfg flows.FlowData
	if err := json.Unmarshal(n.Data, &cfg); err != nil {
		return flows.FlowData{}, flows.FlowExecutionState{}, false
	}
	var state flows.FlowExecutionState
	if len(n.MaterializedState) > 0 {
		_ = json.Unmarshal(n.MaterializedState, &state)
	}
	return cfg, state, true
}

func mapFlowStatus(domainStatus flows.FlowStatus) pb.FlowStatus {
	switch domainStatus {
	case flows.FlowStatusRunning:
		return pb.FlowStatus_FLOW_STATUS_RUNNING
	case flows.FlowStatusCompleted:
		return pb.FlowStatus_FLOW_STATUS_COMPLETED
	case flows.FlowStatusFailed:
		return pb.FlowStatus_FLOW_STATUS_FAILED
	default:
		return pb.FlowStatus_FLOW_STATUS_UNSPECIFIED
	}
}

func mapFileChangeSummaries(refs []workbench.FileChangeRef) []*pb.FileChangeSummary {
	if len(refs) == 0 {
		return nil
	}
	out := make([]*pb.FileChangeSummary, 0, len(refs))
	for _, ref := range refs {
		out = append(out, &pb.FileChangeSummary{
			Path:      ref.Path,
			OldPath:   ref.OldPath,
			Status:    mapFileChangeStatusToProto(ref.Status),
			Additions: int32(ref.Additions),
			Deletions: int32(ref.Deletions),
		})
	}
	return out
}

func enrichThinkStateTransitionMetadata(base map[string]string, rawData []byte) map[string]string {
	meta := make(map[string]string, len(base)+10)
	maps.Copy(meta, base)
	meta["event_kind"] = string(thinkgraph.EventThinkStateTransition)

	if len(rawData) == 0 {
		return meta
	}
	var payload thinkgraph.ThinkStateTransition
	if err := json.Unmarshal(rawData, &payload); err != nil {
		return meta
	}
	if payload.FromThinkState != "" {
		meta["from_think_state"] = payload.FromThinkState
	}
	if payload.ToThinkState != "" {
		meta["to_think_state"] = payload.ToThinkState
	}
	if payload.SourceRoot != "" {
		meta["source_root"] = payload.SourceRoot
	}
	if payload.Runtime != "" {
		meta["runtime"] = payload.Runtime
	}
	if payload.LocalVerify != "" {
		meta["local_verify"] = payload.LocalVerify
	}
	if payload.ConfigPath != "" {
		meta["config_path"] = payload.ConfigPath
	}
	if payload.ConfigAction != "" {
		meta["config_action"] = payload.ConfigAction
	}
	if payload.BackupPath != "" {
		meta["backup_path"] = payload.BackupPath
	}
	if len(payload.ScaffoldDirectories) > 0 {
		meta["scaffold_directories"] = strings.Join(payload.ScaffoldDirectories, ",")
	}
	if payload.SystemEventID != uuid.Nil() {
		meta["system_event_id"] = payload.SystemEventID.String()
	}
	return meta
}

func ProjectEventsForTrack(nodes []thinkgraph.Node, activeMainTrack string) []*pb.GraphEvent {
	var pbEvents []*pb.GraphEvent

	for _, n := range nodes {
		if n.Type == thinkgraph.EventBranchAnchor {
			if activeMainTrack == "" || activeMainTrack == thinkgraph.MainSubGraphName || !thinkgraph.IsMainTrack(activeMainTrack) {
				continue
			}
			var anchor thinkgraph.BranchAnchor
			if len(n.Data) == 0 || json.Unmarshal(n.Data, &anchor) != nil || anchor.ParentBranch == "" {
				continue
			}
			var forkStr string
			if anchor.ForkPoint != uuid.Nil() {
				forkStr = anchor.ForkPoint.String()
			}
			pbEvents = append(pbEvents, &pb.GraphEvent{
				Id:         n.ID.String(),
				Timestamp:  n.Timestamp.Format(time.RFC3339),
				Tags:       n.Tags,
				Tombstoned: n.Tombstoned,
				Metadata:   n.Metadata,
				Edges:      n.Edges,
				Payload: &pb.GraphEvent_BranchFork{
					BranchFork: &pb.BranchFork{
						ForkedBranch: activeMainTrack,
						ParentBranch: anchor.ParentBranch,
						ForkPoint:    forkStr,
						Kind:         pb.BranchForkKind_BRANCH_FORK_KIND_ORIGIN,
						Label:        n.Content,
					},
				},
			})
			continue
		}

		ev := &pb.GraphEvent{
			Id:         n.ID.String(),
			Timestamp:  n.Timestamp.Format(time.RFC3339),
			Tags:       n.Tags,
			Tombstoned: n.Tombstoned,
			Metadata:   n.Metadata,
			Edges:      n.Edges,
		}

		switch n.Type {
		case thinkgraph.EventPrompt:
			ev.Payload = &pb.GraphEvent_Message{
				Message: &pb.Message{
					Type: pb.MessageType_PROMPT,
					Text: n.Content,
				},
			}
		case thinkgraph.EventModel:
			ev.Payload = &pb.GraphEvent_Message{
				Message: &pb.Message{
					Type: pb.MessageType_MODEL,
					Text: n.Content,
				},
			}
		case thinkgraph.EventThinkStateTransition:
			ev.Metadata = enrichThinkStateTransitionMetadata(n.Metadata, n.Data)
			label := strings.TrimSpace(n.Content)
			if label == "" && ev.Metadata["to_think_state"] != "" {
				label = fmt.Sprintf("Scaffolded %s ThinkState", ev.Metadata["to_think_state"])
			}
			ev.Payload = &pb.GraphEvent_Message{
				Message: &pb.Message{
					Type: pb.MessageType_SYSTEM,
					Text: label,
				},
			}
		case thinkgraph.EventBranchFork:
			var fork thinkgraph.BranchFork
			if len(n.Data) > 0 {
				if err := json.Unmarshal(n.Data, &fork); err != nil {
					slog.Warn("skipping branch_fork node with invalid payload", "node_id", n.ID, "error", err)
					continue
				}
			}
			if activeMainTrack != "" && fork.ForkedBranch == activeMainTrack {
				continue
			}
			var forkStr string
			if fork.ForkPoint != uuid.Nil() {
				forkStr = fork.ForkPoint.String()
			}
			label := fork.Label
			if label == "" {
				label = n.Content
			}
			ev.Payload = &pb.GraphEvent_BranchFork{
				BranchFork: &pb.BranchFork{
					ForkedBranch: fork.ForkedBranch,
					ParentBranch: fork.ParentBranch,
					ForkPoint:    forkStr,
					Kind:         mapBranchForkKindToProto(fork.Kind, fork.ForkedBranch),
					Label:        label,
				},
			}
		case thinkgraph.EventBranchJoin:
			var join thinkgraph.BranchJoin
			if len(n.Data) > 0 {
				if err := json.Unmarshal(n.Data, &join); err != nil {
					slog.Warn("skipping branch_join node with invalid payload", "node_id", n.ID, "error", err)
					continue
				}
			}
			var forkStr, tipStr, digestStr string
			if join.ForkPoint != uuid.Nil() {
				forkStr = join.ForkPoint.String()
			}
			if join.TipNodeID != uuid.Nil() {
				tipStr = join.TipNodeID.String()
			}
			if join.DigestID != uuid.Nil() {
				digestStr = join.DigestID.String()
			}
			ev.Payload = &pb.GraphEvent_BranchJoin{
				BranchJoin: &pb.BranchJoin{
					JoinedBranch:     join.JoinedBranch,
					ForkPoint:        forkStr,
					TipNodeId:        tipStr,
					Mode:             mapBranchJoinModeToProto(join.Mode),
					DigestId:         digestStr,
					CompactedNodeIds: uuidsToStrings(join.CompactedNodeIDs),
					Summary:          n.Content,
				},
			}
		case thinkspace.EventCandidateResolution:
			var payload thinkspace.CandidateResolution
			if err := json.Unmarshal(n.Data, &payload); err != nil {
				slog.Warn("skipping candidate_resolution node with invalid payload", "node_id", n.ID, "error", err)
				continue
			}
			ev.Payload = &pb.GraphEvent_CandidateResolution{
				CandidateResolution: &pb.CandidateResolution{
					CandidateId:        payload.CandidateID,
					Accepted:           payload.Accepted,
					Reason:             payload.Reason,
					Passed:             payload.Passed,
					VerificationStatus: mapCandidateVerificationStatusToProto(payload.VerificationStatus),
					ResolutionStatus:   mapCandidateResolutionStatusToProto(payload.ResolutionStatus),
					BaseRef:            payload.BaseRef,
					TargetRef:          payload.TargetRef,
					Files:              mapFileChangeSummaries(payload.Files),
				},
			}
		case thinkspace.EventFileUpdate:
			var update thinkspace.FileUpdate
			if len(n.Data) > 0 {
				if err := json.Unmarshal(n.Data, &update); err != nil {
					slog.Warn("skipping file_update node with invalid payload", "node_id", n.ID, "error", err)
					continue
				}
			}
			summary := n.Content
			if summary == "" && update.Action != "" {
				summary = update.Action
			}
			ev.Payload = &pb.GraphEvent_FileDelta{
				FileDelta: &pb.FileDelta{
					Summary:  summary,
					Path:     update.Path,
					ParentId: n.Edges["parent_id"],
				},
			}
		case flows.EventFlowLifecycle:
			config, state, ok := decodeFlowLifecycleNode(n)
			if !ok {
				slog.Warn("skipping flow_lifecycle node with invalid payload", "node_id", n.ID)
				continue
			}

			var agents []*pb.AgentRecord
			for _, a := range state.Agents {
				agents = append(agents, &pb.AgentRecord{
					AgentId:           a.AgentID,
					Passed:            a.Passed,
					Instruction:       a.Instruction,
					VerificationTrace: a.VerificationTrace,
					CandidateId:       a.CandidateID,
					BaseRef:           a.BaseRef,
					TargetRef:         a.TargetRef,
					Files:             mapFileChangeSummaries(a.Files),
				})
			}

			ev.Payload = &pb.GraphEvent_FlowExecution{
				FlowExecution: &pb.FlowExecution{
					FlowId:   config.FlowID,
					TaskId:   config.TaskID,
					Task:     config.TaskPrompt,
					Status:   mapFlowStatus(state.Status),
					Summary:  state.Summary,
					Error:    state.Error,
					Agents:   agents,
					EpicPlan: MapEpicPlanToProto(state.EpicPlan),
				},
			}
		default:
			ev.Payload = &pb.GraphEvent_Message{
				Message: &pb.Message{
					Type: pb.MessageType_SYSTEM,
					Text: n.Content,
				},
			}
		}

		pbEvents = append(pbEvents, ev)
	}

	return pbEvents
}

func ProjectEvents(nodes []thinkgraph.Node) []*pb.GraphEvent {
	return ProjectEventsForTrack(nodes, "")
}

func mapBranchTagStateToProto(ts thinkgraph.BranchTagState) *pb.BranchTagState {
	var horizonStr string
	if ts.DigestionHorizonEvent != uuid.Nil() {
		horizonStr = ts.DigestionHorizonEvent.String()
	}
	return &pb.BranchTagState{
		PinnedTags:            append([]string(nil), ts.PinnedTags...),
		EpochTags:             append([]string(nil), ts.EpochTags...),
		FastTags:              append([]string(nil), ts.FastTags...),
		WarmTurnsRemaining:    int32(ts.WarmTurnsRemaining),
		DigestionHorizonEvent: horizonStr,
	}
}

func MarshalSyncHistory(
	recentEvents []thinkgraph.Node,
	digests []thinkgraph.DigestMeta,
	focus thinkgraph.AttentionFocus,
	nextCursor string,
	hasMore bool,
	address ProjectionCoordinate,
	tagStates ...thinkgraph.BranchTagState,
) ([]byte, error) {
	pbEvents := ProjectEventsForTrack(recentEvents, address.ProjectionID)

	pbDigests := make(map[string]*pb.DigestMeta, len(digests))
	for _, d := range digests {
		pbDigests[d.ID.String()] = mapDigestMetaToProto(d)
	}

	pbFocus := &pb.AttentionFocus{
		PrimaryFocus:   focus.PrimaryFocus,
		RelatedContext: focus.RelatedContext,
		DormantLenses:  focus.DormantLenses,
	}

	var pbTagState *pb.BranchTagState
	if len(tagStates) > 0 {
		pbTagState = mapBranchTagStateToProto(tagStates[0])
	}

	event := &pb.WSEvent{
		Payload: &pb.WSEvent_SyncHistory{
			SyncHistory: &pb.SyncHistory{
				RecentEvents: pbEvents,
				Digests:      pbDigests,
				Focus:        pbFocus,
				TagState:     pbTagState,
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
	pbEvents := ProjectEventsForTrack(events, "")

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

func MarshalStreamedGraphEvent(node thinkgraph.Node, address ProjectionCoordinate) ([]byte, error) {
	pbEvents := ProjectEventsForTrack([]thinkgraph.Node{node}, "")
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

func unmarshalLoadHistory(p *pb.LoadHistory) *InboundEvent {
	return &InboundEvent{
		Type: "load_history",
		LoadHistory: &LoadHistory{
			SpaceID:     p.SpaceId,
			ChatID:      p.ChatId,
			Cursor:      p.Cursor,
			Limit:       int(p.Limit),
			DigestLimit: int(p.DigestLimit),
		},
	}
}

func unmarshalLoadSubGraph(p *pb.LoadSubGraph) *InboundEvent {
	return &InboundEvent{
		Type: "load_sub_graph",
		LoadSubGraph: &LoadSubGraph{
			SpaceID: p.SpaceId,
			ChatID:  p.ChatId,
			GraphID: p.GraphId,
		},
	}
}

func unmarshalForkChat(p *pb.ForkChat) *InboundEvent {
	return &InboundEvent{
		Type: "fork_chat",
		ForkChat: &ForkChat{
			SpaceID:       p.SpaceId,
			ChatID:        p.ChatId,
			TargetEventID: p.TargetEventId,
		},
	}
}

func unmarshalInlineEdit(p *pb.InlineEdit) *InboundEvent {
	return &InboundEvent{
		Type: "inline_edit",
		InlineEdit: &InlineEdit{
			SpaceID:       p.SpaceId,
			ChatID:        p.ChatId,
			TargetEventID: p.TargetEventId,
			NewText:       p.NewText,
		},
	}
}

func unmarshalSwitchBranch(p *pb.SwitchBranch) *InboundEvent {
	return &InboundEvent{
		Type: "switch_branch",
		SwitchBranch: &SwitchBranch{
			SpaceID:      p.SpaceId,
			ChatID:       p.ChatId,
			TargetBranch: p.TargetBranch,
		},
	}
}