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

const ProposeGuidedEpic ToolName = "propose_guided_epic"

// ProposeGuidedEpicTool initiates a timeline-paced Guided Epic workflow that pauses on the
// main conversation timeline after each verified wave with a milestone summary and timed gate.
type ProposeGuidedEpicTool struct{}

func NewProposeGuidedEpicTool() *ProposeGuidedEpicTool {
	return &ProposeGuidedEpicTool{}
}

func (t *ProposeGuidedEpicTool) Name() ToolName {
	return ProposeGuidedEpic
}

func (t *ProposeGuidedEpicTool) DefaultDescription() string {
	return "Initiate a Guided Epic workflow for multi-phase features, codebase reviews, or cross-package refactors, reporting progress back to the main timeline after each phase."
}

func (t *ProposeGuidedEpicTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling propose_guided_epic arguments: %w", err)
	}

	var request ProposeEpicRequest
	if err := json.Unmarshal(argumentBytes, &request); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid propose_guided_epic schema: %w", err)
	}

	channel := telemetryChannelForAddress(ec.Address)
	goal := strings.TrimSpace(request.Goal)
	if goal == "" {
		if ec.Emitter != nil {
			ec.Emitter.Emit(channel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Manager provided an empty goal for propose_guided_epic. Aborting.",
			})
		}
		return ToolResponse{}, fmt.Errorf("manager provided empty guided epic goal")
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

	content := truncateSummaryRunes(fmt.Sprintf("Planning Guided Epic: %s", goal), 160)

	if ec.Emitter != nil {
		ec.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "flow_dispatch",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Dispatching Guided Epic Flow: %s", content),
		})
	}

	payload := flows.FileProposalPayload{
		AgentCount: 1,
		Tasks:      seedTasks,
	}

	return ToolResponse{
		Signal: &signals.SignalDispatchFlow{
			FlowName:   "guided_epic",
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
