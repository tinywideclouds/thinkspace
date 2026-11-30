package turn

import (
	"context"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type ContextStage int

const (
	ContextStageUnspecified ContextStage = iota
	ContextStageManager
	ContextStageWorker
)

type TurnContext struct {
	SpaceID             string
	ChatID              string
	ResponseID          uuid.UUID
	PreviewID           string
	PreviewMarkdown     string
	Stage               ContextStage
	ManagerSystemPrompt string
	LongTermMemory      []string
	RecentHistory       []string
	FileContexts        []FileContext
	Focus               thinkgraph.AttentionFocus
}

type FileContext struct {
	Path       string
	Level      string
	TokenCount int
}

type ContextApprovalDecision struct {
	Approved               bool
	RetainedFilePaths      []string
	RetainedHistoryIndices []int
}

// CandidateReviewOption describes a single selectable candidate branch in a roster review checkpoint.
type CandidateReviewOption struct {
	CandidateID       string                    `json:"candidate_id"`
	BranchRef         string                    `json:"branch_ref"`
	AgentID           string                    `json:"agent_id,omitempty"`
	Passed            bool                      `json:"passed"`
	IsSynthesis       bool                      `json:"is_synthesis,omitempty"`
	VerificationTrace string                    `json:"verification_trace,omitempty"`
	Files             []workbench.FileChangeRef `json:"files,omitempty"`
}

// CandidateReviewSelection captures the user's choice across a candidate review roster.
// When Accepted is true and SelectedBranch is non-empty, SelectedBranch is merged and
// all other roster candidates are rejected; when Accepted is false, all candidates are rejected.
type CandidateReviewSelection struct {
	SelectedBranch string `json:"selected_branch"`
	Accepted       bool   `json:"accepted"`
	Reason         string `json:"reason,omitempty"`
}

// EventSink is a non-blocking output transport for streaming text chunks and graph node updates.
type EventSink interface {
	OnTextChunk(chunk thinkspace.NodeChunk)
	StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
	GetChunkChannel() chan<- thinkspace.NodeChunk
}

// Gatekeeper controls blocking human-in-the-loop or policy-driven checkpoints during turn execution.
type Gatekeeper interface {
	tools.TransitionGate
	ReviewContext(turnContext TurnContext) ContextApprovalDecision
	ChooseNextStep() (flows.FlowStrategy, bool)
	ReviewCandidateRoster(prompt string, options []CandidateReviewOption) CandidateReviewSelection
}

// StrategyGatekeeper is optionally implemented by transports (e.g. ChatBroker, ConnectionManager)
// to advertise ThinkState-neutral adversarial challenge availability and return any user retention override.
type StrategyGatekeeper interface {
	ChooseNextStepWithOptions(canChallenge bool) (strategy flows.FlowStrategy, autoAccept bool, challengeRetention string)
}

// ChallengeCapabilityProvider is optionally implemented by SessionState to report whether the
// active ThinkState supports adversarial black-box testing at the current gate.
type ChallengeCapabilityProvider interface {
	CanChallenge(address *thinkgraph.ChatAddress) bool
}

// PlanReviewGatekeeper is optionally implemented by a Gatekeeper to support interactive
// tuning of an EpicGraphPlan (adjusting agent counts, pinned gates, or instructions).
type PlanReviewGatekeeper interface {
	ReviewEpicPlan(plan *flows.EpicGraphPlan) (approved bool, tunedPlan *flows.EpicGraphPlan, reason string)
}

// NodeRecoveryGatekeeper is optionally implemented by a Gatekeeper to resolve stalled or
// failed work packages in an EpicFlow without invalidating completed waves.
type NodeRecoveryGatekeeper interface {
	RecoverEpicNodes(failedPackages []flows.WorkPackage, prompt string) flows.NodeRecoveryDecision
}

// PhaseGatekeeper is optionally implemented by a Gatekeeper (such as ChatBroker with a server-side
// countdown timer) to pause on the main timeline after each Guided Epic wave.
type PhaseGatekeeper interface {
	AwaitPhaseGate(req flows.PhaseGateRequest, autoContinueSeconds int) flows.PhaseGateDecision
}

type ContextReviewPolicy interface {
	ShouldReview(policy thinkspace.ReviewPolicySettings, turnContext TurnContext) bool
}

// SessionState exposes minimal read/eviction hooks on an active session without coupling steps to ChatSession.
type SessionState interface {
	ActiveThinkState() string
	DigestionHorizon() uuid.UUID
	ActiveBranch() string
	AllowGuidedEpic() bool
	AllowAgenticEpic() bool
	WrapPolicyGatekeeper(gatekeeper Gatekeeper) Gatekeeper
	EvictSubGraph(branch string)
}

// DigestionTrigger evaluates working memory growth after a manager turn and schedules background digestion.
type DigestionTrigger interface {
	EvaluateAndTrigger(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig)
}

// RunnerFactory constructs a FlowRunner scoped to a child flow subgraph.
type RunnerFactory func(
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	tracker *CandidateTracker,
	diamond *topology.DiamondObserver,
) *flows.FlowRunner
