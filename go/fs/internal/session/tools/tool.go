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

func truncateSummaryRunes(s string, maxRunes int) string {
	if maxRunes <= 3 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-3]) + "..."
}

func telemetryChannelForAddress(address *thinkgraph.ChatAddress) string {
	if address != nil && thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		return "aside"
	}
	return "manager"
}

// ThinkStateProvisionSpec summarizes the infrastructure footprint of a ThinkState
// so approval gates can warn users before scaffolding directories or starting containers.
type ThinkStateProvisionSpec struct {
	Runtime             string
	Image               string
	ScaffoldDirectories []string
}

// ScaffoldApprovalRequest carries the target ThinkState, rationale, and concrete side effects
// for human-in-the-loop provisioning confirmation.
type ScaffoldApprovalRequest struct {
	TargetThinkState    string
	Reasoning           string
	Runtime             string
	Image               string
	ScaffoldDirectories []string
}

// TransitionGate is the base yes/no approval contract implemented by UI/CLI gatekeepers.
type TransitionGate interface {
	ConfirmTransition(targetThinkState string, reasoning string) bool
}

// ProvisioningGate is optionally implemented by transports (ChatBroker, ConnectionManager, PolicyGatekeeper)
// to present rich runtime/container/directory details in the approval modal.
type ProvisioningGate interface {
	ConfirmScaffold(req ScaffoldApprovalRequest) bool
}

// ConfirmThinkStateScaffold routes req through ProvisioningGate when supported,
// falling back to TransitionGate.ConfirmTransition.
func ConfirmThinkStateScaffold(gate TransitionGate, req ScaffoldApprovalRequest) bool {
	if gate == nil {
		return false
	}
	if pg, ok := gate.(ProvisioningGate); ok {
		return pg.ConfirmScaffold(req)
	}
	return gate.ConfirmTransition(req.TargetThinkState, req.Reasoning)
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
