package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"text/template"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const maxFallbackRecentDigests = 3

type WorkspaceFSResolver func(projectID string) workbench.WorkspaceFS
type RepoMountsResolver func(projectID string) []workbench.RepoMount
type RootThinkStatesResolver func(projectID string) []string
type HeadSHAResolver func(ctx context.Context, projectID string) string

// ContextSourceResolver unpacks bang-attached ContextSources into standard WorkbenchItems
// and separates any unclaimed external web URLs.
type ContextSourceResolver interface {
	ResolveSources(ctx context.Context, sources []cognition.ContextSource) (
		items []cognition.WorkbenchItem,
		remainingWebSources []cognition.ContextSource,
		hasExternalAttribution bool,
		err error,
	)
}

func ResolveEffectiveRegistry(base *config.Registry, svc *thinkspace.Service, addr *thinkgraph.ChatAddress) *config.Registry {
	if base == nil || svc == nil || addr == nil {
		return base
	}
	resolved, err := base.ResolveForChat(svc.WorkspaceRoot(), addr.ProjectID, addr.ChatID)
	if err != nil || resolved == nil {
		return base
	}
	return resolved
}

type BundleAssembler struct {
	logger             *slog.Logger
	graphRepo          thinkgraph.GraphRepository
	projecter          *thinkgraph.ContextProjecter
	registry           *config.Registry
	workspaceRoot      string
	activeRootID       string
	fsResolver         WorkspaceFSResolver
	reposResolver      RepoMountsResolver
	rootStatesResolver RootThinkStatesResolver
	headResolver       HeadSHAResolver
	virtualRegistry    *workbench.VirtualRegistry
	sourceResolver     ContextSourceResolver

	cacheMu      sync.RWMutex
	mapbookCache map[string]map[string]string
}

func NewBundleAssembler(
	logger *slog.Logger,
	graphRepo thinkgraph.GraphRepository,
	projecter *thinkgraph.ContextProjecter,
	registry *config.Registry,
	workspaceRoot string,
) *BundleAssembler {
	return NewBundleAssemblerWithWorkspaceFS(logger, graphRepo, projecter, registry, workspaceRoot, nil)
}

func NewBundleAssemblerWithWorkspaceFS(
	logger *slog.Logger,
	graphRepo thinkgraph.GraphRepository,
	projecter *thinkgraph.ContextProjecter,
	registry *config.Registry,
	workspaceRoot string,
	fsResolver WorkspaceFSResolver,
) *BundleAssembler {
	if projecter == nil {
		projecter = thinkgraph.NewContextProjecter()
	}
	return &BundleAssembler{
		logger:        logger,
		graphRepo:     graphRepo,
		projecter:     projecter,
		registry:      registry,
		workspaceRoot: workspaceRoot,
		activeRootID:  thinkspace.DefaultSourceRootID,
		fsResolver:    fsResolver,
		mapbookCache:  make(map[string]map[string]string),
	}
}

// ProjectGraphData computes volatile post-horizon Timeline nodes, active Digests, and AttentionFocus
// purely from GraphRepository without generating a ThinkBundle, reading WorkspaceFS, or walking Mapbooks.
// Note: unlike Assemble (which pops the tail/catalyst node into Trajectory.Catalyst), ProjectGraphData
// retains the full volatile post-horizon Timeline while computing identical Focus and active Digests.
func (a *BundleAssembler) ProjectGraphData(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	focusDepth int,
) (*thinkgraph.GraphData, error) {
	if a == nil || a.graphRepo == nil {
		if a != nil && a.logger != nil {
			a.logger.ErrorContext(ctx, "cannot project graph data: graph repository is nil")
		}
		return nil, fmt.Errorf("graph repository is nil")
	}

	effectiveDepth := focusDepth
	if effectiveDepth <= 0 {
		effectiveDepth = 3
	}

	strategySpec := thinkstate.DefaultBundleStrategySpec(thinkstate.BundleStrategyLong)
	volatileEvents, activeDigests, _, focus, err := a.projectGraphDataInternal(
		ctx,
		chat,
		digestionHorizon,
		"",
		effectiveDepth,
		strategySpec,
	)
	if err != nil {
		return nil, err
	}

	return &thinkgraph.GraphData{
		Timeline: volatileEvents,
		Digests:  activeDigests,
		Focus:    focus,
	}, nil
}

