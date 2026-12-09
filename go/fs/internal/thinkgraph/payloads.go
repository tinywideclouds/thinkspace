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

type BranchAnchor struct {
	ParentBranch string    `json:"parent_branch"`
	ForkPoint    uuid.UUID `json:"fork_point"`
}

// BranchJoin is the symmetric diamond-closing counterpart to BranchAnchor.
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
