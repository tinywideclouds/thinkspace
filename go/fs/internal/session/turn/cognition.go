package turn

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// DigestCommitter persists a manual context digest produced during a CognitionStep.
type DigestCommitter interface {
	CommitDigest(ctx context.Context, address *thinkgraph.ChatAddress, topicName string, tags []string, isSticky bool, instruction string, contextData string, bundle *cognition.ThinkBundle) error
}

// CognitionStep executes ActionRunLLM steps using BundleAssembler, PolicyGatekeeper, and TurnExecutor.
type CognitionStep struct {
	logger           *slog.Logger
	session          SessionState
	registry         *config.Registry
	workspaceService *thinkspace.Service
	bundleAssembler  *BundleAssembler
	digestCommitter  DigestCommitter
	digestion        DigestionTrigger
	turnExecutor     *TurnExecutor
	sink             EventSink
	gatekeeper       Gatekeeper
}

func NewCognitionStep(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	bundleAssembler *BundleAssembler,
	digestCommitter DigestCommitter,
	digestion DigestionTrigger,
	turnExecutor *TurnExecutor,
	sink EventSink,
	gatekeeper Gatekeeper,
) *CognitionStep {
	return &CognitionStep{
		logger:           logger,
		session:          session,
		registry:         registry,
		workspaceService: workspaceService,
		bundleAssembler:  bundleAssembler,
		digestCommitter:  digestCommitter,
		digestion:        digestion,
		turnExecutor:     turnExecutor,
		sink:             sink,
		gatekeeper:       gatekeeper,
	}
}

func (s *CognitionStep) Action() flows.FlowAction {
	return flows.ActionRunLLM
}

func extractGraphDataPointers(gd *thinkgraph.GraphData) (digestIDs []uuid.UUID, workingIDs []uuid.UUID) {
	if gd == nil {
		return nil, nil
	}
	if len(gd.Digests) > 0 {
		digestIDs = make([]uuid.UUID, 0, len(gd.Digests))
		for _, d := range gd.Digests {
			digestIDs = append(digestIDs, d.ID)
		}
	}
	if len(gd.Timeline) > 0 {
		workingIDs = make([]uuid.UUID, 0, len(gd.Timeline))
		for _, n := range gd.Timeline {
			workingIDs = append(workingIDs, n.ID)
		}
	}
	return digestIDs, workingIDs
}

