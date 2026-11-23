package tools

import (
	"context"
	"encoding/json"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const (
	TargetThinkState = "target_think_state"
	Reasoning        = "reasoning"
)

type ToolName string

func (n ToolName) String() string {
	return string(n)
}

// TransitionGate approves or rejects a ThinkState transition requested by a tool.
type TransitionGate interface {
	ConfirmTransition(targetThinkState string, reasoning string) bool
}

type Workspace interface {
	Graph() thinkgraph.GraphRepository
	WorkspaceRoot() string
}

type ExecutionContext struct {
	Address      *thinkgraph.ChatAddress
	Bundle       *cognition.ThinkBundle
	Gate         TransitionGate
	Emitter      telemetry.Emitter
	RawArguments map[string]any
}

// EventPayload serializes a domain struct into JSON for storage in a thinkgraph.Event's Data field.
type EventPayload interface {
	GraphData() (json.RawMessage, error)
}

// ToolResponse explicitly separates the semantic graph payload
// from the engine routing signal.
type ToolResponse struct {
	Signal  signals.EngineSignal
	Content string
	Payload EventPayload
}

type Tool interface {
	Name() ToolName
	DefaultDescription() string
	Execute(ctx context.Context, executionContext ExecutionContext) (ToolResponse, error)
}