func (a *BundleAssembler) projectGraphDataInternal(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	startCursor string,
	focusDepth int,
	strategySpec thinkstate.BundleStrategySpec,
) ([]thinkgraph.Node, []thinkgraph.DigestMeta, []thinkgraph.SpaceContext, thinkgraph.AttentionFocus, error) {
	maxVolatileCap := strategySpec.MaxVolatileEvents
	if maxVolatileCap <= 0 {
		maxVolatileCap = 50
	}

	volatileEvents, primaryTags, relatedTags, err := a.gatherTimelineFrom(
		ctx,
		chat,
		digestionHorizon,
		focusDepth,
		maxVolatileCap,
		startCursor,
	)
	if err != nil {
		return nil, nil, nil, thinkgraph.AttentionFocus{}, fmt.Errorf("gathering timeline: %w", err)
	}

	allDigests, err := a.graphRepo.GetDigests(ctx, chat)
	if err != nil {
		return nil, nil, nil, thinkgraph.AttentionFocus{}, fmt.Errorf("fetching digests: %w", err)
	}

	allSpaceContexts, err := a.graphRepo.GetSpaceContexts(ctx, chat)
	if err != nil {
		return nil, nil, nil, thinkgraph.AttentionFocus{}, fmt.Errorf("fetching space contexts: %w", err)
	}

	if strategySpec.LensStability != thinkstate.LensStabilityStrictTurn {
		seedFocusFromRecentDigests(allDigests, primaryTags, relatedTags)
	}

	activeDigests, dormantLenses := selectActiveDigestsForStrategy(
		allDigests,
		primaryTags,
		relatedTags,
		strategySpec,
	)
	activeContexts := filterActiveContexts(allSpaceContexts, primaryTags, relatedTags)

	focus := thinkgraph.AttentionFocus{
		PrimaryFocus:   mapKeys(primaryTags),
		RelatedContext: mapKeys(relatedTags),
		DormantLenses:  dormantLenses,
	}

	return volatileEvents, activeDigests, activeContexts, focus, nil
}

func (a *BundleAssembler) assembleInternal(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	startCursor string,
	role string,
	strategyOverride thinkstate.BundleStrategy,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	if a.graphRepo == nil {
		if a.logger != nil {
			a.logger.ErrorContext(ctx, "cannot assemble bundle: graph repository is nil")
		}
		return cognition.ThinkBundle{}, nil, fmt.Errorf("graph repository is nil")
	}

	strategySpec := a.resolveStrategySpec(chat, role, strategyOverride, thinkState)

	focusDepth := 3
	if thinkState != nil && thinkState.Config().Memory.FocusDepth > 0 {
		focusDepth = thinkState.Config().Memory.FocusDepth
	}
	if strategySpec.LensStability == thinkstate.LensStabilityStrictTurn {
		focusDepth = 1
	}

	volatileEvents, activeDigests, activeContexts, focus, err := a.projectGraphDataInternal(
		ctx,
		chat,
		digestionHorizon,
		startCursor,
		focusDepth,
		strategySpec,
	)
	if err != nil {
		return cognition.ThinkBundle{}, nil, err
	}

	manifest := thinkgraph.NewChatManifest()
	for _, d := range activeDigests {
		manifest.Digests[d.ID] = d
	}
	for _, sc := range activeContexts {
		manifest.SpaceContexts[sc.ID] = sc
	}

	var catalystNode *thinkgraph.Node
	if catalystID != uuid.Nil() {
		nodes, getErr := a.graphRepo.GetNodes(ctx, chat, []string{catalystID.String()})
		if getErr != nil {
			return cognition.ThinkBundle{}, nil, fmt.Errorf("fetching catalyst node %s: %w", catalystID, getErr)
		}
		if len(nodes) > 0 {
			catalystNode = &nodes[0]
		}
	} else if len(volatileEvents) > 0 {
		last := volatileEvents[len(volatileEvents)-1]
		catalystNode = &last
	}

	var filteredTimeline []thinkgraph.Node
	for _, ev := range volatileEvents {
		if catalystNode == nil || ev.ID != catalystNode.ID {
			filteredTimeline = append(filteredTimeline, ev)
		}
	}
	volatileEvents = filteredTimeline

	graphData := &thinkgraph.GraphData{
		Timeline: volatileEvents,
		Digests:  activeDigests,
		Focus:    focus,
	}

	if thinkState == nil {
		return cognition.ThinkBundle{}, graphData, nil
	}

	reg := effectiveRegistry
	if reg == nil {
		reg = a.registry
	}

	wsFS := a.resolveWorkspaceFS(chat.ProjectID)
	stringMaps, mbErr := a.generatePolyglotParentMapbook(
		ctx,
		chat.ProjectID,
		wsFS,
		activeThinkState,
		thinkState,
		strategySpec.Mapbook,
		reg,
	)
	if mbErr != nil {
		return cognition.ThinkBundle{}, nil, fmt.Errorf("generating mapbook layers: %w", mbErr)
	}

	trajectoryRequest := thinkgraph.ContextRequest{
		Manifest:        manifest,
		RecentEvents:    volatileEvents,
		Catalyst:        catalystNode,
		Focus:           focus,
		MaxWorkingTurns: strategySpec.MaxWorkingTurns,
	}

	trajectory, err := a.projecter.Build(ctx, trajectoryRequest)
	if err != nil {
		return cognition.ThinkBundle{}, nil, fmt.Errorf("assembling trajectory: %w", err)
	}

	rawSystemPrompt := thinkState.Config().RoleSystemPrompt(role)
	var availableSummary string
	var tsRules config.ThinkStatesRulesConfig
	var hasTSRules bool
	if reg != nil {
		availableSummary = reg.AvailableThinkStatesSummary()
		var rulesErr error
		tsRules, hasTSRules, rulesErr = reg.ThinkStatesRules()
		if rulesErr != nil {
			return cognition.ThinkBundle{}, nil, fmt.Errorf("loading thinkstates rules: %w", rulesErr)
		}
	}

	formattedPersona, fmtErr := formatPersona(
		rawSystemPrompt,
		availableSummary,
		activeThinkState,
		a.activeRootID,
		tsRules,
		hasTSRules,
	)
	if fmtErr != nil {
		return cognition.ThinkBundle{}, nil, fmt.Errorf("formatting persona prompt: %w", fmtErr)
	}

	finalSystemPrompt := applyStrategyPreamble(
		strategySpec.Preamble,
		formattedPersona,
	)

	rawSources := extractContextSourcesFromNode(catalystNode)
	resolvedItems, remainingSources, hasVirtualAttribution, srcErr := a.partitionAndResolveContextSources(ctx, rawSources)
	if srcErr != nil {
		return cognition.ThinkBundle{}, nil, fmt.Errorf("resolving context sources: %w", srcErr)
	}
	if hasVirtualAttribution && hasTSRules {
		citRule, citErr := tsRules.RenderCitationRule(buildPersonaTemplateData(
			availableSummary,
			activeThinkState,
			a.activeRootID,
			tsRules.NoThinkStatesFallback,
		))
		if citErr != nil {
			return cognition.ThinkBundle{}, nil, fmt.Errorf("rendering citation rule: %w", citErr)
		}
		if citRule != "" {
			finalSystemPrompt += "\n" + citRule
		}
	}

	workbenchItems := make([]cognition.WorkbenchItem, 0, len(resolvedItems))
	workbenchItems = append(workbenchItems, resolvedItems...)

	outBundle := cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: finalSystemPrompt},
		Mapbook:         cognition.Mapbook{Maps: stringMaps},
		Trajectory:      trajectory,
		Workbench:       workbenchItems,
		ContextSources:  remainingSources,
		ActiveTags:      focus.PrimaryFocus,
		ContextStrategy: string(strategySpec.Strategy),
	}

	if strategySpec.EnrichWorkbench {
		if err := thinkState.EnrichBundle(ctx, &outBundle, focus, wsFS); err != nil {
			return cognition.ThinkBundle{}, nil, fmt.Errorf("enriching bundle: %w", err)
		}
	}

	return outBundle, graphData, nil
}

