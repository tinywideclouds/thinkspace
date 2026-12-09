package thinkspace

import (
	"time"

	"uuid"
)

const WorkbenchLocation = "workbench"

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
