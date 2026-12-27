package signals

import (
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// GraphStreamer is the minimal UI capability needed to push graph node updates.
type GraphStreamer interface {
	StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node)
}

// EngineSignal represents a strictly typed intent yielded by a tool or engine back to the supervisor.
type EngineSignal interface {
	IsTerminal() bool
}

// SignalTerminal indicates the session turn is completely finished.
type SignalTerminal struct{}

func (s *SignalTerminal) IsTerminal() bool { return true }

// SignalExecuteChat is an internal routing signal to execute generation against the active anchored Catalyst.
type SignalExecuteChat struct{}

func (s *SignalExecuteChat) IsTerminal() bool { return false }

// SignalEscalate indicates the conversational "chat" role is handing the turn over to the
// Lead Architect ("manager" role) after the user explicitly requested a plan or implementation.
type SignalEscalate struct {
	Objective       string
	ContextBrief    string
	RecommendedFlow flows.EscalationFlow
	Tags            []string
}

func (s *SignalEscalate) IsTerminal() bool                                { return false }
func (s *SignalEscalate) EscalationContextBrief() string                  { return s.ContextBrief }
func (s *SignalEscalate) EscalationRecommendedFlow() flows.EscalationFlow { return s.RecommendedFlow }

// SignalDispatchFlow indicates the Manager wants to delegate tasks to a sub-flow.
type SignalDispatchFlow struct {
	FlowName      string
	Intention     string
	Goal          string
	Invariants    string
	ExecutionMode flows.ExecutionMode
	Tags          []string
	Tasks         []flows.SubAgentTask
}

func (s *SignalDispatchFlow) IsTerminal() bool                         { return false }
func (s *SignalDispatchFlow) SubAgentTasks() []flows.SubAgentTask      { return s.Tasks }
func (s *SignalDispatchFlow) TargetFlowName() string                   { return s.FlowName }
func (s *SignalDispatchFlow) TargetExecutionMode() flows.ExecutionMode { return s.ExecutionMode }

// SignalTransition indicates the workspace must initialize/transition into TargetThinkState,
// carrying the user's selected SourceRoot runtime, per-ThinkState LocalVerifyLevel, optional
// custom YAML edits, and an optional PendingDispatch flow to run immediately after provisioning.
type SignalTransition struct {
	TargetThinkState string
	SelectedRuntime  thinkstate.Runtime
	LocalVerify      thinkstate.LocalVerifyLevel
	CustomConfigYAML string
	PendingDispatch  *SignalDispatchFlow
}

func (s *SignalTransition) IsTerminal() bool { return false }

// SignalAdjudicateWave carries the structured verdict produced by the wave_reviewer role
// after inspecting a mechanically merged and verified Kahn wave.
type SignalAdjudicateWave struct {
	Decision flows.WaveReviewDecision
}

func (s *SignalAdjudicateWave) IsTerminal() bool { return true }

// SignalAdjudicateChallenge carries the arbitrator's verdict classifying a failing adversarial
// black-box test run as either a genuine defect ("real_bug") or "spec_ambiguity".
type SignalAdjudicateChallenge struct {
	Decision flows.ChallengeDecision
}

func (s *SignalAdjudicateChallenge) IsTerminal() bool { return true }