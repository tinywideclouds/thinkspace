package tools

import (
	"context"
	"encoding/json"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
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

// ScaffoldSpecProvider resolves the live unified ThinkSpace ScaffoldSpec on demand
// when scaffold_thinkstate is actually invoked by the Architect.
type ScaffoldSpecProvider func(ctx context.Context, targetThinkState string) thinkspace.ScaffoldSpec

// ScaffoldApprovalRequest pairs the Architect's reasoning with the unified ThinkSpace ScaffoldSpec
// for human-in-the-loop provisioning confirmation.
type ScaffoldApprovalRequest struct {
	Reasoning string
	Spec      thinkspace.ScaffoldSpec
}

// ScaffoldApprovalDecision captures the user's choice from the scaffold gate.
type ScaffoldApprovalDecision struct {
	Approved         bool
	SelectedRuntime  thinkstate.Runtime
	LocalVerify      thinkstate.LocalVerifyLevel
	CustomConfigYAML string
}

// TransitionGate is the base yes/no approval contract implemented by UI/CLI gatekeepers.
type TransitionGate interface {
	ConfirmTransition(targetThinkState string, reasoning string) bool
}

// ProvisioningGate is optionally implemented by transports (ChatBroker, ConnectionManager, PolicyGatekeeper)
// to present rich runtime/requirement details and collect an approval boolean.
type ProvisioningGate interface {
	ConfirmScaffold(req ScaffoldApprovalRequest) bool
}

// DetailedProvisioningGate extends ProvisioningGate when a gatekeeper returns runtime,
// local verification level, and custom YAML choices alongside approval.
type DetailedProvisioningGate interface {
	ConfirmScaffoldWithDecision(req ScaffoldApprovalRequest) ScaffoldApprovalDecision
}

// ConfirmThinkStateScaffoldWithDecision routes req through DetailedProvisioningGate or ProvisioningGate
// when supported, falling back to TransitionGate.ConfirmTransition with recommended defaults.
func ConfirmThinkStateScaffoldWithDecision(gate TransitionGate, req ScaffoldApprovalRequest) ScaffoldApprovalDecision {
	if gate == nil {
		return ScaffoldApprovalDecision{Approved: false}
	}
	if dpg, ok := gate.(DetailedProvisioningGate); ok {
		dec := dpg.ConfirmScaffoldWithDecision(req)
		if dec.Approved {
			if dec.SelectedRuntime == thinkstate.RuntimeUnspecified {
				dec.SelectedRuntime = req.Spec.RecommendedRuntime
			}
			if dec.LocalVerify == thinkstate.VerifyLevelUnspecified {
				dec.LocalVerify = req.Spec.RecommendedLocalVerify
			}
		}
		return dec
	}
	if pg, ok := gate.(ProvisioningGate); ok {
		return ScaffoldApprovalDecision{
			Approved:        pg.ConfirmScaffold(req),
			SelectedRuntime: req.Spec.RecommendedRuntime,
			LocalVerify:     req.Spec.RecommendedLocalVerify,
		}
	}
	return ScaffoldApprovalDecision{
		Approved:        gate.ConfirmTransition(req.Spec.ThinkState, req.Reasoning),
		SelectedRuntime: req.Spec.RecommendedRuntime,
		LocalVerify:     req.Spec.RecommendedLocalVerify,
	}
}

// ConfirmThinkStateScaffold preserves the boolean helper while delegating to ConfirmThinkStateScaffoldWithDecision.
func ConfirmThinkStateScaffold(gate TransitionGate, req ScaffoldApprovalRequest) bool {
	return ConfirmThinkStateScaffoldWithDecision(gate, req).Approved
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