package flows

import (
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// FlowStrategy defines how candidate branches are processed after worker execution.
type FlowStrategy string

const (
	StrategySkip   FlowStrategy = "skip"
	StrategyManual FlowStrategy = "manual"
	StrategyReview FlowStrategy = "review"
	StrategyRefine FlowStrategy = "refine"
)

// EscalationFlow classifies the workflow scale recommended when escalating from the
// conversational "chat" role to the Lead Architect ("manager") or overriding a turn's flow.
type EscalationFlow string

const (
	EscalationFlowUnspecified EscalationFlow = ""
	EscalationFlowAuto        EscalationFlow = "auto"
	EscalationFlowFanOut      EscalationFlow = "fanout"
	EscalationFlowGuidedEpic  EscalationFlow = "guided_epic"
	EscalationFlowEpic        EscalationFlow = "epic"
)

// ParseEscalationFlow normalizes a raw flow identifier into a typed EscalationFlow,
// returning EscalationFlowUnspecified for blank or unrecognized strings.
func ParseEscalationFlow(raw string) EscalationFlow {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto":
		return EscalationFlowAuto
	case "fanout":
		return EscalationFlowFanOut
	case "guided_epic", "guided":
		return EscalationFlowGuidedEpic
	case "epic":
		return EscalationFlowEpic
	default:
		return EscalationFlowUnspecified
	}
}

// ValidAgentEscalationFlows returns the safe EscalationFlow enum values exposed to the
// conversational LLM tool schema (excluding autonomous batch "epic").
func ValidAgentEscalationFlows() []string {
	return []string{
		string(EscalationFlowAuto),
		string(EscalationFlowFanOut),
		string(EscalationFlowGuidedEpic),
	}
}

// TargetFlowName returns the concrete registry flow key for concrete EscalationFlows
// ("fanout", "guided_epic", "epic"), or "" when the Architect should choose automatically.
func (f EscalationFlow) TargetFlowName() string {
	switch f {
	case EscalationFlowFanOut, EscalationFlowGuidedEpic, EscalationFlowEpic:
		return string(f)
	default:
		return ""
	}
}

// Candidate encapsulates the canonical identity, file snapshots, and outcome of a candidate branch produced during a flow.
type Candidate struct {
	ID          string    // Bare canonical ID (e.g., "<chatID>-flow-<uuid>-agent-1")
	AgentID     string    // Logical role label (e.g., "agent-1", "synthesis")
	LeafNodeID  uuid.UUID // Tail graph node ID for this candidate's subgraph branch
	Passed      bool
	Trace       string
	Diff        string
	Files       map[string]string // Relative file path -> full file content on this candidate branch
	RawPayload  string
	Instruction string
}

func (c Candidate) BranchRef() string {
	return "candidate/" + c.ID
}

func (c Candidate) TagRef() string {
	return "proposal-" + c.ID
}

// FlowAction identifies a primitive execution capability dispatched by FlowRunner.
type FlowAction string

const (
	ActionRunLLM          FlowAction = "run_llm"
	ActionSpawnAgents     FlowAction = "spawn_agents"
	ActionGate            FlowAction = "gate"
	ActionResolve         FlowAction = "resolve"
	ActionSubFlow         FlowAction = "sub_flow"
	ActionRequestStrategy FlowAction = "request_strategy"
	ActionSynthesize      FlowAction = "synthesize"
	ActionManualReview    FlowAction = "manual_review"
	ActionFinish          FlowAction = "finish"
	ActionError           FlowAction = "error"
)

// GateKind classifies a blocking checkpoint evaluated by a Gatekeeper.
type GateKind string

const (
	GateKindStrategy        GateKind = "strategy"
	GateKindApproval        GateKind = "approval"
	GateKindCandidateReview GateKind = "candidate_review"
	GateKindPlanReview      GateKind = "plan_review"
	GateKindNodeRecovery    GateKind = "node_recovery"
	GateKindPhaseContinue   GateKind = "phase_continue"
)

// PhaseGateAction identifies how a GuidedEpicFlow phase gate resolves.
type PhaseGateAction string

const (
	PhaseGateContinue PhaseGateAction = "continue"
	PhaseGateSteer    PhaseGateAction = "steer"
	PhaseGateStop     PhaseGateAction = "stop"
)

// PhaseGateDecision captures the user's (or server timer's) decision at a GateKindPhaseContinue checkpoint.
type PhaseGateDecision struct {
	Action        PhaseGateAction `json:"action"`
	Guidance      string          `json:"guidance,omitempty"`
	AutoContinued bool            `json:"auto_continued,omitempty"`
}

// PhaseGateRequest describes the completed wave and upcoming work packages presented at a Guided Epic phase gate.
type PhaseGateRequest struct {
	PhaseIndex          int       `json:"phase_index"`
	TotalPackages       int       `json:"total_packages"`
	CompletedPackages   int       `json:"completed_packages"`
	CompletedPackageIDs []string  `json:"completed_package_ids,omitempty"`
	NextPackageIDs      []string  `json:"next_package_ids,omitempty"`
	Prompt              string    `json:"prompt"`
	SummaryNodeID       uuid.UUID `json:"summary_node_id,omitempty"`
}

// RecoveryAction identifies how the user resolves stalled/failed nodes in an EpicFlow.
type RecoveryAction string

const (
	RecoveryRetry       RecoveryAction = "retry"
	RecoveryForceAccept RecoveryAction = "force_accept"
	RecoveryReplan      RecoveryAction = "replan"
	RecoverySkip        RecoveryAction = "skip"
)

