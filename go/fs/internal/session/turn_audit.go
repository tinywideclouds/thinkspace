package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func summarizeDeliveryError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 280 {
		return msg[:280] + "…"
	}
	return msg
}

func (s *ChatSession) setPromptDeliveryMetadata(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	promptID uuid.UUID,
	status string,
	errMsg string,
	sink gate.EventSink,
) {
	if s.broadcaster == nil || address == nil || promptID == uuid.Nil() {
		return
	}
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  promptID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{
			"delivery_status": status,
			"delivery_error":  errMsg,
		},
	}
	if err := s.broadcaster.MutateAndStream(ctx, address, mut, promptID, sink); err != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "failed updating prompt delivery metadata", "prompt_id", promptID, "error", err)
	}
}

func (s *ChatSession) clearRecentFailedPrompts(ctx context.Context, address *thinkgraph.ChatAddress, sink gate.EventSink) {
	if s.workspaceManager == nil || s.workspaceManager.GraphRepository() == nil || address == nil {
		return
	}
	engine := thinkgraph.NewTraversalEngine(s.workspaceManager.GraphRepository())
	checked := 0
	_ = engine.WalkTimelineReverse(ctx, address, func(n thinkgraph.Node) bool {
		checked++
		if checked > 6 {
			return false
		}
		if n.Type == thinkgraph.EventPrompt && n.Metadata["delivery_status"] == "failed" {
			s.setPromptDeliveryMetadata(ctx, address, n.ID, "", "", sink)
		}
		return true
	})
}

func (s *ChatSession) isPromptStillTail(ctx context.Context, address *thinkgraph.ChatAddress, catalystID uuid.UUID) bool {
	if s.workspaceManager == nil || s.workspaceManager.GraphRepository() == nil || address == nil {
		return false
	}
	engine := thinkgraph.NewTraversalEngine(s.workspaceManager.GraphRepository())
	nodes, _, _, err := engine.GetTimelinePage(ctx, address, "", 1)
	if err != nil || len(nodes) == 0 {
		return false
	}
	return nodes[len(nodes)-1].ID == catalystID
}

// recordTurnFailure writes a durable EventSystem audit record to the isolated "system" subgraph
// for every failed or interrupted turn, and stamps delivery_status="failed" onto the catalyst
// EventPrompt whenever zero response nodes were persisted onto the main timeline.
func (s *ChatSession) recordTurnFailure(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	catalystID uuid.UUID,
	runErr error,
	sink gate.EventSink,
) {
	errSummary := summarizeDeliveryError(runErr)
	unanswered := s.isPromptStillTail(context.Background(), address, catalystID)

	if sysAddr := s.GetSystemAddress(); sysAddr != nil && s.broadcaster != nil {
		auditText := fmt.Sprintf("Turn failed before response: %s", errSummary)
		if !unanswered {
			auditText = fmt.Sprintf("Turn interrupted after partial response: %s", errSummary)
		}
		sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, auditText)
		sysEv.Edges = map[string]string{"parent_id": catalystID.String()}
		sysEv.Metadata["think_state"] = s.ActiveThinkState()
		sysEv.Metadata["branch"] = address.SubGraph.Name
		if !unanswered {
			sysEv.Metadata["partial_response"] = "true"
		}
		if appendErr := s.broadcaster.AppendAndStream(context.Background(), sysAddr, sysEv, nil); appendErr != nil && s.logger != nil {
			s.logger.WarnContext(ctx, "failed recording turn failure in system subgraph", "error", appendErr)
		}
	}

	if unanswered && !errors.Is(runErr, context.Canceled) {
		s.setPromptDeliveryMetadata(context.Background(), address, catalystID, "failed", errSummary, sink)
	}
}