func (a *BundleAssembler) SetRepoMountsResolver(resolver RepoMountsResolver) {
	if a != nil {
		a.reposResolver = resolver
	}
}

// SetRootThinkStatesResolver configures the ThinkStates active on the session's bound SourceRoot
// so monorepo roots (e.g. ["golang", "typescript"]) receive combined polyglot Mapbook layers
// without leaking sibling SourceRoots into this chat's Mapbook.
func (a *BundleAssembler) SetRootThinkStatesResolver(resolver RootThinkStatesResolver) {
	if a != nil {
		a.rootStatesResolver = resolver
	}
}

func (a *BundleAssembler) SetHeadResolver(resolver HeadSHAResolver) {
	if a != nil {
		a.headResolver = resolver
	}
}

func (a *BundleAssembler) SetVirtualRegistry(reg *workbench.VirtualRegistry) {
	if a != nil {
		a.virtualRegistry = reg
	}
}

func (a *BundleAssembler) SetSourceResolver(resolver ContextSourceResolver) {
	if a != nil {
		a.sourceResolver = resolver
	}
}

func (a *BundleAssembler) SetActiveSourceRoot(rootID string) {
	if a != nil {
		a.activeRootID = thinkspace.NormalizeSourceRootID(rootID)
	}
}

func (a *BundleAssembler) resolveWorkspaceFS(projectID string) workbench.WorkspaceFS {
	if a != nil && a.fsResolver != nil {
		if resolved := a.fsResolver(projectID); resolved != nil {
			return resolved
		}
	}
	if a == nil || a.workspaceRoot == "" || projectID == "" {
		return workbench.New("")
	}
	rootID := thinkspace.NormalizeSourceRootID(a.activeRootID)
	return workbench.New(filepath.Join(a.workspaceRoot, projectID, thinkspace.WorkbenchLocation, rootID))
}

func (a *BundleAssembler) currentHeadKey(ctx context.Context, projectID string, wsFS workbench.WorkspaceFS) string {
	if a != nil && a.headResolver != nil {
		if sha := strings.TrimSpace(a.headResolver(ctx, projectID)); sha != "" {
			return sha
		}
	}
	if hi, ok := wsFS.(workbench.HeadInspector); ok {
		if sha, err := hi.Head(ctx); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha)
		}
	}
	return ""
}

func (a *BundleAssembler) lookupCachedMapbook(cacheKey string) (map[string]string, bool) {
	if a == nil || cacheKey == "" {
		return nil, false
	}
	a.cacheMu.RLock()
	cached, ok := a.mapbookCache[cacheKey]
	a.cacheMu.RUnlock()
	if !ok {
		return nil, false
	}
	return maps.Clone(cached), true
}

