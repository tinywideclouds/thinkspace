package thinkspace

import (
	"strings"
	"time"

	"uuid"
)

const (
	WorkbenchLocation   = "workbench"
	DefaultSourceRootID = "main"
)

// NormalizeSourceRootID canonicalizes a source root identifier, defaulting empty strings to "main".
func NormalizeSourceRootID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultSourceRootID
	}
	return trimmed
}

// CreateSpaceOptions configures a newly materialized ThinkSpace directory on disk.
type CreateSpaceOptions struct {
	ID         string
	Name       string
	ThinkState string
}

// CreateChatOptions configures optional source-root binding, initial ThinkState, and per-chat
// focus/convention instructions on chat creation.
type CreateChatOptions struct {
	Name             string
	SourceRoot       string
	ActiveThinkState string
	FocusPrompt      string
}

// ChatMeta separates the stable directory ID from the mutable display name and binds the chat
// to a single SourceRoot inside the ThinkSpace's Workbench (defaulting to "main").
type ChatMeta struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	CreatedAt              time.Time `json:"created_at"`
	SourceRoot             string    `json:"source_root,omitempty"`
	ActiveThinkState       string    `json:"active_think_state"`
	InitializedThinkStates []string  `json:"initialized_think_states"`

	// Topology Routing
	ActiveBranch   string            `json:"active_branch"`
	BranchGraphIDs map[string]string `json:"branch_graph_ids,omitempty"`

	// Memory Sliding Window State
	DigestionHorizon  uuid.UUID `json:"digestion_horizon,omitempty"`
	EvaluationHorizon uuid.UUID `json:"evaluation_horizon,omitempty"`
}

// EffectiveSourceRoot returns the chat's bound SourceRoot ID, defaulting to "main" when omitted.
func (m ChatMeta) EffectiveSourceRoot() string {
	return NormalizeSourceRootID(m.SourceRoot)
}
