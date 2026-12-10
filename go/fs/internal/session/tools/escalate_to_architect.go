package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

const EscalateToArchitect ToolName = "escalate_to_architect"

const (
	EscalateObjective       = "objective"
	EscalateContextBrief    = "context_brief"
	EscalateRecommendedFlow = "recommended_flow"
)

type EscalateToArchitectRequest struct {
	Objective       string   `json:"objective"`
	AssignedTags    []string `json:"assigned_tags"`
	ContextBrief    string   `json:"context_brief"`
	RecommendedFlow string   `json:"recommended_flow,omitempty"`
}

// EscalateToArchitectTool allows the fast "chat" role to hand control to the Lead Architect
// ("manager" role) strictly when the user asks to formulate a plan, review architecture, or implement changes.
type EscalateToArchitectTool struct{}

func NewEscalateToArchitectTool() *EscalateToArchitectTool {
	return &EscalateToArchitectTool{}
}

func (t *EscalateToArchitectTool) Name() ToolName {
	return EscalateToArchitect
}

func (t *EscalateToArchitectTool) DefaultDescription() string {
	return "Hand off to the Lead Architect ONLY when the user explicitly asks to draft a plan, perform a structured codebase review, or begin implementation."
}

func (t *EscalateToArchitectTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling escalate_to_architect arguments: %w", err)
	}

	var req EscalateToArchitectRequest
	if err := json.Unmarshal(argumentBytes, &req); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid escalate_to_architect schema: %w", err)
	}

	channel := telemetryChannelForAddress(ec.Address)
	objective := strings.TrimSpace(req.Objective)
	if objective == "" {
		if ec.Emitter != nil {
			ec.Emitter.Emit(channel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Chat role provided an empty objective for escalate_to_architect. Aborting.",
			})
		}
		return ToolResponse{}, fmt.Errorf("escalate_to_architect requires a non-empty objective")
	}

	recFlow := flows.ParseEscalationFlow(req.RecommendedFlow)
	if recFlow == flows.EscalationFlowUnspecified {
		recFlow = flows.EscalationFlowAuto
	}
	brief := strings.TrimSpace(req.ContextBrief)

	if ec.Emitter != nil {
		ec.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "role_escalation",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Escalating to Lead Architect: %s", objective),
			Payload: flows.EscalationTelemetry{
				Objective:       objective,
				ContextBrief:    brief,
				RecommendedFlow: recFlow,
			},
		})
	}

	return ToolResponse{
		Signal: &signals.SignalEscalate{
			Objective:       objective,
			ContextBrief:    brief,
			RecommendedFlow: recFlow,
			Tags:            normalizeTags(req.AssignedTags),
		},
		Content: "", // Silent handoff on main timeline so the Architect responds directly
	}, nil
}
