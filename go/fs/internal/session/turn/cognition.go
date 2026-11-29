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
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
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

func isParentConversationalRole(role string) bool {
	return role == "manager" || role == "chat"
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

	// Deterministic zero-token phase receipt on parent timeline (FanInBriefReceipt)
	if role == "milestone_receipt" && spec.TargetSubGraph != "flow" {
		if execCtx.ParentAddress == nil {
			return flows.StepOutcome{}, fmt.Errorf("parent subgraph address is nil")
		}
		parentID := spec.ParentNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.TurnID
		}
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}

		receiptText := strings.TrimSpace(spec.Prompt)
		ev := thinkgraph.NewEvent(thinkgraph.EventSystem, receiptText)
		ev.Tags = []string{"epic"}
		if parentID != uuid.Nil() {
			ev.Edges = map[string]string{"parent_id": parentID.String()}
		}

		broadcaster := topology.NewBroadcasterFromService(s.logger, s.workspaceService)
		if err := broadcaster.AppendAndStream(ctx, execCtx.ParentAddress, ev, s.sink); err != nil {
			return flows.StepOutcome{}, fmt.Errorf("appending milestone receipt to main timeline: %w", err)
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   receiptText,
			NodeID: ev.ID,
		}, nil
	}

	var activeThinkState string
	var digestionHorizon uuid.UUID
	var activeBranch string
	allowGuidedEpic := true
	allowAgenticEpic := false
	if s.session != nil {
		activeThinkState = s.session.ActiveThinkState()
		digestionHorizon = s.session.DigestionHorizon()
		activeBranch = s.session.ActiveBranch()
		allowGuidedEpic = s.session.AllowGuidedEpic()
		allowAgenticEpic = s.session.AllowAgenticEpic()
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

	// Shared Main-Timeline Milestone Summary (used by GuidedEpicFlow after each verified phase)
	if role == "milestone_summary" && spec.TargetSubGraph != "flow" {
		parentID := spec.ParentNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.TurnID
		}
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}
		nodeID, summaryText, err := ExecuteParentMilestoneSummary(ctx, s.bundleAssembler, s.turnExecutor, ParentMilestoneSummaryRequest{
			ParentAddress:  execCtx.ParentAddress,
			ParentNodeID:   parentID,
			CatalystNodeID: execCtx.CatalystID,
			RecipeRole:     "milestone_summary",
			ThinkStateName: activeThinkState,
			Space:          thinkState,
			Provenance:     prov,
			ContextDigest:  spec.ContextDigest,
			Prompt:         spec.Prompt,
			Sink:           s.sink,
			Gatekeeper:     effectiveGatekeeper,
			Emitter:        execCtx.Emitter,
		})
		if err != nil {
			return flows.StepOutcome{}, err
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   summaryText,
			NodeID: nodeID,
		}, nil
	}

	// Specialist / isolated step (non-parent subgraph or non-conversational role such as "worker", "planner", "wave_reviewer")
	if spec.TargetSubGraph == "flow" || !isParentConversationalRole(role) {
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
			existing, resolveErr := ResolveExistingTargetFiles(ctx, s.logger, reader, spec.TargetFiles)
			if resolveErr != nil {
				return flows.StepOutcome{}, resolveErr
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
		modelSpec := tsCfg.RoleModelSpec(role)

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
			ModelFamily:      modelSpec.Family,
			Model:            modelSpec.Name,
			Thinking:         modelSpec.Thinking,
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

		_, err := s.turnExecutor.Execute(recipeCtx, targetAddr, nodeID, parentID, modelSpec, spec.AnticipateResponse, thinkState, bundle, tools.NewRegistry(), mux, effectiveGatekeeper, execCtx.Emitter)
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
			Message:   fmt.Sprintf("Initializing workspace turn (%s)...", role),
		})
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "assembling context bundle", "role", role, "think_state", activeThinkState, "branch", activeBranch)
	}
	bundle, graphData, err := s.bundleAssembler.AssembleForRoleWithRegistry(ctx, execCtx.ParentAddress, digestionHorizon, execCtx.CatalystID, role, activeThinkState, thinkState, effectiveRegistry)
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
	previewTitle := "Manager Turn Context Preview"
	if role == "chat" {
		previewTitle = "Chat Turn Context Preview"
	}
	turnContext := ProjectTurnContext(spaceID, chatID, turnID, ContextStageManager, &bundle, graphData.Focus)
	turnContext.PreviewMarkdown = FormatBundlePreviewMarkdown(previewTitle, &bundle)

	approved, droppedNodes, droppedFiles := applyContextGateTracked(effectiveGatekeeper, turnContext, &bundle)
	if !approved {
		return flows.StepOutcome{
			StepID:  directive.StepID,
			Aborted: true,
		}, nil
	}

	tsCfg := thinkState.Config()
	toolRegistry := tools.NewRegistry()
	if spec.AllowTools {
		allConfigs := effectiveRegistry.GetAllThinkStates()
		validStates := make([]string, 0, len(allConfigs))
		for k := range allConfigs {
			validStates = append(validStates, k)
		}
		sort.Strings(validStates)
		toolRegistry.Register(tools.NewTransitionThinkStateTool(validStates))

		if tsCfg.EffectiveQueryLensTools(role).Description != "" {
			toolRegistry.Register(tools.NewQueryLensTool(s.workspaceService))
		}

		if tsCfg.EffectiveCreateDigestTools(role).Description != "" && s.digestCommitter != nil {
			toolRegistry.Register(tools.NewCreateDigestTool(s.digestCommitter))
		}

		if role == "chat" {
			toolRegistry.Register(tools.NewEscalateToArchitectTool())
		} else {
			if tsCfg.Roles.Manager.Tools.ProposeChange.Description != "" {
				toolRegistry.Register(tools.NewProposeChangeTool())
			}
			if allowGuidedEpic && tsCfg.Roles.Manager.Tools.ProposeGuidedEpic.Description != "" {
				toolRegistry.Register(tools.NewProposeGuidedEpicTool())
			}
			if allowAgenticEpic && tsCfg.Roles.Manager.Tools.ProposeEpic.Description != "" {
				toolRegistry.Register(tools.NewProposeEpicTool())
			}
		}
	}

	parentID := spec.ParentNodeID
	if parentID == uuid.Nil() {
		parentID = execCtx.CatalystID
	}

	digestIDs, workingIDs := extractGraphDataPointers(graphData)
	targetModelSpec := tsCfg.RoleModelSpec(role)
	recipeCtx := WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:     turnID,
		CatalystNodeID:   bundle.Trajectory.Catalyst.ID,
		SubGraphName:     execCtx.ParentAddress.SubGraph.Name,
		Role:             role,
		ModelFamily:      targetModelSpec.Family,
		Model:            targetModelSpec.Name,
		Thinking:         targetModelSpec.Thinking,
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
	sig, err := s.turnExecutor.Execute(recipeCtx, execCtx.ParentAddress, turnID, parentID, targetModelSpec, spec.AnticipateResponse, thinkState, bundle, toolRegistry, mux, effectiveGatekeeper, execCtx.Emitter)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	if _, isTerminal := sig.(*signals.SignalTerminal); isTerminal {
		if s.digestion != nil {
			s.digestion.EvaluateAndTrigger(ctx, execCtx.ParentAddress, tsCfg.Memory)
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
	case *signals.SignalEscalate:
		var persistedChatNodeID uuid.UUID
		if mux.buffer.Len() > 0 {
			persistedChatNodeID = turnID
		}
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        yielded.Objective,
			NodeID:      persistedChatNodeID,
			ToolYielded: true,
			YieldedKind: "escalate",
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
			YieldedData: sig,
		}, nil
	}
}