// NodeRecoveryDecision captures the user's recovery choice at a GateKindNodeRecovery checkpoint.
type NodeRecoveryDecision struct {
	Action           RecoveryAction `json:"action"`
	TargetPackageIDs []string       `json:"target_package_ids,omitempty"`
	Guidance         string         `json:"guidance,omitempty"`
	AgentCount       int            `json:"agent_count,omitempty"`
}

// CognitionSpec configures a single LLM execution step within a flow.
type CognitionSpec struct {
	Role                 string   // Role name in ThinkState RolesConfig (e.g., "chat", "manager", "worker", "planner", "critic")
	Prompt               string   // Catalyst prompt instruction for this step
	ContextDigest        string   // Optional grounding digest injected into LongTermMemory
	TargetFiles          []string // Optional workbench paths to materialize
	TargetSubGraph       string   // "parent" or "flow" (defaults to "parent")
	ParentNodeID         uuid.UUID
	AnticipateResponse   bool
	AllowTools           bool
	IncludeParentContext bool // When true on non-parent subgraphs, loads trajectory & digests from ParentAddress
}

// GateSpec configures a checkpoint step within a flow.
type GateSpec struct {
	Kind           GateKind
	Prompt         string
	CandidateRef   string
	ParentNodeID   uuid.UUID
	Plan           *EpicGraphPlan
	FailedPackages []WorkPackage
	Phase          *PhaseGateRequest
}

// ResolutionSpec configures how candidate branches are accepted or rejected.
type ResolutionSpec struct {
	CandidateIDs []string
	Accept       bool
	Reason       string
	FinalizeRest bool
}

// StepResult captures the folded output of a completed step in FlowState.
type StepResult struct {
	StepID        string
	Action        FlowAction
	Text          string
	NodeID        uuid.UUID
	ToolYielded   bool
	YieldedKind   string
	YieldedData   any
	Candidates    []Candidate
	AgentRecords  []AgentRecord
	JoinNodeID    uuid.UUID
	OptionsID     uuid.UUID
	Approved      bool
	Reason        string
	Strategy      FlowStrategy
	AutoAccept    bool
	PhaseDecision *PhaseGateDecision
	Aborted       bool
}

// StepOutcome is returned by a StepExecutor after executing a single FlowDirective.
type StepOutcome struct {
	StepID        string
	Text          string
	NodeID        uuid.UUID
	ToolYielded   bool
	YieldedKind   string
	YieldedData   any
	Candidates    []Candidate
	AgentRecords  []AgentRecord
	LeafNodeIDs   []uuid.UUID
	JoinNodeID    uuid.UUID
	OptionsID     uuid.UUID
	Strategy      FlowStrategy
	AutoAccept    bool
	Approved      *bool
	Reason        string
	TunedPlan     *EpicGraphPlan
	Recovery      *NodeRecoveryDecision
	PhaseDecision *PhaseGateDecision
	Synthesized   *Candidate
	Resolved      bool
	Aborted       bool
}

// FlowState holds the accumulated state passed to Flow.Next on each reducer step.
type FlowState struct {
	Prompt               string
	RoleOverride         string // Optional explicit starting role ("chat" or "manager")
	FlowOverride         string // Optional explicit flow name (e.g. "guided_epic", "epic") bypassing Manager tool selection
	AdditionalContext    string // Optional extra user notes attached to a shortcut prompt
	InitialTasks         []SubAgentTask
	Candidates           []Candidate
	AgentRecords         []AgentRecord
	UserStrategy         FlowStrategy
	AutoAccept           bool
	LastJoinNodeID       uuid.UUID
	LastOptionsNodeID    uuid.UUID
	StepHistory          []StepResult
	StepOutputs          map[string]StepResult
	LastStep             *StepResult
	PlanApproved         *bool
	ApprovalReason       string
	Synthesized          *Candidate
	SynthesisDone        bool
	ResolutionDone       bool
	Aborted              bool
	CompletedSteps       map[string]bool
	EpicPlan             *EpicGraphPlan
	PlanNodeID           uuid.UUID
	PlanParseAttempts    int
	WaveIndex            int
	ActivePackageIDs     []string
	LastCompletedWaveIDs []string
	PendingWaveAcceptIDs []string
	PendingGatePackageID string
	RecoveryDecision     *NodeRecoveryDecision
	PhaseDecision        *PhaseGateDecision
	LastMilestoneNodeID  uuid.UUID
	FinalSignOffDone     bool
}

// FlowDirective is the command a Flow returns to direct FlowRunner.
type FlowDirective struct {
	StepID           string
	Action           FlowAction
	Summary          string
	Tasks            []SubAgentTask
	AutoAccept       bool
	Cognition        *CognitionSpec
	Gate             *GateSpec
	Resolution       *ResolutionSpec
	SubFlow          Flow
	SubFlowState     *FlowState
	SubGraphPrefix   thinkgraph.GraphPrefix // Optional subgraph prefix override (e.g., PrefixEpic -> epic-<uuid>)
	Plan             *EpicGraphPlan         // Optional compiled or updated EpicGraphPlan to persist in FlowState
	TargetPackageIDs []string               // Work package IDs dispatched in this directive
	Error            error
}

// SubAgentTask defines a single isolated work unit for a sub-agent.
type SubAgentTask struct {
	AgentID       string
	ContextDigest string
	Instruction   string
	TargetFiles   []string
	RetryPrompt   string
	ParentNodeIDs []uuid.UUID // Optional causal parent node IDs in the target subgraph
}

// FlowContext provides stable execution metadata to FlowRunner and StepExecutors.
type FlowContext struct {
	FlowID         string
	SpaceID        string
	BaseAgentRules string
	FlowSummary    string
}

// Flow encapsulates the decision logic for a specific orchestration pattern.
type Flow interface {
	Name() string
	MaxSteps() int
	Next(state FlowState) FlowDirective
}
