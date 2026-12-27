package thinkgraph

import "uuid"

// --- Concrete Domain Entities ---

type Prompt struct {
	Content string `json:"content"`
	Amends  string `json:"amends,omitempty"`
}

type ModelResponse struct {
	Content         string `json:"content"`
	PromptTokens    int    `json:"prompt_tokens,omitempty"`
	CandidateTokens int    `json:"candidate_tokens,omitempty"`
	TotalTokens     int    `json:"total_tokens,omitempty"`
}

type Digest struct {
	Summary          string      `json:"summary"`
	IsSticky         bool        `json:"is_sticky"`
	SummarizedEvents []uuid.UUID `json:"summarized_events,omitempty"`
}

// ThinkStateTransition records a durable, inspectable ThinkState scaffold/transition pill
// on a conversation track while linking to its corresponding audit event in the "system" subgraph.
type ThinkStateTransition struct {
	FromThinkState      string    `json:"from_think_state,omitempty"`
	ToThinkState        string    `json:"to_think_state"`
	SourceRoot          string    `json:"source_root,omitempty"`
	Runtime             string    `json:"runtime,omitempty"`
	LocalVerify         string    `json:"local_verify,omitempty"`
	ConfigPath          string    `json:"config_path,omitempty"`
	ConfigAction        string    `json:"config_action,omitempty"`
	BackupPath          string    `json:"backup_path,omitempty"`
	ScaffoldDirectories []string  `json:"scaffold_directories,omitempty"`
	SystemEventID       uuid.UUID `json:"system_event_id,omitempty"`
}

type BranchAnchor struct {
	ParentBranch string    `json:"parent_branch"`
	ForkPoint    uuid.UUID `json:"fork_point"`
}

type BranchForkKind string

const (
	BranchForkAside  BranchForkKind = "aside"
	BranchForkMain   BranchForkKind = "main"
	BranchForkOrigin BranchForkKind = "origin"
)

// AsideStatusMetaKey is the metadata key stamped on EventBranchFork (kind="aside")
// vertices to track the mutable ref lifecycle ("open" <-> "ignored" -> "sealed").
const AsideStatusMetaKey = "aside_status"

type AsideStatus string

const (
	AsideStatusOpen    AsideStatus = "open"
	AsideStatusIgnored AsideStatus = "ignored"
	AsideStatusSealed  AsideStatus = "sealed"
)

// BranchFork records an outbound divergence on the parent timeline at ForkPoint
// (either an inline aside-<uuid> tangent or a full main-<shortid> conversation track).
type BranchFork struct {
	ForkedBranch  string         `json:"forked_branch"`
	ForkedGraphID GraphID        `json:"forked_graph_id,omitempty"`
	ParentBranch  string         `json:"parent_branch"`
	ForkPoint     uuid.UUID      `json:"fork_point,omitempty"`
	Kind          BranchForkKind `json:"kind"`
	Label         string         `json:"label,omitempty"`
}

// BranchJoin is the symmetric diamond-closing counterpart to BranchAnchor / BranchFork.
type BranchJoin struct {
	JoinedBranch     string         `json:"joined_branch"`
	JoinedGraphID    GraphID        `json:"joined_graph_id,omitempty"`
	ForkPoint        uuid.UUID      `json:"fork_point"`
	TipNodeID        uuid.UUID      `json:"tip_node_id,omitempty"`
	Mode             BranchJoinMode `json:"mode"`
	DigestID         uuid.UUID      `json:"digest_id,omitempty"`
	CompactedNodeIDs []uuid.UUID    `json:"compacted_node_ids,omitempty"`
}

type BranchJoinMode string

const (
	// BranchJoinSplice keeps both the primary turn/flow and the joined Aside turns verbatim in timeline & WorkingMemory.
	BranchJoinSplice BranchJoinMode = "splice"
	// BranchJoinAsideDigest compresses the Aside turns into a Digest while keeping the primary turn/flow verbatim.
	BranchJoinAsideDigest BranchJoinMode = "aside_digest"
	// BranchJoinMainDigest compresses the primary deep turn into a Digest (compacting its raw tokens from WorkingMemory)
	// while splicing the Aside turns verbatim onto the main timeline.
	BranchJoinMainDigest BranchJoinMode = "main_digest"
)

// SplicesJoinedBranch reports whether TraversalEngine should splice the joined branch's
// events directly into the parent timeline at this EventBranchJoin node.
func (m BranchJoinMode) SplicesJoinedBranch() bool {
	return m == BranchJoinSplice || m == BranchJoinMainDigest
}