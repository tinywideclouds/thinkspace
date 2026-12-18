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
)

const ScaffoldThinkState ToolName = "scaffold_thinkstate"

type ScaffoldThinkStateRequest struct {
	TargetThinkState string `json:"target_think_state"`
	Reasoning        string `json:"reasoning"`
}

type ScaffoldThinkStateTool struct {
	validStates []string
	specs       map[string]ThinkStateProvisionSpec
}

func NewScaffoldThinkStateTool(validStates []string, specs ...map[string]ThinkStateProvisionSpec) *ScaffoldThinkStateTool {
	var resolvedSpecs map[string]ThinkStateProvisionSpec
	if len(specs) > 0 {
		resolvedSpecs = specs[0]
	}
	return &ScaffoldThinkStateTool{
		validStates: validStates,
		specs:       resolvedSpecs,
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

func (t *ScaffoldThinkStateTool) ProvisionSpec(state string) ThinkStateProvisionSpec {
	if t == nil || t.specs == nil {
		return ThinkStateProvisionSpec{}
	}
	return t.specs[state]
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

	spec := t.ProvisionSpec(request.TargetThinkState)
	approvalReq := ScaffoldApprovalRequest{
		SourceRoot:             spec.SourceRoot,
		TargetThinkState:       request.TargetThinkState,
		Reasoning:              strings.TrimSpace(request.Reasoning),
		Runtime:                spec.Runtime,
		Image:                  spec.Image,
		ScaffoldDirectories:    slices.Clone(spec.ScaffoldDirectories),
		ConfigTargetPath:       spec.ConfigTargetPath,
		ConfigExistsOnDisk:     spec.ConfigExistsOnDisk,
		SupportsLocalSafeMode:  spec.SupportsLocalSafeMode,
		DefaultLocalSafeMode:   spec.DefaultLocalSafeMode,
		VerifyCommands:         slices.Clone(spec.VerifyCommands),
		SkippedInLocalSafeCmds: slices.Clone(spec.SkippedInLocalSafeCmds),
		DefaultConfigYAML:      spec.DefaultConfigYAML,
	}

	decision := ConfirmThinkStateScaffoldWithDecision(executionContext.Gate, approvalReq)
	if decision.Approved {
		sig := signals.SignalTransition{
			TargetThinkState: request.TargetThinkState,
			SelectedRuntime:  decision.SelectedRuntime,
			LocalSafeMode:    decision.LocalSafeMode,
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
