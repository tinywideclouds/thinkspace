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

type cognitionRuntime struct {
	role                string
	strategyOverride    thinkstate.BundleStrategy
	activeThinkState    string
	activeBranch        string
	allowGuidedEpic     bool
	allowAgenticEpic    bool
	isAsideLane         bool
	effectiveRegistry   *config.Registry
	thinkState          thinkstate.ThinkState
	prov                config.ConfigProvenance
	effectiveGatekeeper gate.Gatekeeper
}

func (s *CognitionStep) resolveRuntime(
	execCtx *flows.ExecutionContext,
	role string,
	strategyOverride thinkstate.BundleStrategy,
) (cognitionRuntime, error) {
	rt := cognitionRuntime{
		role:             role,
		strategyOverride: strategyOverride,
		allowGuidedEpic:  true,
		allowAgenticEpic: false,
	}

	if s.session != nil {
		rt.activeThinkState = s.session.ActiveThinkState()
		rt.activeBranch = s.session.ActiveBranch()
		rt.allowGuidedEpic = s.session.AllowGuidedEpic()
		rt.allowAgenticEpic = s.session.AllowAgenticEpic()
	}

	rt.isAsideLane = execCtx.ParentAddress != nil && thinkgraph.IsAsideSubGraph(execCtx.ParentAddress.SubGraph.Name)
	if rt.isAsideLane && execCtx.ParentAddress.SubGraph.Name != "" {
		rt.activeBranch = execCtx.ParentAddress.SubGraph.Name
	}

	rt.effectiveRegistry = bundle.ResolveEffectiveRegistry(s.registry, s.workspaceService, execCtx.ParentAddress)
	if rt.effectiveRegistry == nil {
		return cognitionRuntime{}, fmt.Errorf("configuration registry is nil")
	}

	ts, ok := rt.effectiveRegistry.GetThinkState(rt.activeThinkState)
	if !ok {
		return cognitionRuntime{}, fmt.Errorf("think state configuration not found: %s", rt.activeThinkState)
	}
	rt.thinkState = ts
	rt.prov, _ = rt.effectiveRegistry.GetProvenance(rt.activeThinkState)

	if rt.isAsideLane && isParentConversationalRole(rt.role) && ts.Config().HasChatRole() {
		rt.role = "chat"
	}

	rt.effectiveGatekeeper = s.gatekeeper
	if s.session != nil && !rt.isAsideLane {
		rt.effectiveGatekeeper = s.session.WrapPolicyGatekeeper(rt.effectiveGatekeeper)
	}

	return rt, nil
}

func (s *CognitionStep) executeSubGraphRole(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	directive flows.FlowDirective,
	spec flows.CognitionSpec,
	rt cognitionRuntime,
) (flows.StepOutcome, error) {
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

	tsCfg := rt.thinkState.Config()
	persona := tsCfg.RoleSystemPrompt(rt.role)
	modelSpec := resolveRoutedAndOverriddenSpec(
		tsCfg.RoleModelSpec(rt.role),
		rt.effectiveRegistry,
		spec.RoutedIntention,
		spec.ModelOverride,
		spec.ThinkingOverride,
	)

	strategyOverride := rt.strategyOverride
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
			uuid.Nil(),
			execCtx.CatalystID,
			rt.role,
			strategyOverride,
			rt.activeThinkState,
			rt.thinkState,
			rt.effectiveRegistry,
		)
		if err != nil {
			return flows.StepOutcome{}, fmt.Errorf("assembling parent context for role %q: %w", rt.role, err)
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
			rt.thinkState,
			persona,
			spec.ContextDigest,
			spec.Prompt,
			workbenchItems,
		)
	}

	if rt.role != "worker" {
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
	var horizonID uuid.UUID
	if graphData != nil {
		focus = graphData.Focus
		horizonID = graphData.TagState.DigestionHorizonEvent
	}
	recipeCtx := turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{
		TargetNodeID:     nodeID,
		CatalystNodeID:   execCtx.CatalystID,
		SubGraphName:     targetAddr.SubGraph.Name,
		Role:             rt.role,
		Intention:        modelSpec.Intention,
		ModelFamily:      modelSpec.Family,
		Model:            modelSpec.Name,
		Thinking:         modelSpec.Thinking,
		ContextStrategy:  thinkBundle.ContextStrategy,
		RouterMode:       spec.RouterMode,
		RoutingReason:    spec.RoutingReason,
		CacheAffinityHit: spec.CacheAffinityHit,
		ThinkState:       rt.activeThinkState,
		ConfigScope:      string(rt.prov.Scope),
		ConfigRawYAML:    rt.prov.RawYAML,
		DigestionHorizon: horizonID,
		PrimaryFocus:     focus.PrimaryFocus,
		RelatedContext:   focus.RelatedContext,
		DormantLenses:    focus.DormantLenses,
		DigestIDs:        digestIDs,
		WorkingNodeIDs:   workingIDs,
	})

	_, err := s.turnExecutor.Execute(recipeCtx, targetAddr, nodeID, parentID, modelSpec, spec.AnticipateResponse, rt.thinkState, thinkBundle, tools.NewRegistry(), mux, rt.effectiveGatekeeper, execCtx.Emitter)
	if err != nil {
		return flows.StepOutcome{}, err
	}
	return flows.StepOutcome{
		StepID: directive.StepID,
		Text:   mux.Text(),
		NodeID: nodeID,
	}, nil
}

