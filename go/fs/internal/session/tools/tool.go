package tools

import (
	"context"
	"encoding/json"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

const (
	TargetThinkState = "target_think_state"
	Reasoning        = "reasoning"
)

type ToolName string

func (n ToolName) String() string {
	return string(n)
}

type UI interface {
	OnTextChunk(chunk workspace.NodeChunk)
	ConfirmTransition(targetThinkState string, reasoning string) bool
}

type Workspace interface {
	Graph() thinkgraph.GraphRepository
	WorkspaceRoot() string
}

type ExecutionContext struct {
	Address      *thinkgraph.ChatAddress
	Bundle       *cognition.ThinkBundle
	UI           UI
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