func (a *BundleAssembler) storeCachedMapbook(cacheKey string, layers map[string]string) {
	if a == nil || cacheKey == "" || len(layers) == 0 {
		return
	}
	a.cacheMu.Lock()
	if a.mapbookCache == nil {
		a.mapbookCache = make(map[string]map[string]string)
	}
	a.mapbookCache[cacheKey] = maps.Clone(layers)
	a.cacheMu.Unlock()
}

func (a *BundleAssembler) generatePolyglotParentMapbook(
	ctx context.Context,
	projectID string,
	wsFS workbench.WorkspaceFS,
	activeThinkState string,
	primary thinkstate.ThinkState,
	tier thinkstate.MapbookTier,
	reg *config.Registry,
) (map[string]string, error) {
	normTier := thinkstate.NormalizeMapbookTier(tier)
	if normTier == thinkstate.MapbookTierNone {
		return map[string]string{}, nil
	}
	if normTier == thinkstate.MapbookTierUnspecified {
		normTier = thinkstate.MapbookTierFull
	}

	var rootStates []string
	var mountSummary []string
	var stateKeyBuilder strings.Builder

	if a != nil && a.rootStatesResolver != nil {
		for _, rawTS := range a.rootStatesResolver(projectID) {
			trimmed := strings.TrimSpace(rawTS)
			if trimmed != "" && trimmed != "intake" {
				rootStates = append(rootStates, trimmed)
				fmt.Fprintf(&stateKeyBuilder, "|%s", trimmed)
			}
		}
	} else if a != nil && a.reposResolver != nil {
		for _, m := range a.reposResolver(projectID) {
			tsName := strings.TrimSpace(m.ThinkState)
			if m.Name != "" && tsName != "" {
				mountSummary = append(mountSummary, fmt.Sprintf("%s/ -> %s", m.Name, tsName))
			}
			if tsName != "" {
				rootStates = append(rootStates, tsName)
			}
			fmt.Fprintf(&stateKeyBuilder, "|%s:%s", strings.TrimSpace(m.Name), tsName)
		}
	}

	var cacheKey string
	if headSHA := a.currentHeadKey(ctx, projectID, wsFS); headSHA != "" {
		cacheKey = fmt.Sprintf("parent|%s|%s|%s|%s%s", projectID, strings.TrimSpace(activeThinkState), normTier, headSHA, stateKeyBuilder.String())
		if cached, ok := a.lookupCachedMapbook(cacheKey); ok {
			return cached, nil
		}
	}

	stringMaps := make(map[string]string)
	if primary != nil && primary.Mapbook() != nil {
		rawMapbook, mbErr := thinkstate.GenerateMapbookLayers(ctx, primary.Mapbook(), wsFS, normTier)
		if mbErr != nil {
			return nil, mbErr
		}
		for k, v := range rawMapbook {
			stringMaps[string(k)] = v
		}
	}

	if a == nil || len(rootStates) == 0 || reg == nil {
		a.storeCachedMapbook(cacheKey, stringMaps)
		return stringMaps, nil
	}

	activeTrimmed := strings.TrimSpace(activeThinkState)
	seenStates := map[string]bool{
		activeTrimmed: true,
	}
	var polyglotDomains []string
	if activeTrimmed != "" && activeTrimmed != "intake" {
		polyglotDomains = append(polyglotDomains, activeTrimmed)
	}

	for _, tsName := range rootStates {
		if tsName == "" || seenStates[tsName] {
			continue
		}
		seenStates[tsName] = true
		polyglotDomains = append(polyglotDomains, tsName)

		siblingTS, ok := reg.GetThinkState(tsName)
		if !ok || siblingTS == nil || siblingTS.Mapbook() == nil {
			continue
		}
		siblingLayers, err := thinkstate.GenerateMapbookLayers(ctx, siblingTS.Mapbook(), wsFS, normTier)
		if err != nil {
			if a.logger != nil {
				a.logger.WarnContext(ctx, "skipping sibling thinkstate mapbook in polyglot root", "think_state", tsName, "error", err)
			}
			continue
		}
		for k, v := range siblingLayers {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				continue
			}
			key := string(k)
			header := fmt.Sprintf("[%s]", tsName)
			if existing := strings.TrimSpace(stringMaps[key]); existing != "" {
				stringMaps[key] = fmt.Sprintf("%s\n\n%s\n%s", existing, header, trimmed)
			} else {
				stringMaps[key] = fmt.Sprintf("%s\n%s", header, trimmed)
			}
		}
	}

	if len(mountSummary) > 1 {
		polyglotNote := fmt.Sprintf("Polyglot Domain Boundaries: [%s]. Never mix multiple ThinkStates inside a single WorkPackage or sub-agent task.", strings.Join(mountSummary, ", "))
		if existing := strings.TrimSpace(stringMaps[string(thinkstate.LayerConceptual)]); existing != "" {
			stringMaps[string(thinkstate.LayerConceptual)] = existing + "\n" + polyglotNote
		} else {
			stringMaps[string(thinkstate.LayerConceptual)] = polyglotNote
		}
	} else if len(polyglotDomains) > 1 {
		polyglotNote := fmt.Sprintf("Polyglot Monorepo ThinkStates on this SourceRoot: [%s]. Never mix multiple ThinkStates inside a single WorkPackage or sub-agent task.", strings.Join(polyglotDomains, ", "))
		if existing := strings.TrimSpace(stringMaps[string(thinkstate.LayerConceptual)]); existing != "" {
			stringMaps[string(thinkstate.LayerConceptual)] = existing + "\n" + polyglotNote
		} else {
			stringMaps[string(thinkstate.LayerConceptual)] = polyglotNote
		}
	}

	a.storeCachedMapbook(cacheKey, stringMaps)
	return stringMaps, nil
}

