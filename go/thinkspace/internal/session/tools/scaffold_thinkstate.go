package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

const ScaffoldThinkState ToolName = "scaffold_thinkstate"

type ScaffoldThinkStateRequest struct {
	TargetThinkState string `json:"target_think_state"`
	Reasoning        string `json:"reasoning"`
}

type ScaffoldThinkStateTool struct {
	validStates  []string
	specProvider ScaffoldSpecProvider
}

func NewScaffoldThinkStateTool(validStates []string, providers ...ScaffoldSpecProvider) *ScaffoldThinkStateTool {
	var provider ScaffoldSpecProvider
	if len(providers) > 0 {
		provider = providers[0]
	}
	return &ScaffoldThinkStateTool{
		validStates:  validStates,
		specProvider: provider,
	}
}

func (t *ScaffoldThinkStateTool) Name() ToolName {
	return ScaffoldThinkState
}

func (t *ScaffoldThinkStateTool) DefaultDescription() string {
	return "Scaffold and initialize a specialized ThinkState toolchain/runtime (e.g. creating go.mod or starting its container) ONLY when the user explicitly asks to build software in that environment."
}

func (t *ScaffoldThinkStateTool) ValidStates() []string {
	return t.validStates
}

func (t *ScaffoldThinkStateTool) ResolveSpec(ctx context.Context, state string) thinkspace.ScaffoldSpec {
	if t != nil && t.specProvider != nil {
		spec := t.specProvider(ctx, state)
		if spec.ThinkState == "" {
			spec.ThinkState = state
		}
		return spec
	}
	return thinkspace.ScaffoldSpec{ThinkState: state}
}

func (t *ScaffoldThinkStateTool) Execute(ctx context.Context, executionContext ExecutionContext) (ToolResponse, error) {
	var request ScaffoldThinkStateRequest
	argumentBytes, err := json.Marshal(executionContext.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling scaffold_thinkstate arguments: %w", err)
	}
	if err := json.Unmarshal(argumentBytes, &request); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid scaffold_thinkstate arguments schema: %w", err)
	}

	channel := telemetryChannelForAddress(executionContext.Address)
	request.TargetThinkState = strings.TrimSpace(request.TargetThinkState)
	if request.TargetThinkState == "" {
		return ToolResponse{}, fmt.Errorf("target_think_state cannot be empty")
	}

	if len(t.validStates) > 0 && !slices.Contains(t.validStates, request.TargetThinkState) {
		if executionContext.Emitter != nil {
			executionContext.Emitter.Emit(channel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   fmt.Sprintf("Invalid scaffold target '%s' intercepted.", request.TargetThinkState),
			})
		}
		if executionContext.Bundle != nil {
			executionContext.Bundle.Trajectory.WorkingMemory = append(executionContext.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
				Role:    "user",
				Content: fmt.Sprintf("[System: Think state '%s' does not exist. Valid states are: %s.]", request.TargetThinkState, strings.Join(t.validStates, ", ")),
			})
		}
		return ToolResponse{}, nil
	}

	approvalReq := ScaffoldApprovalRequest{
		Reasoning: strings.TrimSpace(request.Reasoning),
		Spec:      t.ResolveSpec(ctx, request.TargetThinkState),
	}

	decision := ConfirmThinkStateScaffoldWithDecision(executionContext.Gate, approvalReq)
	if decision.Approved {
		sig := signals.SignalTransition{
			TargetThinkState: request.TargetThinkState,
			SelectedRuntime:  decision.SelectedRuntime,
			LocalVerify:      decision.LocalVerify,
			CustomConfigYAML: decision.CustomConfigYAML,
		}
		return ToolResponse{
			Signal:  &sig,
			Content: "",
			Payload: nil,
		}, nil
	}

	if executionContext.Emitter != nil {
		executionContext.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "system_intercept",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Scaffolding '%s' denied.", request.TargetThinkState),
		})
	}

	if executionContext.Bundle != nil {
		executionContext.Bundle.Trajectory.WorkingMemory = append(executionContext.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
			Role:    "user",
			Content: fmt.Sprintf("[System: Scaffolding think state '%s' was denied by user. Continue in the current state without provisioning '%s'.]", request.TargetThinkState, request.TargetThinkState),
		})
	}

	return ToolResponse{}, nil
}