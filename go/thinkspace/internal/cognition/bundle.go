package cognition

import "uuid"

// SystemRules defines the immutable laws of the current cognitive state.
type SystemRules struct {
	Persona               string
	FormattingConstraints string
}

// Mapbook is a literal book of maps mapping physical, conceptual, and temporal space.
type Mapbook struct {
	Maps map[string]string // e.g., "Structural", "Conceptual", "DigestRouter"
}

// ToolCallRecord captures a structured model tool invocation within an in-turn exchange,
// preserving optional provider call IDs and cryptographic thought signatures across iterations.
type ToolCallRecord struct {
	ID               string
	Name             string
	Args             map[string]any
	ThoughtSignature []byte
}

// ToolResponseRecord captures the structured output returned to the model for a ToolCallRecord.
type ToolResponseRecord struct {
	ID     string
	Name   string
	Output string
}

// TrajectoryEvent is a single beat in the working memory or in-turn tool exchange.
type TrajectoryEvent struct {
	ID           uuid.UUID
	Role         string // "user", "model", "system"
	Content      string
	ToolCall     *ToolCallRecord
	ToolResponse *ToolResponseRecord
}

// Trajectory represents the temporal working memory, its immediate catalyst,
// and any in-turn tool call/response exchanges executed after the catalyst.
//
// Memory is partitioned by mutation frequency for prefix-cache stability:
//   - StableMemory holds sticky workspace invariants and global untagged SpaceContexts
//     that stay anchored ahead of WorkingMemory.
//   - RecalledMemory holds turn-dynamic tag-matched digests and horizon metadata
//     that adapters place at the volatile tail alongside Workbench and Catalyst.
//   - LongTermMemory remains the combined view (StableMemory + RecalledMemory, or
//     legacy flat items when StableMemory/RecalledMemory are both unset).
type Trajectory struct {
	StableMemory   []string          // Prefix-stable sticky digests & global untagged SpaceContexts
	RecalledMemory []string          // Turn-dynamic horizon metadata & tag-recalled digests
	LongTermMemory []string          // Combined view (or legacy unpartitioned items)
	WorkingMemory  []TrajectoryEvent // Historical turns prior to Catalyst
	Catalyst       TrajectoryEvent   // The triggering user prompt/instruction
	InTurnEvents   []TrajectoryEvent // Chronological tool calls & tool responses after Catalyst
}

// HasPartitionedMemory reports whether StableMemory or RecalledMemory was explicitly populated.
func (t Trajectory) HasPartitionedMemory() bool {
	return len(t.StableMemory) > 0 || len(t.RecalledMemory) > 0
}

// EffectiveStableMemory returns StableMemory when partitioned memory is populated,
// falling back to LongTermMemory for legacy callers that only set LongTermMemory.
func (t Trajectory) EffectiveStableMemory() []string {
	if t.HasPartitionedMemory() {
		return t.StableMemory
	}
	return t.LongTermMemory
}

// EffectiveRecalledMemory returns RecalledMemory when partitioned memory is populated.
func (t Trajectory) EffectiveRecalledMemory() []string {
	if t.HasPartitionedMemory() {
		return t.RecalledMemory
	}
	return nil
}

// CombinedLongTermMemory returns all long-term memory entries in deterministic order
// (StableMemory followed by RecalledMemory when partitioned, or LongTermMemory otherwise).
func (t Trajectory) CombinedLongTermMemory() []string {
	if !t.HasPartitionedMemory() {
		return t.LongTermMemory
	}
	out := make([]string, 0, len(t.StableMemory)+len(t.RecalledMemory))
	out = append(out, t.StableMemory...)
	out = append(out, t.RecalledMemory...)
	return out
}

// WorkbenchItem represents a materialized focus element placed on the desk.
type WorkbenchItem struct {
	Path       string
	Content    string
	TokenCount int
}

// ContextSource represents an external reference attached via a bang command.
// URL is the canonical human-facing URL; RetrievalURL is always populated (equal to URL
// unless the source client supplied a dedicated machine/API endpoint for LLM retrieval).
type ContextSource struct {
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	RetrievalURL string `json:"retrievalUrl"`
	Description  string `json:"description,omitempty"`
}

// ThinkBundle is the finalized, structured state ready for LLM compilation or UI inspection.
//   - ActiveTags holds the current PrimaryFocus tags used for recall & horizon metadata.
//   - AutoStampTags optionally overrides which tags TurnExecutor stamps onto newly generated
//     conversational EventModel nodes (`nil` defaults to ActiveTags; non-nil empty `[]string{}`
//     suppresses automatic tag stamping under `umbrella_only` or `none` taxonomy policies).
type ThinkBundle struct {
	Rules           SystemRules
	Mapbook         Mapbook
	Trajectory      Trajectory
	Workbench       []WorkbenchItem
	ContextSources  []ContextSource
	ActiveTags      []string
	AutoStampTags   []string
	ContextStrategy string
}

// TagsToAutoStamp returns the tag slice TurnExecutor should stamp onto conversational replies.
func (b ThinkBundle) TagsToAutoStamp() []string {
	if b.AutoStampTags != nil {
		return b.AutoStampTags
	}
	return b.ActiveTags
}