package api

import (
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// TurnUI implements gate.EventSink and gate.Gatekeeper over a ConnectionManager,
// translating domain ChatAddresses into transport ProjectionCoordinates.
type TurnUI struct {
	*ConnectionManager
}

func NewTurnUI(connectionManager *ConnectionManager) *TurnUI {
	return &TurnUI{
		ConnectionManager: connectionManager,
	}
}

func (ui *TurnUI) StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) {
	if ui == nil || ui.ConnectionManager == nil || text == "" {
		return
	}
	data, err := facade.MarshalChatStream(nodeID, text, facade.CoordinateFromAddress(address))
	if err != nil {
		ui.logger.Error("failed to marshal chat stream envelope", "error", err, "node_id", nodeID)
		return
	}
	ui.SendBytes(data)
}

func (ui *TurnUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if ui == nil || ui.ConnectionManager == nil || address == nil {
		return
	}

	data, err := facade.MarshalStreamedGraphEvent(node, facade.CoordinateFromAddress(address))
	if err != nil {
		ui.logger.Error("failed to marshal streamed graph event envelope", "error", err, "node_id", node.ID)
		return
	}
	ui.SendBytes(data)
}