func (a *BundleAssembler) Assemble(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.AssembleWithRegistry(ctx, chat, digestionHorizon, catalystID, activeThinkState, thinkState, a.registry)
}

func (a *BundleAssembler) AssembleWithRegistry(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.assembleInternal(ctx, chat, digestionHorizon, catalystID, "", "manager", thinkstate.BundleStrategyAuto, activeThinkState, thinkState, effectiveRegistry)
}

func (a *BundleAssembler) AssembleForRoleWithRegistry(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	role string,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.assembleInternal(ctx, chat, digestionHorizon, catalystID, "", role, thinkstate.BundleStrategyAuto, activeThinkState, thinkState, effectiveRegistry)
}

// AssembleForRoleAndStrategyWithRegistry assembles a ThinkBundle for role while honoring an optional
// per-turn BundleStrategy override ("auto", "short", "medium", or "long").
func (a *BundleAssembler) AssembleForRoleAndStrategyWithRegistry(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	role string,
	strategyOverride thinkstate.BundleStrategy,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.assembleInternal(ctx, chat, digestionHorizon, catalystID, "", role, strategyOverride, activeThinkState, thinkState, effectiveRegistry)
}

func (a *BundleAssembler) AssembleAsNowAtCatalyst(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	startCursor string,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.AssembleAsNowAtCatalystWithStrategy(
		ctx,
		chat,
		digestionHorizon,
		catalystID,
		startCursor,
		"manager",
		thinkstate.BundleStrategyAuto,
		activeThinkState,
		thinkState,
		effectiveRegistry,
	)
}

// AssembleAsNowAtCatalystWithStrategy simulates the live ThinkBundle at catalystID using the
// historical recipe's role and ContextStrategy so counterfactual deltas compare matching tiers.
func (a *BundleAssembler) AssembleAsNowAtCatalystWithStrategy(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	catalystID uuid.UUID,
	startCursor string,
	role string,
	strategyOverride thinkstate.BundleStrategy,
	activeThinkState string,
	thinkState thinkstate.ThinkState,
	effectiveRegistry *config.Registry,
) (cognition.ThinkBundle, *thinkgraph.GraphData, error) {
	return a.assembleInternal(ctx, chat, digestionHorizon, catalystID, startCursor, role, strategyOverride, activeThinkState, thinkState, effectiveRegistry)
}

func extractContextSourcesFromNode(node *thinkgraph.Node) []cognition.ContextSource {
	if node == nil || len(node.Metadata) == 0 {
		return nil
	}
	raw := strings.TrimSpace(node.Metadata["context_sources"])
	if raw == "" {
		return nil
	}
	var sources []cognition.ContextSource
	if err := json.Unmarshal([]byte(raw), &sources); err != nil {
		return nil
	}
	for i := range sources {
		sources[i].URL = strings.TrimSpace(sources[i].URL)
		sources[i].RetrievalURL = strings.TrimSpace(sources[i].RetrievalURL)
		if sources[i].RetrievalURL == "" {
			sources[i].RetrievalURL = sources[i].URL
		}
	}
	return sources
}

func (a *BundleAssembler) partitionAndResolveContextSources(
	ctx context.Context,
	sources []cognition.ContextSource,
) (virtualItems []cognition.WorkbenchItem, remainingWebSources []cognition.ContextSource, hasVirtualAttribution bool, err error) {
	if len(sources) == 0 || a == nil {
		return nil, sources, false, nil
	}
	if a.sourceResolver != nil {
		return a.sourceResolver.ResolveSources(ctx, sources)
	}
	if a.virtualRegistry == nil {
		return nil, sources, false, nil
	}

	seenVirtual := make(map[string]bool)
	for _, src := range sources {
		rawTarget := strings.TrimSpace(src.URL)
		if rawTarget == "" {
			rawTarget = strings.TrimSpace(src.RetrievalURL)
		}
		if rawTarget == "" {
			continue
		}

		item, matched, resolveErr := a.virtualRegistry.ReadOrFailureStub(
			ctx,
			src.Kind,
			rawTarget,
			src.Title,
			workbench.VirtualReadOptions{},
		)
		if resolveErr != nil {
			return nil, nil, false, resolveErr
		}
		if !matched {
			remainingWebSources = append(remainingWebSources, src)
			continue
		}

		if seenVirtual[item.URI] {
			continue
		}
		seenVirtual[item.URI] = true

		if item.SourceURL != "" && item.Status == workbench.VirtualStatusOK {
			hasVirtualAttribution = true
		}

		tok := item.TokenCount
		if tok <= 0 && item.Content != "" {
			tok = cognition.EstimateTextTokens(item.Content)
		}

		virtualItems = append(virtualItems, cognition.WorkbenchItem{
			Path:       item.URI,
			Content:    item.Content,
			TokenCount: tok,
		})
	}
	return virtualItems, remainingWebSources, hasVirtualAttribution, nil
}

