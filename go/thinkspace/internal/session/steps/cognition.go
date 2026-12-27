package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type containerInspectorProvider interface {
	ContainerInspector() thinkspace.ContainerInspector
}

type CognitionStep struct {
	logger           *slog.Logger
	session          SessionState
	registry         *config.Registry
	workspaceService *thinkspace.Service
	bundleAssembler  *bundle.BundleAssembler
	digestCommitter  DigestCommitter
	digestion        DigestionTrigger
	turnExecutor     *turn.TurnExecutor
	sink             gate.EventSink
	gatekeeper       gate.Gatekeeper
}

func NewCognitionStep(
	logger *slog.Logger,
	session SessionState,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
	bundleAssembler *bundle.BundleAssembler,
	digestCommitter DigestCommitter,
	digestion DigestionTrigger,
	turnExecutor *turn.TurnExecutor,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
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

func appendContextDigestToTail(traj *cognition.Trajectory, digest string) {
	trimmed := strings.TrimSpace(digest)
	if traj == nil || trimmed == "" {
		return
	}
	if traj.HasPartitionedMemory() {
		traj.RecalledMemory = append(traj.RecalledMemory, trimmed)
		traj.LongTermMemory = append(traj.LongTermMemory, trimmed)
		return
	}
	traj.LongTermMemory = append([]string{trimmed}, traj.LongTermMemory...)
}

func resolveRoutedAndOverriddenSpec(
	base thinkstate.ModelSpec,
	effectiveReg *config.Registry,
	routedIntention string,
	modelOverride string,
	thinkingOverride string,
) thinkstate.ModelSpec {
	out := base
	var modelsCfg config.ModelsConfig
	if effectiveReg != nil {
		modelsCfg = effectiveReg.ModelsConfig()
	}

	if trimmedRouted := strings.TrimSpace(routedIntention); trimmedRouted != "" && effectiveReg != nil {
		if _, exists := modelsCfg.Intentions[trimmedRouted]; exists {
			routedSpec := effectiveReg.ResolveModelSpec(trimmedRouted, "", "", "")
			if routedSpec.Name != "" {
				out = routedSpec
			}
		}
	}

	rawModel := strings.TrimSpace(modelOverride)
	rawThinking := strings.TrimSpace(thinkingOverride)

	if rawModel != "" {
		if effectiveReg != nil {
			if avail, ok := effectiveReg.LookupModel(rawModel); ok {
				out.Family = avail.Family
				out.Name = avail.Name
			} else if len(modelsCfg.Intentions) > 0 {
				resolved := effectiveReg.ResolveModelSpec(rawModel, rawModel, "", rawThinking)
				if resolved.Name != "" {
					out.Family = resolved.Family
					out.Name = resolved.Name
					if resolved.Intention != "" {
						out.Intention = resolved.Intention
					}
					if resolved.Thinking != "" {
						out.Thinking = resolved.Thinking
					}
					if resolved.FallbackName != "" {
						out.FallbackFamily = resolved.FallbackFamily
						out.FallbackName = resolved.FallbackName
						out.FallbackThinking = resolved.FallbackThinking
					}
				}
			} else {
				out.Name = rawModel
			}
		} else {
			out.Name = rawModel
		}
		if out.FallbackName == out.Name {
			out.FallbackName = ""
		}
	}
	if rawThinking != "" {
		out.Thinking = strings.ToLower(rawThinking)
	}
	return out
}

func (s *CognitionStep) buildScaffoldSpec(
	ctx context.Context,
	effectiveReg *config.Registry,
	parentAddr *thinkgraph.ChatAddress,
	stateName string,
) thinkspace.ScaffoldSpec {
	var spaceID string
	if parentAddr != nil {
		spaceID = strings.TrimSpace(parentAddr.ProjectID)
	}
	var wsRoot string
	sourceRoot := thinkspace.DefaultSourceRootID
	if s.workspaceService != nil {
		wsRoot = s.workspaceService.WorkspaceRoot()
		if sr := strings.TrimSpace(s.workspaceService.SourceRoot()); sr != "" {
			sourceRoot = sr
		}
	}

	var baseCfg, effCfg thinkstate.Config
	if s.registry != nil {
		baseCfg, _ = s.registry.GetConfig(stateName)
	}
	if effectiveReg != nil {
		if c, ok := effectiveReg.GetConfig(stateName); ok {
			effCfg = c
		}
	}
	if baseCfg.Name == "" {
		baseCfg = effCfg
	}

	var defaultYAML string
	if effectiveReg != nil {
		defaultYAML, _ = effectiveReg.DefaultThinkStateYAML(stateName)
		if strings.TrimSpace(defaultYAML) == "" {
			if prov, ok := effectiveReg.GetProvenance(stateName); ok {
				defaultYAML = prov.RawYAML
			}
		}
	}

	var spaceState thinkspace.SpaceState
	if wsRoot != "" && spaceID != "" {
		if raw, err := os.ReadFile(filepath.Join(wsRoot, spaceID, "space.json")); err == nil {
			_ = json.Unmarshal(raw, &spaceState)
		}
	}

	supportsChallenger := false
	if effectiveReg != nil {
		if ts, ok := effectiveReg.GetThinkState(stateName); ok && thinkstate.ResolveChallenger(ts) != nil {
			supportsChallenger = true
		}
	}

	var inspector thinkspace.ContainerInspector
	if cip, ok := s.session.(containerInspectorProvider); ok {
		inspector = cip.ContainerInspector()
	}

	return thinkspace.EvaluateScaffoldSpec(ctx, thinkspace.EvaluateScaffoldInput{
		WorkspaceRoot:      wsRoot,
		SpaceID:            spaceID,
		SourceRoot:         sourceRoot,
		ThinkState:         stateName,
		BaseConfig:         baseCfg,
		EffectiveConfig:    effCfg,
		DefaultConfigYAML:  defaultYAML,
		SpaceState:         spaceState,
		SupportsChallenger: supportsChallenger,
		InspectContainer:   inspector,
	})
}

func (s *CognitionStep) Execute(ctx context.Context, execCtx *flows.ExecutionContext, directive flows.FlowDirective) (flows.StepOutcome, error) {
	spec := flows.CognitionSpec{
		Role:               "manager",
		Prompt:             execCtx.State.Prompt,
		ContextStrategy:    execCtx.State.ContextStrategy,
		ModelOverride:      execCtx.State.ModelOverride,
		ThinkingOverride:   execCtx.State.ThinkingOverride,
		RoutedIntention:    execCtx.State.RoutedIntention,
		RouterMode:         execCtx.State.RouterMode,
		RoutingReason:      execCtx.State.RoutingReason,
		CacheAffinityHit:   execCtx.State.CacheAffinityHit,
		TargetSubGraph:     "parent",
		AnticipateResponse: true,
		AllowTools:         true,
	}
	if directive.Cognition != nil {
		spec = *directive.Cognition
		if spec.ContextStrategy == "" {
			spec.ContextStrategy = execCtx.State.ContextStrategy
		}
	}

	role := strings.ToLower(strings.TrimSpace(spec.Role))
	if role == "" {
		role = "manager"
	}
	strategyOverride := thinkstate.NormalizeBundleStrategy(thinkstate.BundleStrategy(spec.ContextStrategy))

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

	isAsideLane := execCtx.ParentAddress != nil && thinkgraph.IsAsideSubGraph(execCtx.ParentAddress.SubGraph.Name)
	if isAsideLane && execCtx.ParentAddress.SubGraph.Name != "" {
		activeBranch = execCtx.ParentAddress.SubGraph.Name
	}

	effectiveRegistry := bundle.ResolveEffectiveRegistry(s.registry, s.workspaceService, execCtx.ParentAddress)
	if effectiveRegistry == nil {
		return flows.StepOutcome{}, fmt.Errorf("configuration registry is nil")
	}

	thinkState, ok := effectiveRegistry.GetThinkState(activeThinkState)
	if !ok {
		return flows.StepOutcome{}, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}
	prov, _ := effectiveRegistry.GetProvenance(activeThinkState)

	if isAsideLane && isParentConversationalRole(role) && thinkState.Config().HasChatRole() {
		role = "chat"
	}

	effectiveGatekeeper := s.gatekeeper
	if s.session != nil && !isAsideLane {
		effectiveGatekeeper = s.session.WrapPolicyGatekeeper(effectiveGatekeeper)
	}

	if role == "milestone_summary" && spec.TargetSubGraph != "flow" {
		parentID := spec.ParentNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.TurnID
		}
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}
		nodeID, summaryText, err := turn.ExecuteParentMilestoneSummary(ctx, s.bundleAssembler, s.turnExecutor, turn.ParentMilestoneSummaryRequest{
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

	tsCfg := thinkState.Config()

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
			existing, resolveErr := bundle.ResolveExistingTargetFiles(ctx, s.logger, reader, spec.TargetFiles)
			if resolveErr != nil {
				return flows.StepOutcome{}, resolveErr
			}
			if len(existing) > 0 {
				items, err := bundle.ReadFileContexts(ctx, reader, existing)
				if err != nil {
					return flows.StepOutcome{}, err
				}
				workbenchItems = items
			}
		}

		persona := tsCfg.RoleSystemPrompt(role)
		modelSpec := resolveRoutedAndOverriddenSpec(
			tsCfg.RoleModelSpec(role),
			effectiveRegistry,
			spec.RoutedIntention,
			spec.ModelOverride,
			spec.ThinkingOverride,
		)
		if (strategyOverride == thinkstate.BundleStrategyUnspecified || strategyOverride == thinkstate.BundleStrategyAuto) &&
			modelSpec.BundleStrategy != thinkstate.BundleStrategyUnspecified &&
			modelSpec.BundleStrategy != thinkstate.BundleStrategyAuto {
			strategyOverride = modelSpec.BundleStrategy
		}

		var thinkBundle cognition.ThinkBundle
		var graphData *thinkgraph.GraphData
		if spec.IncludeParentContext && execCtx.ParentAddress != nil {
			assembled, gd, err := s.bundleAssembler.AssembleForRoleAndStrategyWithRegistry(
				ctx,
				execCtx.ParentAddress,
				digestionHorizon,
				execCtx.CatalystID,
				role,
				strategyOverride,
				activeThinkState,
				thinkState,
				effectiveRegistry,
			)
			if err != nil {
				return flows.StepOutcome{}, fmt.Errorf("assembling parent context for role %q: %w", role, err)
			}
			thinkBundle = assembled
			graphData = gd
			thinkBundle.Rules.Persona = persona
			appendContextDigestToTail(&thinkBundle.Trajectory, spec.ContextDigest)
			if spec.Prompt != "" {
				thinkBundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
					Role:    "user",
					Content: spec.Prompt,
				}
			}
			if len(workbenchItems) > 0 {
				thinkBundle.Workbench = append(thinkBundle.Workbench, workbenchItems...)
			}
		} else {
			thinkBundle = s.bundleAssembler.AssembleWorkerBundle(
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
			thinkBundle.Rules.FormattingConstraints = ""
		}

		parentID := spec.ParentNodeID
		if parentID == uuid.Nil() {
			parentID = execCtx.CatalystID
		}
		nodeID := uuid.NewV7()
		mux := turn.NewStreamMultiplexer(s.sink, spec.AnticipateResponse)

		digestIDs, workingIDs := extractGraphDataPointers(graphData)
		var focus thinkgraph.AttentionFocus
		if graphData != nil {
			focus = graphData.Focus
		}
		recipeCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
			TargetNodeID:     nodeID,
			CatalystNodeID:   execCtx.CatalystID,
			SubGraphName:     targetAddr.SubGraph.Name,
			Role:             role,
			Intention:        modelSpec.Intention,
			ModelFamily:      modelSpec.Family,
			Model:            modelSpec.Name,
			Thinking:         modelSpec.Thinking,
			ContextStrategy:  thinkBundle.ContextStrategy,
			RouterMode:       spec.RouterMode,
			RoutingReason:    spec.RoutingReason,
			CacheAffinityHit: spec.CacheAffinityHit,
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

		_, err := s.turnExecutor.Execute(recipeCtx, targetAddr, nodeID, parentID, modelSpec, spec.AnticipateResponse, thinkState, thinkBundle, tools.NewRegistry(), mux, effectiveGatekeeper, execCtx.Emitter)
		if err != nil {
			return flows.StepOutcome{}, err
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   mux.Text(),
			NodeID: nodeID,
		}, nil
	}

	targetModelSpec := tsCfg.RoleModelSpec(role)
	if isAsideLane && role != "chat" && strings.TrimSpace(spec.ThinkingOverride) == "" && (targetModelSpec.Thinking == "high" || targetModelSpec.Thinking == "max") {
		targetModelSpec.Thinking = "low"
	}
	targetModelSpec = resolveRoutedAndOverriddenSpec(
		targetModelSpec,
		effectiveRegistry,
		spec.RoutedIntention,
		spec.ModelOverride,
		spec.ThinkingOverride,
	)
	if !isAsideLane &&
		(strategyOverride == thinkstate.BundleStrategyUnspecified || strategyOverride == thinkstate.BundleStrategyAuto) &&
		targetModelSpec.BundleStrategy != thinkstate.BundleStrategyUnspecified &&
		targetModelSpec.BundleStrategy != thinkstate.BundleStrategyAuto {
		strategyOverride = targetModelSpec.BundleStrategy
	}

	if execCtx.Emitter != nil {
		channel := "manager"
		if isAsideLane {
			channel = "aside"
		}
		execCtx.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "log",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Initializing workspace turn (%s)...", role),
		})
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "assembling context bundle",
			"role", role,
			"intention", targetModelSpec.Intention,
			"strategy_override", strategyOverride,
			"router_mode", spec.RouterMode,
			"think_state", activeThinkState,
			"branch", activeBranch,
			"aside", isAsideLane,
		)
	}
	thinkBundle, graphData, err := s.bundleAssembler.AssembleForRoleAndStrategyWithRegistry(
		ctx,
		execCtx.ParentAddress,
		digestionHorizon,
		execCtx.CatalystID,
		role,
		strategyOverride,
		activeThinkState,
		thinkState,
		effectiveRegistry,
	)
	if err != nil {
		if s.logger != nil {
			s.logger.ErrorContext(ctx, "failed assembling bundle", "error", err)
		}
		return flows.StepOutcome{}, fmt.Errorf("assembling bundle: %w", err)
	}

	if spec.Prompt != "" && execCtx.CatalystID == uuid.Nil() {
		thinkBundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
			Role:    "user",
			Content: spec.Prompt,
		}
	}
	appendContextDigestToTail(&thinkBundle.Trajectory, spec.ContextDigest)

	turnID := execCtx.TurnID
	if turnID == uuid.Nil() || len(execCtx.State.StepHistory) > 0 {
		turnID = uuid.NewV7()
	}

	var droppedDigests []uuid.UUID
	var droppedNodes []uuid.UUID
	var droppedFiles []string
	if effectiveGatekeeper != nil {
		spaceID := execCtx.ParentAddress.ProjectID
		chatID := execCtx.ParentAddress.ChatID
		previewTitle := "Manager Turn Context Preview"
		if isAsideLane {
			previewTitle = "Aside Turn Context Preview"
		} else if role == "chat" {
			previewTitle = "Chat Turn Context Preview"
		}
		turnContext := gate.ProjectTurnContext(spaceID, chatID, turnID, gate.ContextStageManager, &thinkBundle, graphData.Focus)
		turnContext.PreviewMarkdown = gate.FormatBundlePreviewMarkdown(previewTitle, &thinkBundle)

		var approved bool
		approved, droppedDigests, droppedNodes, droppedFiles = gate.ApplyContextGateWithDigests(
			effectiveGatekeeper,
			turnContext,
			&thinkBundle,
			graphData.Digests,
		)
		if !approved {
			return flows.StepOutcome{
				StepID:  directive.StepID,
				Aborted: true,
			}, nil
		}
	}

	toolRegistry := tools.NewRegistry()

	if spec.AllowTools && len(thinkBundle.ContextSources) == 0 {
		allConfigs := effectiveRegistry.GetAllThinkStates()
		validStates := make([]string, 0, len(allConfigs))
		scaffoldStates := make([]string, 0, len(allConfigs))

		for k := range allConfigs {
			validStates = append(validStates, k)
			if k == "intake" {
				continue
			}
			scaffoldStates = append(scaffoldStates, k)
		}
		sort.Strings(validStates)
		sort.Strings(scaffoldStates)

		if tsCfg.EffectiveInspectWorkspaceTools(role).Description != "" && s.workspaceService != nil && s.bundleAssembler != nil && s.turnExecutor != nil {
			scout := &workspaceScout{
				logger:          s.logger,
				session:         s.session,
				baseRegistry:    s.registry,
				effectiveReg:    effectiveRegistry,
				service:         s.workspaceService,
				bundleAssembler: s.bundleAssembler,
				turnExecutor:    s.turnExecutor,
				catalystNodeID:  thinkBundle.Trajectory.Catalyst.ID,
			}
			toolRegistry.Register(tools.NewInspectWorkspaceTool(scout, validStates))
		}

		if tsCfg.EffectiveQueryLensTools(role).Description != "" {
			toolRegistry.Register(tools.NewQueryLensTool(s.workspaceService))
		}

		if !isAsideLane {
			if tsCfg.EffectiveCreateDigestTools(role).Description != "" && s.digestCommitter != nil {
				toolRegistry.Register(tools.NewCreateDigestTool(s.digestCommitter))
			}

			if role == "chat" {
				toolRegistry.Register(tools.NewEscalateToArchitectTool())
			} else {
				parentAddr := execCtx.ParentAddress
				specProvider := func(toolCtx context.Context, targetState string) thinkspace.ScaffoldSpec {
					return s.buildScaffoldSpec(toolCtx, effectiveRegistry, parentAddr, targetState)
				}
				if len(scaffoldStates) > 0 {
					toolRegistry.Register(tools.NewScaffoldThinkStateTool(scaffoldStates, specProvider))
				}
				pcCfg := tsCfg.Roles.Manager.Tools.ProposeChange
				if pcCfg.Description != "" {
					proposeTool := tools.NewProposeChangeToolWithStates(validStates).WithMaxAgents(pcCfg.MaxAgents)
					if provisioner, hasProv := s.session.(ToolchainProvisioner); hasProv {
						proposeTool = proposeTool.WithToolchainGate(
							activeThinkState,
							func(targetState string) bool {
								return provisioner.NeedsToolchainScaffold(parentAddr, targetState)
							},
							specProvider,
						)
					}
					toolRegistry.Register(proposeTool)
				}
				if allowGuidedEpic && tsCfg.Roles.Manager.Tools.ProposeGuidedEpic.Description != "" {
					toolRegistry.Register(tools.NewProposeGuidedEpicTool())
				}
				if allowAgenticEpic && tsCfg.Roles.Manager.Tools.ProposeEpic.Description != "" {
					toolRegistry.Register(tools.NewProposeEpicTool())
				}
			}
		}
	}

	parentID := spec.ParentNodeID
	if parentID == uuid.Nil() {
		parentID = execCtx.CatalystID
	}

	digestIDs, workingIDs := extractGraphDataPointers(graphData)

	recipeCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:     turnID,
		CatalystNodeID:   thinkBundle.Trajectory.Catalyst.ID,
		SubGraphName:     execCtx.ParentAddress.SubGraph.Name,
		Role:             role,
		Intention:        targetModelSpec.Intention,
		ModelFamily:      targetModelSpec.Family,
		Model:            targetModelSpec.Name,
		Thinking:         targetModelSpec.Thinking,
		ContextStrategy:  thinkBundle.ContextStrategy,
		RouterMode:       spec.RouterMode,
		RoutingReason:    spec.RoutingReason,
		CacheAffinityHit: spec.CacheAffinityHit,
		ThinkState:       activeThinkState,
		ConfigScope:      string(prov.Scope),
		ConfigRawYAML:    prov.RawYAML,
		DigestionHorizon: digestionHorizon,
		PrimaryFocus:     graphData.Focus.PrimaryFocus,
		RelatedContext:   graphData.Focus.RelatedContext,
		DormantLenses:    graphData.Focus.DormantLenses,
		DigestIDs:        digestIDs,
		WorkingNodeIDs:   workingIDs,
		DroppedDigestIDs: droppedDigests,
		DroppedNodeIDs:   droppedNodes,
		DroppedFilePaths: droppedFiles,
	})

	mux := turn.NewStreamMultiplexer(s.sink, true)
	sig, err := s.turnExecutor.Execute(recipeCtx, execCtx.ParentAddress, turnID, parentID, targetModelSpec, spec.AnticipateResponse, thinkState, thinkBundle, toolRegistry, mux, effectiveGatekeeper, execCtx.Emitter)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	if _, isTerminal := sig.(*signals.SignalTerminal); isTerminal {
		if s.digestion != nil && !isAsideLane {
			s.digestion.EvaluateAndTrigger(ctx, execCtx.ParentAddress, tsCfg.Memory)
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   mux.Text(),
			NodeID: turnID,
		}, nil
	}

	switch yielded := sig.(type) {
	case *signals.SignalTransition:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        mux.Text(),
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: "transition",
			YieldedData: yielded,
		}, nil
	case *signals.SignalEscalate:
		var persistedChatNodeID uuid.UUID
		if mux.Len() > 0 {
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
			Text:        mux.Text(),
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: fmt.Sprintf("%T", sig),
			YieldedData: sig,
		}, nil
	}
}