func (s *CognitionStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	spec := flows.CognitionSpec{
		Role:               "manager",
		Prompt:             execCtx.State.Prompt,
		TargetSubGraph:     "parent",
		AnticipateResponse: true,
		AllowTools:         true,
	}
	if directive.Cognition != nil {
		spec = *directive.Cognition
	}

	role := strings.ToLower(strings.TrimSpace(spec.Role))
	if role == "" {
		role = "manager"
	}

	var activeThinkState string
	var digestionHorizon uuid.UUID
	var activeBranch string
	allowAgentEpic := true
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
		digestionHorizon = s.session.DigestionHorizon()
		activeBranch = s.session.ActiveBranch()
		allowAgentEpic = s.session.AllowAgentEpic()
	}

	effectiveRegistry := resolveEffectiveRegistry(s.registry, s.workspaceService, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("configuration registry is nil")
	}

	thinkState, ok := effectiveRegistry.GetThinkState(activeThinkState)
	if !ok {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, _ := effectiveRegistry.GetProvenance(activeThinkState)

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	// Specialist / isolated step (non-parent subgraph or non-manager role such as "worker", "planner", "critic")
	if spec.TargetSubGraph == "flow" || role != "manager" {
		targetAddr := execCtx.ParentAddress
		if spec.TargetSubGraph == "flow" && execCtx.FlowAddress != nil {
			targetAddr = execCtx.FlowAddress
		}
		if targetAddr == nil {
			return flows.StepOutcome{}, fmt.Errorf("target subgraph address is nil")
		}

		var workbenchItems []cognition.WorkbenchItem
		if s.workspaceService != nil && len(spec.TargetFiles) > 0 {
			reader := s.workspaceService.WorkbenchReader(targetAddr)
			var existing []string
			for _, f := range spec.TargetFiles {
				if _, err := reader.ReadFile(ctx, f); err == nil {
					existing = append(existing, f)
				}
			}
			if len(existing) > 0 {
				items, err := ReadFileContexts(ctx, reader, existing)
				if err != nil {
					return flows.StepOutcome{}, err
				}
				workbenchItems = items
			}
		}

		tsCfg := thinkState.Config()
		persona := tsCfg.RoleSystemPrompt(role)
		model := tsCfg.RoleModel(role)

		var bundle cognition.ThinkBundle
		var graphData *thinkgraph.GraphData
		if spec.IncludeParentContext && execCtx.ParentAddress != nil {
			assembled, gd, err := s.bundleAssembler.AssembleWithRegistry(ctx, execCtx.ParentAddress, digestionHorizon, execCtx.CatalystID, activeThinkState, thinkState, effectiveRegistry)
			if err != nil {
				return flows.StepOutcome{}, fmt.Errorf("assembling parent context for role %q: %w", role, err)
			}
			bundle = assembled
			graphData = gd
			bundle.Rules.Persona = persona
			if spec.ContextDigest != "" {
				bundle.Trajectory.LongTermMemory = append([]string{spec.ContextDigest}, bundle.Trajectory.LongTermMemory...)
			}
			if spec.Prompt != "" {
				bundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
					Role:    "user",
					Content: spec.Prompt,
				}
			}
			if len(workbenchItems) > 0 {
				bundle.Workbench = append(bundle.Workbench, workbenchItems...)
			}
		} else {
			bundle = s.bundleAssembler.AssembleWorkerBundle(
				ctx,
				targetAddr.ProjectID,
				thinkState,
				persona,
				spec.ContextDigest,
				spec.Prompt,
				workbenchItems,
			)
		}

		if role != "worker" {
			bundle.Rules.FormattingConstraints = ""
		}

		parentID := spec.ParentNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}
		nodeID := uuid.NewV7()
		mux := &streamMultiplexer{sink: s.sink, streamTextChunks: spec.AnticipateResponse}

		digestIDs, workingIDs := extractGraphDataPointers(graphData)
		var focus thinkgraph.AttentionFocus
		if graphData != nil {
			focus = graphData.Focus
		}
		recipeCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
			TargetNodeID:     nodeID,
			CatalystNodeID:   execCtx.CatalystID,
			SubGraphName:     targetAddr.SubGraph.Name,
			Role:             role,
			Model:            model,
			ThinkState:       activeThinkState,
			ConfigScope:      string(prov.Scope),
			ConfigRawYAML:    prov.RawYAML,
			DigestionHorizon: digestionHorizon,
			PrimaryFocus:     focus.PrimaryFocus,
			RelatedContext:   focus.RelatedContext,
			DormantLenses:    focus.DormantLenses,
			DigestIDs:        digestIDs,
			WorkingNodeIDs:   workingIDs,
		})

		_, err := s.turnExecutor.Execute(recipeCtx, targetAddr, nodeID, parentID, model, spec.AnticipateResponse, thinkState, bundle, tools.NewRegistry(), mux, effectiveGatekeeper, execCtx.Emitter)
		if err != nil {
			return flows.StepOutcome{}, err
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   mux.buffer.String(),
			NodeID: nodeID,
		}, nil
	}

	if execCtx.Emitter != nil {
		execCtx.Emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "log",
			Timestamp: time.Now(),
			Message:   "Initializing workspace turn...",
		})
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "assembling context bundle", "think_state", activeThinkState, "branch", activeBranch)
	}
	bundle, graphData, err := s.bundleAssembler.AssembleWithRegistry(ctx, execCtx.ParentAddress, digestionHorizon, execCtx.CatalystID, activeThinkState, thinkState, effectiveRegistry)
	if err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed assembling bundle", "error", err)
		}
		return flows.StepOutcome{}, fmt.Errorf("assembling bundle: %w", err)
	}

	if spec.Prompt != "" && execCtx.CatalystID == uuid.Nil() {
		bundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
			Role:    "user",
			Content: spec.Prompt,
		}
	}
	if spec.ContextDigest != "" {
		bundle.Trajectory.LongTermMemory = append([]string{spec.ContextDigest}, bundle.Trajectory.LongTermMemory...)
	}

	turnID := execCtx.TurnID
	if turnID == uuid.Nil() || len(execCtx.State.StepHistory) > 0 {
		turnID = uuid.NewV7()
	}

	spaceID := execCtx.ParentAddress.ProjectID
	chatID := execCtx.ParentAddress.ChatID
	turnContext := ProjectTurnContext(spaceID, chatID, turnID, ContextStageManager, &bundle, graphData.Focus)
	turnContext.PreviewMarkdown = FormatBundlePreviewMarkdown("Manager Turn Context Preview", &bundle)

	approved, droppedNodes, droppedFiles := applyContextGateTracked(effectiveGatekeeper, turnContext, &bundle)
	if !approved {
		return flows.StepOutcome{
			StepID:  directive.StepID,
			Aborted: true,
		}, nil
	}

	toolRegistry := tools.NewRegistry()
	if spec.AllowTools {
		allConfigs := effectiveRegistry.GetAllThinkStates()
		validStates := make([]string, 0, len(allConfigs))
		for k := range allConfigs {
			validStates = append(validStates, k)
		}
		sort.Strings(validStates)
		toolRegistry.Register(tools.NewTransitionThinkStateTool(validStates))

		if thinkState.Config().Roles.Manager.Tools.QueryLens.Description != "" {
			toolRegistry.Register(tools.NewQueryLensTool(s.workspaceService))
		}

		if thinkState.Config().Roles.Manager.Tools.ProposeChange.Description != "" {
			toolRegistry.Register(tools.NewProposeChangeTool())
		}

		if allowAgentEpic && thinkState.Config().Roles.Manager.Tools.ProposeEpic.Description != "" {
			toolRegistry.Register(tools.NewProposeEpicTool())
		}

		if thinkState.Config().Roles.Manager.Tools.CreateDigest.Description != "" && s.digestCommitter != nil {
			toolRegistry.Register(tools.NewCreateDigestTool(s.digestCommitter))
		}
	}

	parentID := spec.ParentNodeID
	if parentID == uuid.Nil() {
		parentID = execCtx.CatalystID
	}

	digestIDs, workingIDs := extractGraphDataPointers(graphData)
	managerModel := thinkState.Config().Roles.Manager.Model
	recipeCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:     turnID,
		CatalystNodeID:   bundle.Trajectory.Catalyst.ID,
		SubGraphName:     execCtx.ParentAddress.SubGraph.Name,
		Role:             "manager",
		Model:            managerModel,
		ThinkState:       activeThinkState,
		ConfigScope:      string(prov.Scope),
		ConfigRawYAML:    prov.RawYAML,
		DigestionHorizon: digestionHorizon,
		PrimaryFocus:     graphData.Focus.PrimaryFocus,
		RelatedContext:   graphData.Focus.RelatedContext,
		DormantLenses:    graphData.Focus.DormantLenses,
		DigestIDs:        digestIDs,
		WorkingNodeIDs:   workingIDs,
		DroppedNodeIDs:   droppedNodes,
		DroppedFilePaths: droppedFiles,
	})

	mux := &streamMultiplexer{sink: s.sink, streamTextChunks: true}
	sig, err := s.turnExecutor.Execute(recipeCtx, execCtx.ParentAddress, turnID, parentID, managerModel, spec.AnticipateResponse, thinkState, bundle, toolRegistry, mux, effectiveGatekeeper, execCtx.Emitter)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	if _, isTerminal := sig.(*signals.SignalTerminal); isTerminal {
		if s.digestion != nil {
			s.digestion.EvaluateAndTrigger(ctx, execCtx.ParentAddress, thinkState.Config().Memory)
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   mux.buffer.String(),
			NodeID: turnID,
		}, nil
	}

	switch yielded := sig.(type) {
	case *signals.SignalTransition:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        mux.buffer.String(),
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: "transition",
			YieldedData: yielded,
		}, nil
	case *signals.SignalDispatchFlow:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        yielded.Intention,
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: "dispatch_flow",
			YieldedData: yielded,
		}, nil
	default:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        mux.buffer.String(),
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: fmt.Sprintf("%T", sig),
			YieldedData: yielded,
		}, nil
	}
}