func (a *BundleAssembler) resolveStrategySpec(
	chat *thinkgraph.ChatAddress,
	role string,
	strategyOverride thinkstate.BundleStrategy,
	thinkState thinkstate.ThinkState,
) thinkstate.BundleStrategySpec {
	isAside := chat != nil && thinkgraph.IsAsideSubGraph(chat.SubGraph.Name)
	if thinkState != nil {
		return thinkState.Config().ResolveBundleStrategySpec(role, isAside, strategyOverride)
	}
	effective := thinkstate.ResolveEffectiveStrategy(role, isAside, thinkstate.BundleStrategyUnspecified, strategyOverride)
	return thinkstate.DefaultBundleStrategySpec(effective)
}

func applyStrategyPreamble(preamble string, persona string) string {
	trimmedPreamble := strings.TrimSpace(preamble)
	if trimmedPreamble == "" {
		return persona
	}
	if strings.HasPrefix(persona, trimmedPreamble) {
		return persona
	}
	if persona == "" {
		return trimmedPreamble
	}
	return trimmedPreamble + "\n\n" + persona
}

func (a *BundleAssembler) AssembleWorkerBundle(
	ctx context.Context,
	projectID string,
	space thinkstate.ThinkState,
	baseAgentRules string,
	contextDigest string,
	instruction string,
	workbenchItems []cognition.WorkbenchItem,
) cognition.ThinkBundle {
	wsFS := a.resolveWorkspaceFS(projectID)
	stringMaps := make(map[string]string)

	workerTier := thinkstate.MapbookTierCompact
	if space != nil {
		tsCfg := space.Config()
		workerStrategy := tsCfg.ResolveBundleStrategySpec("worker", false, thinkstate.BundleStrategyAuto)
		if workerStrategy.Mapbook == thinkstate.MapbookTierFull {
			workerTier = thinkstate.MapbookTierFull
		}
	}

	if space != nil && space.Mapbook() != nil {
		tsName := strings.TrimSpace(space.Config().Name)
		var workerCacheKey string
		if headSHA := a.currentHeadKey(ctx, projectID, wsFS); headSHA != "" && tsName != "" {
			workerCacheKey = fmt.Sprintf("worker|%s|%s|%s|%s", projectID, tsName, workerTier, headSHA)
		}
		if cached, ok := a.lookupCachedMapbook(workerCacheKey); ok {
			stringMaps = cached
		} else {
			rawMapbook, err := thinkstate.GenerateMapbookLayers(ctx, space.Mapbook(), wsFS, workerTier)
			if err != nil {
				if a.logger != nil {
					a.logger.WarnContext(ctx, "failed to generate mapbook layers", "error", err)
				}
			} else {
				for k, v := range rawMapbook {
					stringMaps[string(k)] = v
				}
				a.storeCachedMapbook(workerCacheKey, stringMaps)
			}
		}
	}

	formattingConstraints := ""
	if space != nil {
		workerModel := strings.TrimSpace(space.Config().Roles.Worker.Model)
		if patcher := thinkstate.ResolvePatcher(space, workerModel); patcher != nil {
			formattingConstraints = patcher.SystemInstructions()
		}
	}

	// Place per-task contextDigest into RecalledMemory (tail envelope) rather than StableMemory
	// so parallel wave workers and retry attempts share an identical SystemInstruction prefix.
	var recalledMemory []string
	var longTermMemory []string
	if contextDigest != "" {
		recalledMemory = []string{contextDigest}
		longTermMemory = []string{contextDigest}
	}

	return cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona:               baseAgentRules,
			FormattingConstraints: formattingConstraints,
		},
		Mapbook: cognition.Mapbook{Maps: stringMaps},
		Trajectory: cognition.Trajectory{
			RecalledMemory: recalledMemory,
			LongTermMemory: longTermMemory,
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: instruction,
			},
		},
		Workbench: workbenchItems,
	}
}

