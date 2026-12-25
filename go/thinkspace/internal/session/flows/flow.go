package flows

import (
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

// FlowStrategy defines how candidate branches are processed after worker execution.
type FlowStrategy string

const (
	StrategySkip      FlowStrategy = "skip"
	StrategyManual    FlowStrategy = "manual"
	StrategyReview    FlowStrategy = "review"
	StrategyRefine    FlowStrategy = "refine"
	StrategyChallenge FlowStrategy = "challenge"
	StrategyMerge     FlowStrategy = "merge"
)

// ExecutionMode distinguishes single-worker direct work, disjoint parallel collaborative assembly
// (mini-epic without LLM synthesis), and multi-branch competitive exploration.
type ExecutionMode string

const (
	ExecutionModeDefault       ExecutionMode = ""
	ExecutionModeDirect        ExecutionMode = "direct"
	ExecutionModeCollaborative ExecutionMode = "collaborative"
	ExecutionModeCompetitive   ExecutionMode = "competitive"
)

// NormalizeExecutionMode normalizes raw execution mode strings into a canonical ExecutionMode.
func NormalizeExecutionMode(raw string) ExecutionMode {
	switch ExecutionMode(strings.ToLower(strings.TrimSpace(raw))) {
	case ExecutionModeDirect, "single":
		return ExecutionModeDirect
	case ExecutionModeCollaborative, "collaborate", "parallel", "mini_epic", "disjoint", "merge":
		return ExecutionModeCollaborative
	case ExecutionModeCompetitive, "compete", "fanout":
		return ExecutionModeCompetitive
	default:
		return ExecutionModeDefault
	}
}

// ChallengeVerdict classifies whether a failing adversarial test exposed a real defect or spec ambiguity.
type ChallengeVerdict string

const (
	ChallengeVerdictRealBug       ChallengeVerdict = "real_bug"
	ChallengeVerdictSpecAmbiguity ChallengeVerdict = "spec_ambiguity"
)

// ChallengeDecision captures the structured verdict yielded by the arbitrator when adversarial tests fail.
type ChallengeDecision struct {
	Verdict     ChallengeVerdict `json:"verdict"`
	Rationale   string           `json:"rationale"`
	BugCritique string           `json:"bug_critique,omitempty"`
	Summary     string           `json:"summary"`
}

// ChallengeSpec configures an ActionChallenge black-box adversarial audit step.
type ChallengeSpec struct {
	CandidateID string
	Retention   string
	Prompt      string
}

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

// CandidateFileSelection specifies files to copy verbatim from a source candidate branch
// without regenerating code tokens (Paths: ["*"] copies all non-deleted files from CandidateID).
type CandidateFileSelection struct {
	CandidateID string   `json:"candidate_id"`
	Paths       []string `json:"paths"`
}

// WaveReworkSpec instructs the orchestrator to return a specific work package to pending
// with targeted architectural critique while letting clean sibling packages land.
type WaveReworkSpec struct {
	PackageID       string `json:"package_id"`
	BaseCandidateID string `json:"base_candidate_id,omitempty"`
	Critique        string `json:"critique"`
	AgentCount      int    `json:"agent_count,omitempty"`
}

// WaveReviewDecision captures the structured verdict yielded by the wave_reviewer role
// after inspecting a mechanically merged and verified wave.
type WaveReviewDecision struct {
	Rationale        string                   `json:"rationale"`
	MilestoneSummary string                   `json:"milestone_summary,omitempty"`
	FileSelections   []CandidateFileSelection `json:"file_selections,omitempty"`
	ReworkPackages   []WaveReworkSpec         `json:"rework_packages,omitempty"`
	RequireHumanGate bool                     `json:"require_human_gate,omitempty"`
}

// WaveReviewSpec configures an ActionReviewWave step executed at the end of a Kahn wave.
type WaveReviewSpec struct {
	WaveIndex              int
	CompletedPackageIDs    []string
	CandidateIDs           []string
	NextPackages           []WorkPackage
	Prompt                 string
	StreamMilestoneSummary bool
}

// Candidate encapsulates the canonical identity, file snapshots, and outcome of a candidate branch produced during a flow.
type Candidate struct {
	ID          string
	AgentID     string
	LeafNodeID  uuid.UUID
	Passed      bool
	Trace       string
	Diff        string
	Files       map[string]string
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
	ActionReviewWave      FlowAction = "review_wave"
	ActionChallenge       FlowAction = "challenge"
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
	Role                 string
	Prompt               string
	ContextDigest        string
	ContextStrategy      string
	ModelOverride        string
	ThinkingOverride     string
	RoutedIntention      string
	RouterMode           string
	RoutingReason        string
	CacheAffinityHit     bool
	TargetFiles          []string
	TargetSubGraph       string
	ParentNodeID         uuid.UUID
	AnticipateResponse   bool
	AllowTools           bool
	IncludeParentContext bool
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

// ResolutionSpec configures how candidate branches are assembled, accepted, or rejected.
type ResolutionSpec struct {
	CandidateIDs      []string
	PackageIDs        []string
	Accept            bool
	AssembleNewBranch bool
	Reason            string
	FinalizeRest      bool
}

// StepResult captures the folded output of a completed step in FlowState.
type StepResult struct {
	StepID            string
	SubFlowID         string
	Action            FlowAction
	Text              string
	NodeID            uuid.UUID
	ToolYielded       bool
	YieldedKind       string
	YieldedData       any
	Candidates        []Candidate
	AgentRecords      []AgentRecord
	JoinNodeID        uuid.UUID
	OptionsID         uuid.UUID
	Approved          bool
	Reason            string
	Strategy          FlowStrategy
	AutoAccept        bool
	PhaseDecision     *PhaseGateDecision
	WaveReview        *WaveReviewDecision
	ChallengeDecision *ChallengeDecision
	Aborted           bool
}

// StepOutcome is returned by a StepExecutor after executing a single FlowDirective.
type StepOutcome struct {
	StepID              string
	SubFlowID           string
	Text                string
	NodeID              uuid.UUID
	ToolYielded         bool
	YieldedKind         string
	YieldedData         any
	Candidates          []Candidate
	AgentRecords        []AgentRecord
	LeafNodeIDs         []uuid.UUID
	JoinNodeID          uuid.UUID
	OptionsID           uuid.UUID
	Strategy            FlowStrategy
	AutoAccept          bool
	ChallengeRetention  string
	ChallengeDone       bool
	ChallengeDecision   *ChallengeDecision
	Approved            *bool
	Reason              string
	TunedPlan           *EpicGraphPlan
	Recovery            *NodeRecoveryDecision
	PhaseDecision       *PhaseGateDecision
	WaveReview          *WaveReviewDecision
	AssembledCandidate  *Candidate
	RetiredCandidateIDs []string
	Synthesized         *Candidate
	FailureTrace        string
	Resolved            bool
	Aborted             bool
}

// FlowState holds the accumulated state passed to Flow.Next on each reducer step.
type FlowState struct {
	Prompt                    string
	RoleOverride              string
	FlowOverride              string
	ContextStrategy           string
	ModelOverride             string
	ThinkingOverride          string
	RoutedIntention           string
	RouterMode                string
	RoutingReason             string
	CacheAffinityHit          bool
	AdditionalContext         string
	ExecutionMode             ExecutionMode
	InitialTasks              []SubAgentTask
	Candidates                []Candidate
	AgentRecords              []AgentRecord
	UserStrategy              FlowStrategy
	AutoAccept                bool
	AutoChallengeBeforeReview bool
	ChallengeRetention        string
	ChallengeDone             bool
	CollaborativeAssembled    bool
	LastJoinNodeID            uuid.UUID
	LastOptionsNodeID         uuid.UUID
	StepHistory               []StepResult
	StepOutputs               map[string]StepResult
	LastStep                  *StepResult
	PlanApproved              *bool
	ApprovalReason            string
	Synthesized               *Candidate
	SynthesisDone             bool
	ResolutionDone            bool
	Aborted                   bool
	CompletedSteps            map[string]bool
	EpicPlan                  *EpicGraphPlan
	PlanNodeID                uuid.UUID
	PlanParseAttempts         int
	WaveIndex                 int
	ActivePackageIDs          []string
	LastCompletedWaveIDs      []string
	PendingWaveReviewIDs      []string
	PendingWaveAcceptIDs      []string
	PendingWaveGate           bool
	PendingWaveSummary        string
	PendingGatePackageID      string
	RecoveryDecision          *NodeRecoveryDecision
	PhaseDecision             *PhaseGateDecision
	LastMilestoneNodeID       uuid.UUID
	FinalSignOffDone          bool
	DeferFinalSignOff         bool
	SpawnAttempts             int
	AutoRetryCount            int
	MaxAutoRetries            int
	LastFailureTrace          string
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
	WaveReview       *WaveReviewSpec
	Challenge        *ChallengeSpec
	SubFlow          Flow
	SubFlowState     *FlowState
	SubGraphPrefix   thinkgraph.GraphPrefix
	Plan             *EpicGraphPlan
	TargetPackageIDs []string
	ExistingFlowID   uuid.UUID
	Error            error
}

// SubAgentTask defines a single isolated work unit for a sub-agent bound to a single ThinkState.
type SubAgentTask struct {
	AgentID       string
	ThinkState    string
	ContextDigest string
	Instruction   string
	TargetFiles   []string
	RetryPrompt   string
	ParentNodeIDs []uuid.UUID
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

// StatefulFlow is optionally implemented by flows with custom domain state transitions
// that run before and after StepExecutor dispatch.
type StatefulFlow interface {
	Flow
	ApplyDirective(state *FlowState, directive FlowDirective)
	ReduceOutcome(state *FlowState, directive FlowDirective, outcome StepOutcome)
}
