package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func SummarizeDeliveryError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	runes := []rune(msg)
	if len(runes) > 280 {
		return string(runes[:280]) + "…"
	}
	return msg
}

func isNonReplyStructuralTimelineNode(evType thinkgraph.EventType) bool {
	return evType == thinkgraph.EventBranchFork ||
		evType == thinkgraph.EventBranchAnchor ||
		evType == thinkgraph.EventThinkStateTransition
}

// TurnAuditor records failed or interrupted turn audit entries onto the isolated "system"
// subgraph and manages delivery_status / delivery_error metadata badges on catalyst prompts.
type TurnAuditor struct {
	logger       *slog.Logger
	graphRepo    thinkgraph.GraphRepository
	broadcaster  *topology.Broadcaster
	sysAddrFn    func() *thinkgraph.ChatAddress
	thinkStateFn func() string
}

func NewTurnAuditor(
	logger *slog.Logger,
	graphRepo thinkgraph.GraphRepository,
	broadcaster *topology.Broadcaster,
	sysAddrFn func() *thinkgraph.ChatAddress,
	thinkStateFn func() string,
) *TurnAuditor {
	return &TurnAuditor{
		logger:       logger,
		graphRepo:    graphRepo,
		broadcaster:  broadcaster,
		sysAddrFn:    sysAddrFn,
		thinkStateFn: thinkStateFn,
	}
}

func (a *TurnAuditor) SetPromptDeliveryMetadata(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	promptID uuid.UUID,
	status string,
	errMsg string,
	sink gate.EventSink,
) {
	if a == nil || a.broadcaster == nil || address == nil || promptID == uuid.Nil() {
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
	if err := a.broadcaster.MutateAndStream(ctx, address, mut, promptID, sink); err != nil && a.logger != nil {
		a.logger.WarnContext(ctx, "failed updating prompt delivery metadata", "prompt_id", promptID, "error", err)
	}
}

func (a *TurnAuditor) ClearRecentFailedPrompts(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	sink gate.EventSink,
) {
	if a == nil || a.graphRepo == nil || address == nil {
		return
	}
	engine := thinkgraph.NewTraversalEngine(a.graphRepo)
	checked := 0
	_ = engine.WalkTimelineReverse(ctx, address, func(n thinkgraph.Node) bool {
		if isNonReplyStructuralTimelineNode(n.Type) {
			return true
		}
		checked++
		if checked > 6 {
			return false
		}
		if n.Type == thinkgraph.EventPrompt && n.Metadata["delivery_status"] != "" {
			a.SetPromptDeliveryMetadata(ctx, address, n.ID, "", "", sink)
		}
		return true
	})
}

func (a *TurnAuditor) IsPromptStillTail(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	catalystID uuid.UUID,
) bool {
	if a == nil || a.graphRepo == nil || address == nil {
		return false
	}
	engine := thinkgraph.NewTraversalEngine(a.graphRepo)
	var latestConversationalID uuid.UUID
	_ = engine.WalkTimelineReverse(ctx, address, func(n thinkgraph.Node) bool {
		if n.IsHidden() || isNonReplyStructuralTimelineNode(n.Type) {
			return true
		}
		latestConversationalID = n.ID
		return false
	})
	return latestConversationalID == catalystID
}

func (a *TurnAuditor) RecordTurnFailure(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	catalystID uuid.UUID,
	runErr error,
	sink gate.EventSink,
) {
	if a == nil || address == nil {
		return
	}
	errSummary := SummarizeDeliveryError(runErr)
	unanswered := a.IsPromptStillTail(context.Background(), address, catalystID)

	var sysAddr *thinkgraph.ChatAddress
	if a.sysAddrFn != nil {
		sysAddr = a.sysAddrFn()
	}
	activeThinkState := ""
	if a.thinkStateFn != nil {
		activeThinkState = a.thinkStateFn()
	}

	if sysAddr != nil && a.broadcaster != nil {
		auditText := fmt.Sprintf("Turn failed before response: %s", errSummary)
		if !unanswered {
			auditText = fmt.Sprintf("Turn interrupted after partial response: %s", errSummary)
		}
		sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, auditText)
		sysEv.Edges = map[string]string{"parent_id": catalystID.String()}
		sysEv.Metadata["think_state"] = activeThinkState
		sysEv.Metadata["branch"] = address.SubGraph.Name
		if !unanswered {
			sysEv.Metadata["partial_response"] = "true"
		}
		if appendErr := a.broadcaster.AppendAndStream(context.Background(), sysAddr, sysEv, nil); appendErr != nil && a.logger != nil {
			a.logger.WarnContext(ctx, "failed recording turn failure in system subgraph", "error", appendErr)
		}
	}

	if unanswered && !errors.Is(runErr, context.Canceled) {
		a.SetPromptDeliveryMetadata(context.Background(), address, catalystID, "failed", errSummary, sink)
	}
}