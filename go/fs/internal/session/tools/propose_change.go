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
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

const ProposeChange ToolName = "propose_change"

const (
	AgentCount        = "agent_count"
	AgentInstructions = "agent_instructions"
	Approach          = "approach"
	AssignedTags      = "assigned_tags"
	ContextDigest     = "context_digest"
	Instruction       = "instruction"
	Intention         = "intention"
	TargetFiles       = "target_files"
	ActionThinkState  = "think_state"
)

type AgentInstruction struct {
	Approach    string `json:"approach"`
	Instruction string `json:"instruction"`
}

type ProposeChangeRequest struct {
	Intention         string             `json:"intention"`
	AssignedTags      []string           `json:"assigned_tags"`
	ThinkState        string             `json:"think_state,omitempty"`
	AgentCount        int                `json:"agent_count"`
	AgentInstructions []AgentInstruction `json:"agent_instructions"`
	ContextDigest     string             `json:"context_digest"`
	Instruction       string             `json:"instruction"`
	TargetFiles       []string           `json:"target_files"`
}

func normalizeTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, t := range raw {
		norm := strings.ToLower(strings.TrimSpace(t))
		norm = strings.TrimPrefix(norm, "#")
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

type ProposeChangeTool struct {
	validStates []string
}

func NewProposeChangeTool() *ProposeChangeTool {
	return &ProposeChangeTool{}
}

func NewProposeChangeToolWithStates(validStates []string) *ProposeChangeTool {
	return &ProposeChangeTool{validStates: validStates}
}

func (t *ProposeChangeTool) Name() ToolName {
	return ProposeChange
}

func (t *ProposeChangeTool) DefaultDescription() string {
	return "Delegate a task to sub-agents."
}

func (t *ProposeChangeTool) ValidStates() []string {
	return t.validStates
}

func (t *ProposeChangeTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling propose_change arguments: %w", err)
	}

	if ec.Emitter != nil {
		ec.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "log",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Raw propose_change payload: %s", string(argumentBytes)),
		})
	}

	var request ProposeChangeRequest
	if err := json.Unmarshal(argumentBytes, &request); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid propose_change schema: %w", err)
	}

	explicitThinkState := strings.TrimSpace(request.ThinkState)
	if explicitThinkState != "" && len(t.validStates) > 0 && !slices.Contains(t.validStates, explicitThinkState) {
		if ec.Bundle != nil {
			ec.Bundle.Trajectory.WorkingMemory = append(ec.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
				Role:    "user",
				Content: fmt.Sprintf("[System: Think state %q does not exist. Valid states are: %s.]", explicitThinkState, strings.Join(t.validStates, ", ")),
			})
		}
		return ToolResponse{}, nil
	}

	if strings.TrimSpace(request.Instruction) == "" && len(request.AgentInstructions) == 0 {
		if ec.Emitter != nil {
			ec.Emitter.Emit("manager", telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Manager provided an empty instruction. Aborting proposal.",
			})
		}
		return ToolResponse{}, fmt.Errorf("manager provided empty instruction")
	}

	var tasks []flows.SubAgentTask

	if len(request.AgentInstructions) > 0 {
		for i, item := range request.AgentInstructions {
			body := strings.TrimSpace(item.Instruction)
			if body == "" {
				body = strings.TrimSpace(request.Instruction)
			}
			if body == "" {
				return ToolResponse{}, fmt.Errorf("agent_instructions[%d] is missing an instruction", i)
			}

			var finalInst strings.Builder
			if strings.TrimSpace(item.Approach) != "" {
				finalInst.WriteString(fmt.Sprintf("[Approach: %s]\n", strings.TrimSpace(item.Approach)))
			}
			finalInst.WriteString(body)

			tasks = append(tasks, flows.SubAgentTask{
				AgentID:       fmt.Sprintf("agent-%d", i+1),
				ThinkState:    explicitThinkState,
				ContextDigest: request.ContextDigest,
				Instruction:   finalInst.String(),
				TargetFiles:   request.TargetFiles,
			})
		}
	} else {
		count := request.AgentCount
		if count < 1 || count > 5 {
			count = 1
		}
		for i := 0; i < count; i++ {
			tasks = append(tasks, flows.SubAgentTask{
				AgentID:       fmt.Sprintf("agent-%d", i+1),
				ThinkState:    explicitThinkState,
				ContextDigest: request.ContextDigest,
				Instruction:   request.Instruction,
				TargetFiles:   request.TargetFiles,
			})
		}
	}

	intention := strings.TrimSpace(request.Intention)
	leadSummary := intention
	if leadSummary == "" {
		leadSummary = strings.TrimSpace(request.Instruction)
	}
	if leadSummary == "" && len(request.AgentInstructions) > 0 {
		leadSummary = strings.TrimSpace(request.AgentInstructions[0].Instruction)
	}

	content := fmt.Sprintf("Executing %d agent(s): %s", len(tasks), leadSummary)
	if len(content) > 160 {
		content = content[:157] + "..."
	}

	if ec.Emitter != nil {
		ec.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_dispatch",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Dispatching Flow: %s", content),
		})
	}

	payload := flows.FileProposalPayload{
		AgentCount: len(tasks),
		Tasks:      tasks,
	}

	return ToolResponse{
		Signal: &signals.SignalDispatchFlow{
			Intention: intention,
			Tags:      normalizeTags(request.AssignedTags),
			Tasks:     tasks,
		},
		Content: content,
		Payload: payload,
	}, nil
}