func (a *BundleAssembler) gatherTimelineFrom(
	ctx context.Context,
	chatObj *thinkgraph.ChatAddress,
	digestionHorizon uuid.UUID,
	focusDepth int,
	maxVolatileEvents int,
	startCursor string,
) ([]thinkgraph.Node, map[string]bool, map[string]bool, error) {
	if maxVolatileEvents <= 0 {
		maxVolatileEvents = 50
	}
	traversalEngine := thinkgraph.NewTraversalEngine(a.graphRepo)
	var volatileEvents []thinkgraph.Node
	primaryTags := make(map[string]bool)
	relatedTags := make(map[string]bool)
	pastHorizon := false
	volatileCount := 0
	taggedNodeCount := 0

	err := traversalEngine.WalkTimelineReverseFrom(ctx, chatObj, startCursor, func(node thinkgraph.Node) bool {
		if node.ID == digestionHorizon {
			pastHorizon = true
			if node.Metadata["pinned_context"] != "true" {
				return true
			}
		}

		isPinnedContext := node.Metadata["pinned_context"] == "true"
		if node.Metadata["context_compacted"] == "true" && !isPinnedContext {
			return true
		}
		if pastHorizon && !isPinnedContext {
			return true
		}
		if !pastHorizon && volatileCount >= maxVolatileEvents && !isPinnedContext {
			if digestionHorizon == uuid.Nil() {
				pastHorizon = true
				return true
			}
			return true
		}

		volatileEvents = append(volatileEvents, node)
		if !pastHorizon {
			volatileCount++
		}

		var normalizedNodeTags []string
		for _, tag := range node.Tags {
			if norm := strings.ToLower(strings.TrimSpace(tag)); norm != "" {
				normalizedNodeTags = append(normalizedNodeTags, norm)
			}
		}
		if len(normalizedNodeTags) == 0 {
			return true
		}

		if !pastHorizon {
			taggedNodeCount++
		}
		if taggedNodeCount <= focusDepth || isPinnedContext {
			for _, norm := range normalizedNodeTags {
				primaryTags[norm] = true
			}
		} else {
			for _, norm := range normalizedNodeTags {
				if !primaryTags[norm] {
					relatedTags[norm] = true
				}
			}
		}

		return true
	})

	if err != nil {
		return nil, nil, nil, err
	}

	for i, j := 0, len(volatileEvents)-1; i < j; i, j = i+1, j-1 {
		volatileEvents[i], volatileEvents[j] = volatileEvents[j], volatileEvents[i]
	}

	return volatileEvents, primaryTags, relatedTags, nil
}

func seedFocusFromRecentDigests(
	allDigests []thinkgraph.DigestMeta,
	primaryTags map[string]bool,
	relatedTags map[string]bool,
) {
	if len(primaryTags) > 0 || len(relatedTags) > 0 || len(allDigests) == 0 {
		return
	}

	sorted := append([]thinkgraph.DigestMeta(nil), allDigests...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID.String() < sorted[j].ID.String()
	})

	var recentTagged []thinkgraph.DigestMeta
	for i := len(sorted) - 1; i >= 0 && len(recentTagged) < maxFallbackRecentDigests; i-- {
		if !sorted[i].IsSticky && len(sorted[i].Tags) > 0 {
			recentTagged = append(recentTagged, sorted[i])
		}
	}
	if len(recentTagged) == 0 {
		return
	}

	for _, rawTag := range recentTagged[0].Tags {
		if norm := strings.ToLower(strings.TrimSpace(rawTag)); norm != "" {
			primaryTags[norm] = true
		}
	}
	for _, older := range recentTagged[1:] {
		for _, rawTag := range older.Tags {
			norm := strings.ToLower(strings.TrimSpace(rawTag))
			if norm != "" && !primaryTags[norm] {
				relatedTags[norm] = true
			}
		}
	}
}

