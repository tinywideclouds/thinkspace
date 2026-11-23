package session

import (
	"log/slog"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// FlowScope composes CandidateTracker (VCS branch lifecycle) with topology.FlowNode
// (parent SubGraph lifecycle projection) to satisfy signals.FlowHandle.
type FlowScope struct {
	*CandidateTracker
	*topology.FlowNode
}

func NewFlowScope(
	logger *slog.Logger,
	service *workspace.Service,
	broadcaster *GraphBroadcaster,
	chatAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	flowNodeID uuid.UUID,
) *FlowScope {
	if broadcaster == nil {
		broadcaster = NewGraphBroadcasterFromService(logger, service)
	}
	return &FlowScope{
		CandidateTracker: NewCandidateTracker(service, chatAddress),
		FlowNode:         topology.NewFlowNode(logger, broadcaster, chatAddress, flowNodeID),
	}
}
