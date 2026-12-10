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
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

const InspectWorkspace ToolName = "inspect_workspace"

const (
	InspectQuestion   = "question"
	InspectPaths      = "paths"
	InspectThinkState = "think_state"
)

type InspectWorkspaceRequest struct {
	Question   string   `json:"question"`
	Paths      []string `json:"paths,omitempty"`
	ThinkState string   `json:"think_state,omitempty"`
}

// WorkspaceInspector executes a read-only scout inquiry over workspace files in a chosen
// ThinkState domain and returns a concise, grounded technical answer without mutating files
// or polluting the main conversation timeline with raw source dumps.
type WorkspaceInspector interface {
	InspectWorkspace(
		ctx context.Context,
		address *thinkgraph.ChatAddress,
		thinkState string,
		question string,
		paths []string,
		emitter telemetry.Emitter,
	) (string, error)
}

type InspectWorkspaceTool struct {
	inspector   WorkspaceInspector
	validStates []string
}

func NewInspectWorkspaceTool(inspector WorkspaceInspector, validStates []string) *InspectWorkspaceTool {
	return &InspectWorkspaceTool{
		inspector:   inspector,
		validStates: validStates,
	}
}

func (t *InspectWorkspaceTool) Name() ToolName {
	return InspectWorkspace
}

func (t *InspectWorkspaceTool) DefaultDescription() string {
	return "Run a fast, read-only scout inspection over workspace files or directories to answer specific questions about current implementation details without guessing."
}

func (t *InspectWorkspaceTool) ValidStates() []string {
	return t.validStates
}

func (t *InspectWorkspaceTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling inspect_workspace arguments: %w", err)
	}

	var req InspectWorkspaceRequest
	if err := json.Unmarshal(argumentBytes, &req); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid inspect_workspace schema: %w", err)
	}

	question := strings.TrimSpace(req.Question)
	if question == "" {
		return ToolResponse{}, fmt.Errorf("inspect_workspace question cannot be empty")
	}

	targetState := strings.TrimSpace(req.ThinkState)
	if targetState != "" && len(t.validStates) > 0 && !slices.Contains(t.validStates, targetState) {
		if ec.Bundle != nil {
			ec.Bundle.Trajectory.WorkingMemory = append(ec.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
				Role:    "user",
				Content: fmt.Sprintf("[System Tool Response: inspect_workspace]\nUnknown think_state %q. Valid think states are: %s.", targetState, strings.Join(t.validStates, ", ")),
			})
		}
		return ToolResponse{}, nil
	}

	var cleanPaths []string
	seen := make(map[string]bool, len(req.Paths))
	for _, raw := range req.Paths {
		p := strings.TrimSpace(raw)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		cleanPaths = append(cleanPaths, p)
	}

	if ec.Emitter != nil {
		scopeLabel := "workspace"
		if len(cleanPaths) > 0 {
			scopeLabel = strings.Join(cleanPaths, ", ")
		}
		ec.Emitter.Emit(telemetryChannelForAddress(ec.Address), telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "tool_status",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Inspecting %s...", scopeLabel),
		})
	}

	var responseBuilder strings.Builder
	headerTarget := targetState
	if headerTarget == "" {
		headerTarget = "active"
	}
	fmt.Fprintf(&responseBuilder, "[System Tool Response: inspect_workspace(think_state=%s)]\n", headerTarget)

	if t.inspector == nil {
		responseBuilder.WriteString("Error: Workspace inspector is not initialized.\n")
	} else {
		answer, inspErr := t.inspector.InspectWorkspace(ctx, ec.Address, targetState, question, cleanPaths, ec.Emitter)
		if inspErr != nil {
			fmt.Fprintf(&responseBuilder, "Inspection error: %v\n", inspErr)
		} else {
			responseBuilder.WriteString(strings.TrimSpace(answer))
			responseBuilder.WriteString("\n")
		}
	}

	if ec.Bundle != nil {
		ec.Bundle.Trajectory.WorkingMemory = append(ec.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
			Role:    "user",
			Content: responseBuilder.String(),
		})
	}

	return ToolResponse{}, nil
}
