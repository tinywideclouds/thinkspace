package turn

import (
	"context"
	"fmt"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ParentMilestoneSummaryRequest configures a shared Manager summary turn streamed directly
// onto the parent conversation timeline (used by both SynthesisStep and GuidedEpicFlow).
type ParentMilestoneSummaryRequest struct {
	ParentAddress  *thinkgraph.ChatAddress
	ParentNodeID   uuid.UUID
	CatalystNodeID uuid.UUID
	RecipeRole     string
	ThinkStateName string
	Space          thinkstate.ThinkState
	Provenance     config.ConfigProvenance
	ContextDigest  string
	Prompt         string
	Sink           gate.EventSink
	Gatekeeper     gate.Gatekeeper
	Emitter        telemetry.Emitter
}

// ExecuteParentMilestoneSummary assembles a clean Manager-role summary bundle (with worker
// formatting constraints stripped) and streams an EventModel milestone report onto ParentAddress.
func ExecuteParentMilestoneSummary(
	ctx context.Context,
	assembler *bundle.BundleAssembler,
	executor *TurnExecutor,
	req ParentMilestoneSummaryRequest,
) (uuid.UUID, string, error) {
	if req.ParentAddress == nil {
		return uuid.Nil(), "", fmt.Errorf("parent subgraph address is nil")
	}
	if req.Space == nil {
		return uuid.Nil(), "", fmt.Errorf("think state is nil")
	}
	if assembler == nil || executor == nil {
		return uuid.Nil(), "", fmt.Errorf("bundle assembler or turn executor is nil")
	}

	reviewBundle := assembler.AssembleWorkerBundle(
		ctx,
		req.ParentAddress.ProjectID,
		req.Space,
		req.Space.Config().ManagerSystemPrompt(),
		strings.TrimSpace(req.ContextDigest),
		strings.TrimSpace(req.Prompt),
		nil,
	)
	reviewBundle.Rules.FormattingConstraints = ""

	managerSpec := req.Space.Config().RoleModelSpec("manager")
	reviewNodeID := uuid.NewV7()
	recipeRole := strings.TrimSpace(req.RecipeRole)
	if recipeRole == "" {
		recipeRole = "milestone_summary"
	}

	reviewCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:   reviewNodeID,
		CatalystNodeID: req.CatalystNodeID,
		SubGraphName:   req.ParentAddress.SubGraph.Name,
		Role:           recipeRole,
		ModelFamily:    managerSpec.Family,
		Model:          managerSpec.Name,
		Thinking:       managerSpec.Thinking,
		ThinkState:     req.ThinkStateName,
		ConfigScope:    string(req.Provenance.Scope),
		ConfigRawYAML:  req.Provenance.RawYAML,
	})

	mux := NewStreamMultiplexer(req.Sink, true)
	if _, err := executor.Execute(
		reviewCtx,
		req.ParentAddress,
		reviewNodeID,
		req.ParentNodeID,
		managerSpec,
		true,
		req.Space,
		reviewBundle,
		tools.NewRegistry(),
		mux,
		req.Gatekeeper,
		req.Emitter,
	); err != nil {
		return uuid.Nil(), "", fmt.Errorf("executing parent timeline milestone summary: %w", err)
	}

	normText, _, _ := enrichWithVirtualAttribution(reviewBundle.Workbench, mux.Text(), nil, nil)
	return reviewNodeID, normText, nil
}
