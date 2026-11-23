package flows

import "uuid"

// FlowStrategy defines how candidate branches are processed after worker execution.
type FlowStrategy string

const (
	StrategySkip   FlowStrategy = "skip"
	StrategyManual FlowStrategy = "manual"
	StrategyReview FlowStrategy = "review"
	StrategyRefine FlowStrategy = "refine"
)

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
)

// CognitionSpec configures a single LLM execution step within a flow.
type CognitionSpec struct {
	Role                 string   // Role name in ThinkState RolesConfig (e.g., "manager", "worker", "planner", "critic")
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
	Kind         GateKind
	Prompt       string
	CandidateRef string
	ParentNodeID uuid.UUID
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
	StepID       string
	Action       FlowAction
	Text         string
	NodeID       uuid.UUID
	ToolYielded  bool
	YieldedKind  string
	YieldedData  any
	Candidates   []Candidate
	AgentRecords []AgentRecord
	JoinNodeID   uuid.UUID
	OptionsID    uuid.UUID
	Approved     bool
	Reason       string
	Strategy     FlowStrategy
	AutoAccept   bool
	Aborted      bool
}

// StepOutcome is returned by a StepExecutor after executing a single FlowDirective.
type StepOutcome struct {
	StepID       string
	Text         string
	NodeID       uuid.UUID
	ToolYielded  bool
	YieldedKind  string
	YieldedData  any
	Candidates   []Candidate
	AgentRecords []AgentRecord
	LeafNodeIDs  []uuid.UUID
	JoinNodeID   uuid.UUID
	OptionsID    uuid.UUID
	Strategy     FlowStrategy
	AutoAccept   bool
	Approved     *bool
	Reason       string
	Synthesized  *Candidate
	Resolved     bool
	Aborted      bool
}

// FlowState holds the accumulated state passed to Flow.Next on each reducer step.
type FlowState struct {
	Prompt            string
	InitialTasks      []SubAgentTask
	Candidates        []Candidate
	AgentRecords      []AgentRecord
	UserStrategy      FlowStrategy
	AutoAccept        bool
	LastJoinNodeID    uuid.UUID
	LastOptionsNodeID uuid.UUID
	StepHistory       []StepResult
	StepOutputs       map[string]StepResult
	LastStep          *StepResult
	PlanApproved      *bool
	ApprovalReason    string
	Synthesized       *Candidate
	SynthesisDone     bool
	ResolutionDone    bool
	Aborted           bool
	CompletedSteps    map[string]bool
}

// FlowDirective is the command a Flow returns to direct FlowRunner.
type FlowDirective struct {
	StepID       string
	Action       FlowAction
	Summary      string
	Tasks        []SubAgentTask
	AutoAccept   bool
	Cognition    *CognitionSpec
	Gate         *GateSpec
	Resolution   *ResolutionSpec
	SubFlow      Flow
	SubFlowState *FlowState
	Error        error
}

// SubAgentTask defines a single isolated work unit for a sub-agent.
type SubAgentTask struct {
	AgentID       string
	ContextDigest string
	Instruction   string
	TargetFiles   []string
	RetryPrompt   string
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
