package api

import (
	"encoding/json"
	"log/slog"
	"time"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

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
			Status:    ref.Status,
			Additions: int32(ref.Additions),
			Deletions: int32(ref.Deletions),
		})
	}
	return out
}

// ProjectEvents iterates over raw generic graph nodes, extracts the strongly typed domain payloads,
// and maps them natively into Protobuf envelopes. It applies to both Main Timelines and SubGraphs.
func ProjectEvents(nodes []thinkgraph.Node) []*pb.GraphEvent {
	var pbEvents []*pb.GraphEvent

	for _, n := range nodes {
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
					VerificationStatus: payload.VerificationStatus,
					ResolutionStatus:   payload.ResolutionStatus,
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
			var config flows.FlowData
			if err := json.Unmarshal(n.Data, &config); err != nil {
				slog.Warn("skipping flow_lifecycle node with invalid payload", "node_id", n.ID, "error", err)
				continue
			}

			var state flows.FlowExecutionState
			if len(n.MaterializedState) > 0 {
				if err := json.Unmarshal(n.MaterializedState, &state); err != nil {
					slog.Warn("failed unmarshaling flow materialized state", "node_id", n.ID, "error", err)
				}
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
					FlowId:  config.FlowID,
					TaskId:  config.TaskID,
					Task:    config.TaskPrompt,
					Status:  mapFlowStatus(state.Status),
					Summary: state.Summary,
					Error:   state.Error,
					Agents:  agents,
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
