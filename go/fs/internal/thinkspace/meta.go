package thinkspace

import (
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const WorkbenchLocation = "workbench"

// NodeChunk wraps a streamed text delta with its target node ID and 3-tier projection coordinate
// (SpaceID, ChatID, ProjectionID) so concurrent subgraphs and chat switches never collide on the wire.
type NodeChunk struct {
	NodeID       uuid.UUID
	Text         string
	SpaceID      string
	ChatID       string
	ProjectionID string
}

// NewNodeChunk constructs a coordinate-addressed NodeChunk from a ChatAddress.
func NewNodeChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string) NodeChunk {
	chunk := NodeChunk{
		NodeID: nodeID,
		Text:   text,
	}
	if address != nil {
		chunk.SpaceID = address.ProjectID
		chunk.ChatID = address.ChatID
		chunk.ProjectionID = address.SubGraph.Name
		if chunk.ProjectionID == "" {
			chunk.ProjectionID = thinkgraph.MainSubGraphName
		}
	}
	return chunk
}

// ChatMeta separates the stable directory ID from the mutable display name.
type ChatMeta struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	CreatedAt              time.Time `json:"created_at"`
	ActiveThinkState       string    `json:"active_think_state"`
	InitializedThinkStates []string  `json:"initialized_think_states"`

	// Topology Routing
	ActiveBranch   string            `json:"active_branch"`
	BranchGraphIDs map[string]string `json:"branch_graph_ids,omitempty"`

	// Memory Sliding Window State
	DigestionHorizon  uuid.UUID `json:"digestion_horizon,omitempty"`
	EvaluationHorizon uuid.UUID `json:"evaluation_horizon,omitempty"`
}
