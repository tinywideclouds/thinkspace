package tools

import (
	"context"
	"encoding/json"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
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

// ThinkStateProvisionSpec summarizes the infrastructure footprint of a ThinkState
// so approval gates can warn users before scaffolding directories or starting containers.
type ThinkStateProvisionSpec struct {
	SourceRoot             string
	Runtime                string
	Image                  string
	ScaffoldDirectories    []string
	ConfigTargetPath       string
	ConfigExistsOnDisk     bool
	SupportsLocalSafeMode  bool
	DefaultLocalSafeMode   bool
	VerifyCommands         []string
	SkippedInLocalSafeCmds []string
	DefaultConfigYAML      string
}

// ScaffoldApprovalRequest carries the target ThinkState, rationale, and concrete side effects
// for human-in-the-loop provisioning confirmation.
type ScaffoldApprovalRequest struct {
	SourceRoot             string
	TargetThinkState       string
	Reasoning              string
	Runtime                string
	Image                  string
	ScaffoldDirectories    []string
	ConfigTargetPath       string
	ConfigExistsOnDisk     bool
	SupportsLocalSafeMode  bool
	DefaultLocalSafeMode   bool
	VerifyCommands         []string
	SkippedInLocalSafeCmds []string
	DefaultConfigYAML      string
}

// ScaffoldApprovalDecision captures the user's choice from either the quick scaffold card
// or the full scaffolding view.
type ScaffoldApprovalDecision struct {
	Approved         bool
	SelectedRuntime  thinkstate.Runtime
	LocalSafeMode    bool
	CustomConfigYAML string
}

// TransitionGate is the base yes/no approval contract implemented by UI/CLI gatekeepers.
type TransitionGate interface {
	ConfirmTransition(targetThinkState string, reasoning string) bool
}

// ProvisioningGate is optionally implemented by transports (ChatBroker, ConnectionManager, PolicyGatekeeper)
// to present rich runtime/container/directory details and collect a full ScaffoldApprovalDecision.
type ProvisioningGate interface {
	ConfirmScaffold(req ScaffoldApprovalRequest) bool
}

// DetailedProvisioningGate extends ProvisioningGate when a gatekeeper returns runtime,
// safe-local, and custom YAML choices alongside approval.
type DetailedProvisioningGate interface {
	ConfirmScaffoldWithDecision(req ScaffoldApprovalRequest) ScaffoldApprovalDecision
}

// ConfirmThinkStateScaffoldWithDecision routes req through DetailedProvisioningGate or ProvisioningGate
// when supported, falling back to TransitionGate.ConfirmTransition.
func ConfirmThinkStateScaffoldWithDecision(gate TransitionGate, req ScaffoldApprovalRequest) ScaffoldApprovalDecision {
	if gate == nil {
		return ScaffoldApprovalDecision{Approved: false}
	}
	if dpg, ok := gate.(DetailedProvisioningGate); ok {
		return dpg.ConfirmScaffoldWithDecision(req)
	}
	if pg, ok := gate.(ProvisioningGate); ok {
		return ScaffoldApprovalDecision{
			Approved:        pg.ConfirmScaffold(req),
			SelectedRuntime: thinkstate.NormalizeRuntime(thinkstate.Runtime(req.Runtime)),
			LocalSafeMode:   req.DefaultLocalSafeMode,
		}
	}
	return ScaffoldApprovalDecision{
		Approved:        gate.ConfirmTransition(req.TargetThinkState, req.Reasoning),
		SelectedRuntime: thinkstate.NormalizeRuntime(thinkstate.Runtime(req.Runtime)),
		LocalSafeMode:   req.DefaultLocalSafeMode,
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
