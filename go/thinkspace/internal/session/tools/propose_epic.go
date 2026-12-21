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

const ProposeEpic ToolName = "propose_epic"

const (
	EpicGoal       = "goal"
	EpicInvariants = "invariants"
	EpicScopeFiles = "scope_files"
)

type ProposeEpicRequest struct {
	Goal         string   `json:"goal"`
	AssignedTags []string `json:"assigned_tags"`
	Invariants   string   `json:"invariants"`
	ScopeFiles   []string `json:"scope_files"`
}

type ProposeEpicTool struct{}

func NewProposeEpicTool() *ProposeEpicTool {
	return &ProposeEpicTool{}
}

func (t *ProposeEpicTool) Name() ToolName {
	return ProposeEpic
}

func (t *ProposeEpicTool) DefaultDescription() string {
	return "Initiate a multi-wave Epic workflow for complex cross-package features or phased refactors."
}

func (t *ProposeEpicTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling propose_epic arguments: %w", err)
	}

	var request ProposeEpicRequest
	if err := json.Unmarshal(argumentBytes, &request); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid propose_epic schema: %w", err)
	}

	channel := telemetryChannelForAddress(ec.Address)
	goal := strings.TrimSpace(request.Goal)
	if goal == "" {
		if ec.Emitter != nil {
			ec.Emitter.Emit(channel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Manager provided an empty goal for propose_epic. Aborting.",
			})
		}
		return ToolResponse{}, fmt.Errorf("manager provided empty epic goal")
	}

	scopeFiles, pathErr := normalizeCleanPaths(request.ScopeFiles)
	if pathErr != nil {
		return ToolResponse{}, pathErr
	}

	invariants := strings.TrimSpace(request.Invariants)
	seedTasks := []flows.SubAgentTask{
		{
			AgentID:       "planner",
			ContextDigest: invariants,
			Instruction:   goal,
			TargetFiles:   scopeFiles,
		},
	}

	content := truncateSummaryRunes(fmt.Sprintf("Planning Epic: %s", goal), 160)

	if ec.Emitter != nil {
		ec.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_dispatch",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Dispatching Epic Flow: %s", content),
		})
	}

	payload := flows.FileProposalPayload{
		AgentCount: 1,
		Tasks:      seedTasks,
	}

	return ToolResponse{
		Signal: &signals.SignalDispatchFlow{
			FlowName:   "epic",
			Intention:  goal,
			Goal:       goal,
			Invariants: invariants,
			Tags:       normalizeTags(request.AssignedTags),
			Tasks:      seedTasks,
		},
		Content: content,
		Payload: payload,
	}, nil
}
