package gate

import (
	"strings"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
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
	RetainedDigestIndices  []int
	BranchInstructions     map[string]string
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
// When multiple disjoint branches are selected for mechanical merge, SelectedBranches contains
// all chosen branches (and SelectedBranch mirrors SelectedBranches[0] for backwards compatibility).
type CandidateReviewSelection struct {
	SelectedBranch   string   `json:"selected_branch"`
	SelectedBranches []string `json:"selected_branches,omitempty"`
	Accepted         bool     `json:"accepted"`
	Reason           string   `json:"reason,omitempty"`
}

// EffectiveSelectedBranches returns the deduplicated list of selected branch refs (falling back to SelectedBranch).
func (s CandidateReviewSelection) EffectiveSelectedBranches() []string {
	if !s.Accepted {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, b := range s.SelectedBranches {
		trimmed := strings.TrimSpace(b)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		if single := strings.TrimSpace(s.SelectedBranch); single != "" {
			out = append(out, single)
		}
	}
	return out
}

// ModelFallbackAction identifies how a pre-chunk primary model failure should be handled.
type ModelFallbackAction string

const (
	ModelFallbackRetryPrimary ModelFallbackAction = "retry_primary"
	ModelFallbackUseFallback  ModelFallbackAction = "use_fallback"
	ModelFallbackCancel       ModelFallbackAction = "cancel"
)

// ModelFallbackScope controls how long a user's fallback choice applies before prompting again.
type ModelFallbackScope string

const (
	FallbackScopeUnspecified ModelFallbackScope = ""
	FallbackScopeAsk         ModelFallbackScope = "ask"
	FallbackScopeNextHour    ModelFallbackScope = "next_hour"
	FallbackScopeToday       ModelFallbackScope = "today"
	FallbackScopeAlways      ModelFallbackScope = "always"
)

// ModelFallbackRequest describes a pre-chunk primary model failure presented to the user or policy gate.
type ModelFallbackRequest struct {
	SpaceID       string `json:"space_id"`
	ChatID        string `json:"chat_id,omitempty"`
	Role          string `json:"role,omitempty"`
	PrimaryModel  string `json:"primary_model"`
	FallbackModel string `json:"fallback_model"`
	Reason        string `json:"reason"`
}

// ModelFallbackDecision captures the resolved action (and optional lease scope) for a pre-chunk failure.
type ModelFallbackDecision struct {
	Action       ModelFallbackAction `json:"action"`
	Scope        ModelFallbackScope  `json:"scope,omitempty"`
	AutoResolved bool                `json:"auto_resolved,omitempty"`
	LeaseSummary string              `json:"lease_summary,omitempty"`
}

// EventSink is a non-blocking output transport for streaming live text deltas and durable graph node updates,
// addressed uniformly by the domain's ChatAddress.
type EventSink interface {
	StreamTextChunk(address *thinkgraph.ChatAddress, nodeID uuid.UUID, text string)
	StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
}

// Gatekeeper controls blocking human-in-the-loop or policy-driven checkpoints during execution.
type Gatekeeper interface {
	tools.TransitionGate
	ReviewContext(turnContext TurnContext) ContextApprovalDecision
	ChooseNextStep() (flows.FlowStrategy, bool)
	ReviewCandidateRoster(prompt string, options []CandidateReviewOption) CandidateReviewSelection
}

// ModelFallbackGatekeeper is optionally implemented by transports (ChatBroker, PolicyGatekeeper)
// to resolve pre-chunk primary LLM failures interactively or via time-bounded policy leases.
type ModelFallbackGatekeeper interface {
	ResolveModelFallback(req ModelFallbackRequest) ModelFallbackDecision
}

// StrategyGatekeeper is optionally implemented by transports (e.g. ChatBroker, ConnectionManager)
// to advertise ThinkState-neutral adversarial challenge availability and return any user retention override.
type StrategyGatekeeper interface {
	ChooseNextStepWithOptions(canChallenge bool) (strategy flows.FlowStrategy, autoAccept bool, challengeRetention string)
}

// StrategyCapabilitiesGatekeeper extends StrategyGatekeeper with canMerge when 2+ candidates touch disjoint files.
type StrategyCapabilitiesGatekeeper interface {
	ChooseNextStepWithCapabilities(canChallenge bool, canMerge bool) (strategy flows.FlowStrategy, autoAccept bool, challengeRetention string)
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