func resolveTurnTaggingActivation(effectiveReg *config.Registry, tsCfg thinkstate.Config, tagState thinkgraph.BranchTagState) (active bool, promptNote string) {
	warmTurns := tagState.WarmTurnsRemaining
	var graphCfg config.GraphCoreConfig
	hasGraph := false
	if effectiveReg != nil {
		if g, ok, err := effectiveReg.GraphRules(); err == nil && ok {
			graphCfg = g
			hasGraph = true
		}
	}

	cadence := config.TagCadenceOnAction
	if hasGraph {
		prof := graphCfg.Tagging.ResolveProfile(tsCfg.Memory.TaxonomyProfile)
		cadence = prof.Cadence
	}
	if cadence != config.TagCadenceOnTurn && warmTurns <= 0 {
		return false, ""
	}

	if hasGraph {
		if rendered, err := graphCfg.Tagging.RenderTurnWarmPrompt(config.TurnWarmPromptData{
			WarmTurns: warmTurns,
			Cadence:   string(cadence),
		}); err == nil && rendered != "" {
			return true, rendered
		}
	}
	return true, ""
}

func (s *CognitionStep) executeConversationalTurn(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	directive flows.FlowDirective,
	spec flows.CognitionSpec,
	rt cognitionRuntime,
) (flows.StepOutcome, error) {
	tsCfg := rt.thinkState.Config()

	targetModelSpec := tsCfg.RoleModelSpec(rt.role)
	if rt.isAsideLane && rt.role != "chat" && strings.TrimSpace(spec.ThinkingOverride) == "" && (targetModelSpec.Thinking == "high" || targetModelSpec.Thinking == "max") {
		targetModelSpec.Thinking = "low"
	}
	targetModelSpec = resolveRoutedAndOverriddenSpec(
		targetModelSpec,
		rt.effectiveRegistry,
		spec.RoutedIntention,
		spec.ModelOverride,
		spec.ThinkingOverride,
	)

	strategyOverride := rt.strategyOverride
	if !rt.isAsideLane &&
		(strategyOverride == thinkstate.BundleStrategyUnspecified || strategyOverride == thinkstate.BundleStrategyAuto) &&
		targetModelSpec.BundleStrategy != thinkstate.BundleStrategyUnspecified &&
		targetModelSpec.BundleStrategy != thinkstate.BundleStrategyAuto {
		strategyOverride = targetModelSpec.BundleStrategy
	}

	if execCtx.Emitter != nil {
		channel := "manager"
		if rt.isAsideLane {
			channel = "aside"
		}
		execCtx.Emitter.Emit(channel, telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "log",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Initializing workspace turn (%s)...", rt.role),
		})
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "assembling context bundle",
			"role", rt.role,
			"intention", targetModelSpec.Intention,
			"strategy_override", strategyOverride,
			"router_mode", spec.RouterMode,
			"think_state", rt.activeThinkState,
			"branch", rt.activeBranch,
			"aside", rt.isAsideLane,
		)
	}

	thinkBundle, graphData, err := s.bundleAssembler.AssembleForRoleAndStrategyWithRegistry(
		ctx,
		execCtx.ParentAddress,
		uuid.Nil(),
		execCtx.CatalystID,
		rt.role,
		strategyOverride,
		rt.activeThinkState,
		rt.thinkState,
		rt.effectiveRegistry,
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

	var tagState thinkgraph.BranchTagState
	if graphData != nil {
		tagState = graphData.TagState
	}
	turnTaggingActive := false
	if !rt.isAsideLane && spec.AllowTools && len(thinkBundle.ContextSources) == 0 {
		if _, hasCoord := s.session.(GraphTagCoordinator); hasCoord {
			var warmNote string
			turnTaggingActive, warmNote = resolveTurnTaggingActivation(rt.effectiveRegistry, tsCfg, tagState)
			if turnTaggingActive && warmNote != "" {
				appendContextDigestToTail(&thinkBundle.Trajectory, warmNote)
			}
		}
	}

	turnID := execCtx.TurnID
	if turnID == uuid.Nil() || len(execCtx.State.StepHistory) > 0 {
		turnID = uuid.NewV7()
	}

	var droppedDigests []uuid.UUID
	var droppedNodes []uuid.UUID
	var droppedFiles []string
	if rt.effectiveGatekeeper != nil {
		previewTitle := "Manager Turn Context Preview"
		if rt.isAsideLane {
			previewTitle = "Aside Turn Context Preview"
		} else if rt.role == "chat" {
			previewTitle = "Chat Turn Context Preview"
		}
		turnContext := gate.ProjectTurnContext(
			execCtx.ParentAddress.ProjectID,
			execCtx.ParentAddress.ChatID,
			turnID,
			gate.ContextStageManager,
			&thinkBundle,
			graphData.Focus,
		)
		turnContext.PreviewMarkdown = gate.FormatBundlePreviewMarkdown(previewTitle, &thinkBundle)

		var approved bool
		approved, droppedDigests, droppedNodes, droppedFiles = gate.ApplyContextGateWithDigests(
			rt.effectiveGatekeeper,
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
		toolRegistry = s.buildConversationalTools(execCtx, rt, thinkBundle, tagState, turnTaggingActive)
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
		Role:             rt.role,
		Intention:        targetModelSpec.Intention,
		ModelFamily:      targetModelSpec.Family,
		Model:            targetModelSpec.Name,
		Thinking:         targetModelSpec.Thinking,
		ContextStrategy:  thinkBundle.ContextStrategy,
		RouterMode:       spec.RouterMode,
		RoutingReason:    spec.RoutingReason,
		CacheAffinityHit: spec.CacheAffinityHit,
		ThinkState:       rt.activeThinkState,
		ConfigScope:      string(rt.prov.Scope),
		ConfigRawYAML:    rt.prov.RawYAML,
		DigestionHorizon: tagState.DigestionHorizonEvent,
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
	sig, err := s.turnExecutor.Execute(recipeCtx, execCtx.ParentAddress, turnID, parentID, targetModelSpec, spec.AnticipateResponse, rt.thinkState, thinkBundle, toolRegistry, mux, rt.effectiveGatekeeper, execCtx.Emitter)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	return s.formatConversationalOutcome(ctx, execCtx, directive, rt, turnID, mux, sig), nil
}

func (s *CognitionStep) buildConversationalTools(
	execCtx *flows.ExecutionContext,
	rt cognitionRuntime,
	thinkBundle cognition.ThinkBundle,
	tagState thinkgraph.BranchTagState,
	turnTaggingActive bool,
) *tools.Registry {
	reg := tools.NewRegistry()
	tsCfg := rt.thinkState.Config()

	allConfigs := rt.effectiveRegistry.GetAllThinkStates()
	validStates := make([]string, 0, len(allConfigs))
	scaffoldStates := make([]string, 0, len(allConfigs))
	for k := range allConfigs {
		validStates = append(validStates, k)
		if k != "intake" {
			scaffoldStates = append(scaffoldStates, k)
		}
	}
	sort.Strings(validStates)
	sort.Strings(scaffoldStates)

	if tsCfg.EffectiveInspectWorkspaceTools(rt.role).Description != "" &&
		s.workspaceService != nil && s.bundleAssembler != nil && s.turnExecutor != nil {
		scout := &workspaceScout{
			logger:          s.logger,
			session:         s.session,
			baseRegistry:    s.registry,
			effectiveReg:    rt.effectiveRegistry,
			service:         s.workspaceService,
			bundleAssembler: s.bundleAssembler,
			turnExecutor:    s.turnExecutor,
			catalystNodeID:  thinkBundle.Trajectory.Catalyst.ID,
		}
		reg.Register(tools.NewInspectWorkspaceTool(scout, validStates))
	}

	if tsCfg.EffectiveQueryLensTools(rt.role).Description != "" {
		reg.Register(tools.NewQueryLensTool(s.workspaceService))
	}

	if rt.isAsideLane {
		return reg
	}

	if turnTaggingActive {
		if tagCoord, ok := s.session.(GraphTagCoordinator); ok {
			reg.Register(tools.NewUpdateFocusTagsTool(
				tagState.PinnedTags,
				func(toolCtx context.Context, addr *thinkgraph.ChatAddress, update tools.FocusTagsUpdate) error {
					return tagCoord.ApplyWarmFocusUpdate(toolCtx, addr, update, s.sink)
				},
			))
		}
	}

	if tsCfg.EffectiveCreateDigestTools(rt.role).Description != "" && s.digestCommitter != nil {
		reg.Register(tools.NewCreateDigestTool(s.digestCommitter))
	}

	if rt.role == "chat" {
		reg.Register(tools.NewEscalateToArchitectTool())
		return reg
	}

	parentAddr := execCtx.ParentAddress
	specProvider := func(toolCtx context.Context, targetState string) thinkspace.ScaffoldSpec {
		return s.buildScaffoldSpec(toolCtx, rt.effectiveRegistry, parentAddr, targetState)
	}
	if len(scaffoldStates) > 0 {
		reg.Register(tools.NewScaffoldThinkStateTool(scaffoldStates, specProvider))
	}

	if pcCfg := tsCfg.Roles.Manager.Tools.ProposeChange; pcCfg.Description != "" {
		var needsScaffold tools.ToolchainScaffoldChecker
		if provisioner, hasProv := s.session.(ToolchainProvisioner); hasProv {
			needsScaffold = func(targetState string) bool {
				return provisioner.NeedsToolchainScaffold(parentAddr, targetState)
			}
		}
		proposeTool := tools.NewProposeChangeToolWithStates(scaffoldStates).
			WithMaxAgents(pcCfg.MaxAgents).
			WithToolchainGate(rt.activeThinkState, needsScaffold, specProvider)
		reg.Register(proposeTool)
	}

	if rt.allowGuidedEpic && tsCfg.Roles.Manager.Tools.ProposeGuidedEpic.Description != "" {
		reg.Register(tools.NewProposeGuidedEpicTool())
	}
	if rt.allowAgenticEpic && tsCfg.Roles.Manager.Tools.ProposeEpic.Description != "" {
		reg.Register(tools.NewProposeEpicTool())
	}

	return reg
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
		return s.executeMilestoneReceipt(ctx, execCtx, directive, spec)
	}

	rt, err := s.resolveRuntime(execCtx, role, strategyOverride)
	if err != nil {
		return flows.StepOutcome{}, err
	}

	if rt.role == "milestone_summary" && spec.TargetSubGraph != "flow" {
		return s.executeMilestoneSummary(ctx, execCtx, directive, spec, rt)
	}

	if spec.TargetSubGraph == "flow" || !isParentConversationalRole(rt.role) {
		return s.executeSubGraphRole(ctx, execCtx, directive, spec, rt)
	}

	return s.executeConversationalTurn(ctx, execCtx, directive, spec, rt)
}

func (s *CognitionStep) executeMilestoneReceipt(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	directive flows.FlowDirective,
	spec flows.CognitionSpec,
) (flows.StepOutcome, error) {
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

func (s *CognitionStep) executeMilestoneSummary(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	directive flows.FlowDirective,
	spec flows.CognitionSpec,
	rt cognitionRuntime,
) (flows.StepOutcome, error) {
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
		ThinkStateName: rt.activeThinkState,
		Space:          rt.thinkState,
		Provenance:     rt.prov,
		ContextDigest:  spec.ContextDigest,
		Prompt:         spec.Prompt,
		Sink:           s.sink,
		Gatekeeper:     rt.effectiveGatekeeper,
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

func (s *CognitionStep) formatConversationalOutcome(
	ctx context.Context,
	execCtx *flows.ExecutionContext,
	directive flows.FlowDirective,
	rt cognitionRuntime,
	turnID uuid.UUID,
	mux *turn.StreamMultiplexer,
	sig signals.EngineSignal,
) flows.StepOutcome {
	if _, isTerminal := sig.(*signals.SignalTerminal); isTerminal {
		if s.digestion != nil && !rt.isAsideLane {
			s.digestion.EvaluateAndTrigger(ctx, execCtx.ParentAddress, rt.thinkState.Config().Memory)
		}
		return flows.StepOutcome{
			StepID: directive.StepID,
			Text:   mux.Text(),
			NodeID: turnID,
		}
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
		}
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
		}
	case *signals.SignalDispatchFlow:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        yielded.Intention,
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: "dispatch_flow",
			YieldedData: yielded,
		}
	default:
		return flows.StepOutcome{
			StepID:      directive.StepID,
			Text:        mux.Text(),
			NodeID:      turnID,
			ToolYielded: true,
			YieldedKind: fmt.Sprintf("%T", sig),
			YieldedData: sig,
		}
	}
}