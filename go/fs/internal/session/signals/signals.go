package signals

import (
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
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

// SignalDispatchFlow indicates the Manager wants to delegate tasks to a sub-flow.
type SignalDispatchFlow struct {
	FlowName   string // Optional target flow name (e.g. "epic", "fanout"); empty uses ThinkState default_flow
	Intention  string
	Goal       string
	Invariants string
	Tags       []string
	Tasks      []flows.SubAgentTask
}

func (s *SignalDispatchFlow) IsTerminal() bool                    { return false }
func (s *SignalDispatchFlow) SubAgentTasks() []flows.SubAgentTask { return s.Tasks }
func (s *SignalDispatchFlow) TargetFlowName() string              { return s.FlowName }

// SignalTransition indicates the LLM wants to reboot the workspace into a new ThinkState.
type SignalTransition struct {
	TargetThinkState string
}

func (s *SignalTransition) IsTerminal() bool { return false }
