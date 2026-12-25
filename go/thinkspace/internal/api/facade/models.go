package facade

import (
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ProjectionCoordinate is the 3-tier routing address required by the frontend's async WebSocket cache.
type ProjectionCoordinate struct {
	SpaceID      string
	ChatID       string
	ProjectionID string
}

// CoordinateFromAddress maps a domain ChatAddress into its 3-tier transport ProjectionCoordinate.
func CoordinateFromAddress(address *thinkgraph.ChatAddress) ProjectionCoordinate {
	if address == nil {
		return ProjectionCoordinate{}
	}
	proj := address.SubGraph.Name
	if proj == "" {
		proj = thinkgraph.MainSubGraphName
	}
	return ProjectionCoordinate{
		SpaceID:      address.ProjectID,
		ChatID:       address.ChatID,
		ProjectionID: proj,
	}
}

type SpaceState struct {
	ID           string
	Name         string
	IsConfigured bool
}

// ComposerModePreset describes a selectable role/model tier exposed to the composer UI beside [Send].
type ComposerModePreset struct {
	ID              string
	Label           string
	Description     string
	Role            string
	Model           string
	Thinking        string
	DefaultStrategy string
}

type CandidateReviewOption struct {
	CandidateID       string                    `json:"candidateId"`
	BranchRef         string                    `json:"branchRef"`
	AgentID           string                    `json:"agentId,omitempty"`
	Passed            bool                      `json:"passed"`
	IsSynthesis       bool                      `json:"isSynthesis,omitempty"`
	VerificationTrace string                    `json:"verificationTrace,omitempty"`
	Files             []workbench.FileChangeRef `json:"files,omitempty"`
}

// PhaseGateState describes the outbound server-authoritative state of a Guided Epic phase gate,
// including its live countdown deadline or paused remaining lease.
type PhaseGateState struct {
	Request          flows.PhaseGateRequest
	AutoContinueAt   string
	RemainingSeconds int
	Paused           bool
}

type InboundEvent struct {
	Type                  string
	SubmitPrompt          *SubmitPrompt
	RetryTurn             *RetryTurn
	CancelTurn            *CancelTurn
	StartAside            *StartAside
	SubmitAsidePrompt     *SubmitAsidePrompt
	RejoinAside           *RejoinAside
	CancelAsideTurn       *CancelAsideTurn
	ParkAside             *ParkAside
	SelectStrategy        *SelectStrategy
	ReviewDecision        *ReviewDecision
	ApproveContext        *ApproveContext
	ScaffoldDecision      *ScaffoldDecision
	PhaseGateDecision     *PhaseGateDecision
	PausePhaseGate        *PausePhaseGate
	PlanReviewDecision    *PlanReviewDecision
	ModelFallbackDecision *ModelFallbackDecision
	FlowRecoveryDecision  *FlowRecoveryDecision
	LoadHistory           *LoadHistory
	LoadSubGraph          *LoadSubGraph
	ForkChat              *ForkChat
	InlineEdit            *InlineEdit
	SwitchBranch          *SwitchBranch
}

type SubmitPrompt struct {
	Text              string
	SpaceID           string
	ChatID            string
	FlowOverride      flows.EscalationFlow
	TargetFlow        string
	RoleOverride      string
	ContextStrategy   string
	ModelOverride     string
	ThinkingOverride  string
	AdditionalContext string
	ContextSources    []cognition.ContextSource
}

func (s SubmitPrompt) EffectiveTargetFlow() string {
	if trimmed := s.TargetFlow; trimmed != "" && trimmed != "auto" {
		return trimmed
	}
	return s.FlowOverride.TargetFlowName()
}

type RetryTurn struct {
	SpaceID          string
	ChatID           string
	TargetEventID    string
	RoleOverride     string
	TargetFlow       string
	ContextStrategy  string
	ModelOverride    string
	ThinkingOverride string
}

type CancelTurn struct {
	SpaceID string
	ChatID  string
}

type StartAside struct {
	SpaceID         string
	ChatID          string
	ForkPoint       string
	InitialPrompt   string
	ContextSources  []cognition.ContextSource
	ContextStrategy string
}

type SubmitAsidePrompt struct {
	SpaceID           string
	ChatID            string
	AsideBranch       string
	Text              string
	AdditionalContext string
	ContextSources    []cognition.ContextSource
	ContextStrategy   string
	ModelOverride     string
	ThinkingOverride  string
}

type RejoinAside struct {
	SpaceID     string
	ChatID      string
	AsideBranch string
	Mode        thinkgraph.BranchJoinMode
}

type CancelAsideTurn struct {
	SpaceID     string
	ChatID      string
	AsideBranch string
}

type ParkAside struct {
	SpaceID     string
	ChatID      string
	AsideBranch string
}

type SelectStrategy struct {
	StrategyID         flows.FlowStrategy
	AutoAccept         bool
	ChallengeRetention string
}

type ReviewDecision struct {
	Branch           string
	SelectedBranches []string
	Accepted         bool
	Reason           string
}

type ApproveContext struct {
	Approved               bool
	RetainedFilePaths      []string
	RetainedHistoryIndices []int
	RetainedDigestIndices  []int
	BranchInstructions     map[string]string
}

type ScaffoldDecision struct {
	Approved         bool
	SelectedRuntime  thinkstate.Runtime
	LocalVerify      thinkstate.LocalVerifyLevel
	CustomConfigYAML string
}

type PhaseGateDecision struct {
	Action   flows.PhaseGateAction
	Guidance string
}

type PausePhaseGate struct {
	Paused bool
}

type PlanReviewDecision struct {
	Approved  bool
	TunedPlan *flows.EpicGraphPlan
	Reason    string
}

type ModelFallbackDecision struct {
	Action gate.ModelFallbackAction
	Scope  gate.ModelFallbackScope
}

type FlowRecoveryDecision struct {
	Action           flows.RecoveryAction
	TargetPackageIDs []string
	Guidance         string
	AgentCount       int
}

type LoadHistory struct {
	SpaceID     string
	ChatID      string
	Cursor      string
	Limit       int
	DigestLimit int
}

type LoadSubGraph struct {
	SpaceID string
	ChatID  string
	GraphID string
}

type ForkChat struct {
	SpaceID       string
	ChatID        string
	TargetEventID string
}

type InlineEdit struct {
	SpaceID       string
	ChatID        string
	TargetEventID string
	NewText       string
}

type SwitchBranch struct {
	SpaceID      string
	ChatID       string
	TargetBranch string
}