func selectActiveDigestsForStrategy(
	allDigests []thinkgraph.DigestMeta,
	primaryTags map[string]bool,
	relatedTags map[string]bool,
	strategySpec thinkstate.BundleStrategySpec,
) ([]thinkgraph.DigestMeta, []string) {
	if len(allDigests) == 0 {
		return nil, nil
	}

	sorted := append([]thinkgraph.DigestMeta(nil), allDigests...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID.String() < sorted[j].ID.String()
	})

	strictTurn := strategySpec.LensStability == thinkstate.LensStabilityStrictTurn
	hasFocus := len(primaryTags) > 0 || (!strictTurn && len(relatedTags) > 0)

	recentBufferCap := maxFallbackRecentDigests
	if strictTurn {
		if hasFocus {
			recentBufferCap = 0
		} else {
			recentBufferCap = 1
		}
	}
	if strategySpec.MaxRecalledDigests > 0 && recentBufferCap > strategySpec.MaxRecalledDigests {
		recentBufferCap = strategySpec.MaxRecalledDigests
	}

	recentBufferIDs := make(map[uuid.UUID]bool, recentBufferCap)
	nonStickyCount := 0
	for i := len(sorted) - 1; i >= 0 && nonStickyCount < recentBufferCap; i-- {
		if !sorted[i].IsSticky && len(sorted[i].Tags) > 0 {
			recentBufferIDs[sorted[i].ID] = true
			nonStickyCount++
		}
	}

	var stickyOrGlobal []thinkgraph.DigestMeta
	var matchedNonSticky []thinkgraph.DigestMeta
	var dormantCandidates []thinkgraph.DigestMeta

	for _, d := range sorted {
		if d.IsSticky || (!strictTurn && len(d.Tags) == 0) {
			stickyOrGlobal = append(stickyOrGlobal, d)
			continue
		}

		isActive := recentBufferIDs[d.ID]
		if !isActive && hasFocus {
			for _, tag := range d.Tags {
				norm := strings.ToLower(strings.TrimSpace(tag))
				if primaryTags[norm] || (!strictTurn && relatedTags[norm]) {
					isActive = true
					break
				}
			}
		}

		if isActive {
			matchedNonSticky = append(matchedNonSticky, d)
		} else {
			dormantCandidates = append(dormantCandidates, d)
		}
	}

	// Enforce MaxRecalledDigests by retaining the most recent matched non-sticky digests
	// and demoting excess older recalls into dormantCandidates (available via query_lens).
	if strategySpec.MaxRecalledDigests > 0 && len(matchedNonSticky) > strategySpec.MaxRecalledDigests {
		cutoff := len(matchedNonSticky) - strategySpec.MaxRecalledDigests
		dormantCandidates = append(dormantCandidates, matchedNonSticky[:cutoff]...)
		matchedNonSticky = matchedNonSticky[cutoff:]
	}

	active := make([]thinkgraph.DigestMeta, 0, len(stickyOrGlobal)+len(matchedNonSticky))
	active = append(active, stickyOrGlobal...)
	active = append(active, matchedNonSticky...)
	sort.Slice(active, func(i, j int) bool {
		return active[i].ID.String() < active[j].ID.String()
	})

	activeTagSet := make(map[string]bool)
	for t := range primaryTags {
		activeTagSet[t] = true
	}
	if !strictTurn {
		for t := range relatedTags {
			activeTagSet[t] = true
		}
	}
	for _, d := range active {
		for _, tag := range d.Tags {
			if norm := strings.ToLower(strings.TrimSpace(tag)); norm != "" {
				activeTagSet[norm] = true
			}
		}
	}

	dormantMap := make(map[string]bool)
	for _, d := range dormantCandidates {
		for _, tag := range d.Tags {
			norm := strings.ToLower(strings.TrimSpace(tag))
			if norm != "" && !activeTagSet[norm] {
				dormantMap[norm] = true
			}
		}
	}

	return active, mapKeys(dormantMap)
}

func filterActiveContexts(allContexts []thinkgraph.SpaceContext, primaryTags, relatedTags map[string]bool) []thinkgraph.SpaceContext {
	var active []thinkgraph.SpaceContext
	for _, sc := range allContexts {
		if len(sc.Tags) == 0 {
			active = append(active, sc)
			continue
		}
		isActive := false
		for _, tag := range sc.Tags {
			norm := strings.ToLower(strings.TrimSpace(tag))
			if primaryTags[norm] || relatedTags[norm] {
				isActive = true
				break
			}
		}
		if isActive {
			active = append(active, sc)
		}
	}
	return active
}

func buildPersonaTemplateData(
	availableSummary string,
	activeThinkState string,
	activeRootID string,
	emptyFallback string,
) config.ThinkStatesPersonaData {
	rootName := thinkspace.DefaultSourceRootID
	if strings.TrimSpace(activeRootID) != "" {
		rootName = thinkspace.NormalizeSourceRootID(activeRootID)
	}
	avail := strings.TrimSpace(availableSummary)
	if avail == "" {
		avail = strings.TrimSpace(emptyFallback)
	}
	return config.ThinkStatesPersonaData{
		ActiveThinkState:     strings.TrimSpace(activeThinkState),
		SourceRoot:           rootName,
		AvailableThinkStates: avail,
	}
}

func formatPersona(
	rawPrompt string,
	availableSummary string,
	activeThinkState string,
	activeRootID string,
	rules config.ThinkStatesRulesConfig,
	hasRules bool,
) (string, error) {
	data := buildPersonaTemplateData(
		availableSummary,
		activeThinkState,
		activeRootID,
		rules.NoThinkStatesFallback,
	)

	renderedPrompt := rawPrompt
	if strings.Contains(rawPrompt, "{{") {
		tmpl, err := template.New("persona").Option("missingkey=error").Parse(rawPrompt)
		if err != nil {
			return "", fmt.Errorf("parsing persona template: %w", err)
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			return "", fmt.Errorf("executing persona template: %w", err)
		}
		renderedPrompt = buf.String()
	}

	if !hasRules {
		return renderedPrompt, nil
	}

	footer, err := rules.RenderFooter(data)
	if err != nil {
		return "", err
	}
	if footer == "" {
		return renderedPrompt, nil
	}
	if strings.TrimSpace(renderedPrompt) == "" {
		return footer, nil
	}
	return renderedPrompt + "\n\n" + footer, nil
}

func mapKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}