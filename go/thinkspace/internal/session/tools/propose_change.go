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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const ProposeChange ToolName = "propose_change"

const (
	AgentCount        = "agent_count"
	AgentInstructions = "agent_instructions"
	Approach          = "approach"
	AssignedTags      = "assigned_tags"
	ContextDigest     = "context_digest"
	ExecutionModeArg  = "execution_mode"
	Instruction       = "instruction"
	Intention         = "intention"
	TargetFiles       = "target_files"
	ActionThinkState  = "think_state"
)

// ToolchainScaffoldChecker reports whether targetThinkState declares a software toolchain
// that is not yet initialized on the active SourceRoot (requiring user scaffold confirmation).
type ToolchainScaffoldChecker func(targetThinkState string) bool

type AgentInstruction struct {
	Approach    string   `json:"approach"`
	Instruction string   `json:"instruction"`
	TargetFiles []string `json:"target_files,omitempty"`
}

type ProposeChangeRequest struct {
	Intention         string             `json:"intention"`
	AssignedTags      []string           `json:"assigned_tags"`
	ThinkState        string             `json:"think_state,omitempty"`
	ExecutionMode     string             `json:"execution_mode,omitempty"`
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

func normalizeCleanPaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, p := range raw {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || trimmed == "." {
			continue
		}
		clean, err := workbench.SanitizeRelativePath(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid target file path %q: %w", p, err)
		}
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out, nil
}

func tasksHaveDisjointTargetFiles(tasks []flows.SubAgentTask) bool {
	if len(tasks) <= 1 {
		return true
	}
	claimed := make(map[string]bool)
	for _, t := range tasks {
		if len(t.TargetFiles) == 0 {
			return false
		}
		for _, f := range t.TargetFiles {
			if claimed[f] {
				return false
			}
			claimed[f] = true
		}
	}
	return true
}

type ProposeChangeTool struct {
	validStates       []string
	activeThinkState  string
	maxAgents         int
	needsScaffold     ToolchainScaffoldChecker
	scaffoldSpecs     ScaffoldSpecProvider
}

func NewProposeChangeTool() *ProposeChangeTool {
	return &ProposeChangeTool{}
}

func NewProposeChangeToolWithStates(validStates []string) *ProposeChangeTool {
	return &ProposeChangeTool{validStates: validStates}
}

// WithMaxAgents caps how many sub-agents propose_change may spawn.
func (t *ProposeChangeTool) WithMaxAgents(maxAgents int) *ProposeChangeTool {
	if t != nil && maxAgents > 0 {
		t.maxAgents = maxAgents
	}
	return t
}

// WithToolchainGate installs a deterministic pre-flight check so any propose_change targeting
// an uninitialized toolchain ThinkState (such as typescript or golang) triggers the human
// scaffold approval gate first and resumes the prepared dispatch seamlessly once approved.
func (t *ProposeChangeTool) WithToolchainGate(
	activeThinkState string,
	needsScaffold ToolchainScaffoldChecker,
	specProvider ScaffoldSpecProvider,
) *ProposeChangeTool {
	if t != nil {
		t.activeThinkState = strings.TrimSpace(activeThinkState)
		t.needsScaffold = needsScaffold
		t.scaffoldSpecs = specProvider
	}
	return t
}

func (t *ProposeChangeTool) MaxAgents() int {
	if t == nil {
		return 0
	}
	return t.maxAgents
}

func (t *ProposeChangeTool) Name() ToolName {
	return ProposeChange
}

func (t *ProposeChangeTool) DefaultDescription() string {
	return "Delegate a task to sub-agents using direct (1 agent), collaborative (disjoint parallel files with mechanical merge), or competitive (competing approaches with strategy/synthesis) execution."
}

func (t *ProposeChangeTool) ValidStates() []string {
	return t.validStates
}

func (t *ProposeChangeTool) resolveScaffoldSpec(ctx context.Context, targetState string) thinkspace.ScaffoldSpec {
	if t != nil && t.scaffoldSpecs != nil {
		spec := t.scaffoldSpecs(ctx, targetState)
		if spec.ThinkState == "" {
			spec.ThinkState = targetState
		}
		return spec
	}
	return thinkspace.ScaffoldSpec{ThinkState: targetState}
}

func (t *ProposeChangeTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling propose_change arguments: %w", err)
	}

	channel := telemetryChannelForAddress(ec.Address)
	if ec.Emitter != nil {
		ec.Emitter.Emit(channel, telemetry.Event{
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
			ec.Emitter.Emit(channel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Manager provided an empty instruction. Aborting proposal.",
			})
		}
		return ToolResponse{}, fmt.Errorf("manager provided empty instruction")
	}

	sharedTargets, pathErr := normalizeCleanPaths(request.TargetFiles)
	if pathErr != nil {
		return ToolResponse{}, pathErr
	}
	requestedMode := flows.NormalizeExecutionMode(request.ExecutionMode)

	var tasks []flows.SubAgentTask

	if t.maxAgents == 1 {
		var combined strings.Builder
		if base := strings.TrimSpace(request.Instruction); base != "" {
			combined.WriteString(base)
		}
		for _, item := range request.AgentInstructions {
			body := strings.TrimSpace(item.Instruction)
			if body == "" {
				continue
			}
			if combined.Len() > 0 {
				combined.WriteString("\n\n")
			}
			if app := strings.TrimSpace(item.Approach); app != "" && len(request.AgentInstructions) > 1 {
				fmt.Fprintf(&combined, "### %s\n", app)
			}
			combined.WriteString(body)
		}
		tasks = []flows.SubAgentTask{{
			AgentID:       "agent-1",
			ThinkState:    explicitThinkState,
			ContextDigest: request.ContextDigest,
			Instruction:   strings.TrimSpace(combined.String()),
			TargetFiles:   sharedTargets,
		}}
	} else if len(request.AgentInstructions) > 0 {
		limit := len(request.AgentInstructions)
		if t.maxAgents > 0 && limit > t.maxAgents {
			limit = t.maxAgents
		}
		for i := 0; i < limit; i++ {
			item := request.AgentInstructions[i]
			body := strings.TrimSpace(item.Instruction)
			if body == "" {
				body = strings.TrimSpace(request.Instruction)
			}
			if body == "" {
				return ToolResponse{}, fmt.Errorf("agent_instructions[%d] is missing an instruction", i)
			}

			taskTargets, tErr := normalizeCleanPaths(item.TargetFiles)
			if tErr != nil {
				return ToolResponse{}, tErr
			}
			if len(taskTargets) == 0 {
				taskTargets = slices.Clone(sharedTargets)
			}

			var finalInst strings.Builder
			if strings.TrimSpace(item.Approach) != "" && limit > 1 {
				finalInst.WriteString(fmt.Sprintf("[Approach: %s]\n", strings.TrimSpace(item.Approach)))
			}
			finalInst.WriteString(body)

			tasks = append(tasks, flows.SubAgentTask{
				AgentID:       fmt.Sprintf("agent-%d", i+1),
				ThinkState:    explicitThinkState,
				ContextDigest: request.ContextDigest,
				Instruction:   finalInst.String(),
				TargetFiles:   taskTargets,
			})
		}
	} else {
		count := request.AgentCount
		if count < 1 || count > 5 {
			count = 1
		}
		if t.maxAgents > 0 && count > t.maxAgents {
			count = t.maxAgents
		}
		for i := 0; i < count; i++ {
			tasks = append(tasks, flows.SubAgentTask{
				AgentID:       fmt.Sprintf("agent-%d", i+1),
				ThinkState:    explicitThinkState,
				ContextDigest: request.ContextDigest,
				Instruction:   request.Instruction,
				TargetFiles:   slices.Clone(sharedTargets),
			})
		}
	}

	effectiveMode := requestedMode
	if len(tasks) == 1 {
		effectiveMode = flows.ExecutionModeDirect
	} else if effectiveMode == flows.ExecutionModeDefault {
		if tasksHaveDisjointTargetFiles(tasks) {
			effectiveMode = flows.ExecutionModeCollaborative
		} else {
			effectiveMode = flows.ExecutionModeCompetitive
		}
	} else if effectiveMode == flows.ExecutionModeCollaborative && !tasksHaveDisjointTargetFiles(tasks) {
		effectiveMode = flows.ExecutionModeCompetitive
	}

	intention := strings.TrimSpace(request.Intention)
	leadSummary := intention
	if leadSummary == "" {
		leadSummary = strings.TrimSpace(request.Instruction)
	}
	if leadSummary == "" && len(request.AgentInstructions) > 0 {
		leadSummary = strings.TrimSpace(request.AgentInstructions[0].Instruction)
	}

	var content string
	switch effectiveMode {
	case flows.ExecutionModeDirect:
		content = fmt.Sprintf("Delegating task: %s", leadSummary)
	case flows.ExecutionModeCollaborative:
		content = fmt.Sprintf("Collaborating across %d file tasks: %s", len(tasks), leadSummary)
	default:
		content = fmt.Sprintf("Exploring %d competing approaches: %s", len(tasks), leadSummary)
	}
	content = truncateSummaryRunes(content, 160)

	dispatchSig := &signals.SignalDispatchFlow{
		Intention:     intention,
		ExecutionMode: effectiveMode,
		Tags:          normalizeTags(request.AssignedTags),
		Tasks:         tasks,
	}

	// Deterministic Toolchain Provisioning Gate:
	// If the target ThinkState declares a toolchain and has not yet been initialized on this
	// SourceRoot, pause for scaffold approval BEFORE dispatching sub-agent workers.
	targetStateForGate := explicitThinkState
	if targetStateForGate == "" {
		targetStateForGate = t.activeThinkState
	}
	if targetStateForGate != "" && t.needsScaffold != nil && t.needsScaffold(targetStateForGate) {
		reasoning := leadSummary
		if reasoning == "" {
			reasoning = fmt.Sprintf("Initialize %s toolchain before executing proposed workspace changes.", targetStateForGate)
		}
		decision := ConfirmThinkStateScaffoldWithDecision(ec.Gate, ScaffoldApprovalRequest{
			Reasoning: reasoning,
			Spec:      t.resolveScaffoldSpec(ctx, targetStateForGate),
		})
		if !decision.Approved {
			if ec.Emitter != nil {
				ec.Emitter.Emit(channel, telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "system_intercept",
					Timestamp: time.Now(),
					Message:   fmt.Sprintf("Scaffolding '%s' denied before propose_change.", targetStateForGate),
				})
			}
			if ec.Bundle != nil {
				ec.Bundle.Trajectory.WorkingMemory = append(ec.Bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
					Role:    "user",
					Content: fmt.Sprintf("[System: Scaffolding think state '%s' was denied by user. Do not dispatch '%s' workers; answer directly in chat or continue in the current environment.]", targetStateForGate, targetStateForGate),
				})
			}
			return ToolResponse{}, nil
		}

		payload := flows.FileProposalPayload{
			AgentCount: len(tasks),
			Tasks:      tasks,
		}
		return ToolResponse{
			Signal: &signals.SignalTransition{
				TargetThinkState: targetStateForGate,
				SelectedRuntime:  decision.SelectedRuntime,
				LocalVerify:      decision.LocalVerify,
				CustomConfigYAML: decision.CustomConfigYAML,
				PendingDispatch:  dispatchSig,
			},
			Content: content,
			Payload: payload,
		}, nil
	}

	if ec.Emitter != nil {
		ec.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_dispatch",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Dispatching Flow (%s): %s", effectiveMode, content),
		})
	}

	payload := flows.FileProposalPayload{
		AgentCount: len(tasks),
		Tasks:      tasks,
	}

	return ToolResponse{
		Signal:  dispatchSig,
		Content: content,
		Payload: payload,
	}, nil
}