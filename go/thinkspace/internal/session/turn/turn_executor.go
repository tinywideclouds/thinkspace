package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type recipeMetaKey struct{}
type disableFallbackKey struct{}

// WithRecipeMeta attaches turn-level ContextRecipe provenance onto ctx for TurnExecutor.Execute.
func WithRecipeMeta(ctx context.Context, meta cognition.RecipeTurnMeta) context.Context {
	return context.WithValue(ctx, recipeMetaKey{}, meta)
}

func recipeMetaFromContext(ctx context.Context) (cognition.RecipeTurnMeta, bool) {
	if ctx == nil {
		return cognition.RecipeTurnMeta{}, false
	}
	meta, ok := ctx.Value(recipeMetaKey{}).(cognition.RecipeTurnMeta)
	return meta, ok
}

// WithFallbackDisabled marks ctx so TurnExecutor skips secondary fallback models when disabled in SpaceSettings.
func WithFallbackDisabled(ctx context.Context, disabled bool) context.Context {
	return context.WithValue(ctx, disableFallbackKey{}, disabled)
}

func isFallbackDisabled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	disabled, _ := ctx.Value(disableFallbackKey{}).(bool)
	return disabled
}

type TurnExecutor struct {
	logger           *slog.Logger
	modelClient      llm.ModelClient
	workspaceService *thinkspace.Service
	broadcaster      *topology.Broadcaster
}

func NewTurnExecutor(
	logger *slog.Logger,
	modelClient llm.ModelClient,
	wsService *thinkspace.Service,
) *TurnExecutor {
	return &TurnExecutor{
		logger:           logger,
		modelClient:      modelClient,
		workspaceService: wsService,
		broadcaster:      topology.NewBroadcasterFromService(logger, wsService),
	}
}

func mergeUniqueTags(groups ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, g := range groups {
		for _, raw := range g {
			norm := strings.ToLower(strings.TrimSpace(raw))
			norm = strings.TrimPrefix(norm, "#")
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func mergedTasksAreDisjoint(tasks []flows.SubAgentTask) bool {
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

func summarizeThoughtChunk(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		clean := strings.TrimSpace(line)
		clean = strings.Trim(clean, "*#_` ")
		if clean == "" {
			continue
		}
		runes := []rune(clean)
		if len(runes) > 120 {
			return string(runes[:117]) + "..."
		}
		return clean
	}
	return ""
}

func formatStreamInterruptionReason(ctx context.Context, streamErr error) string {
	if errors.Is(streamErr, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return "Stopped by user before completion."
	}
	if streamErr == nil {
		return "Stream interrupted before completion."
	}
	msg := strings.TrimSpace(streamErr.Error())
	runes := []rune(msg)
	if len(runes) > 280 {
		return string(runes[:280]) + "…"
	}
	return msg
}

func telemetryChannelForAddress(address *thinkgraph.ChatAddress) string {
	if address != nil && thinkgraph.IsAsideSubGraph(address.SubGraph.Name) {
		return "aside"
	}
	return "manager"
}

func buildToolCallEvent(logger *slog.Logger, call llm.ToolCall) cognition.TrajectoryEvent {
	var argsCopy map[string]any
	if call.Args != nil {
		argsCopy = maps.Clone(call.Args)
	}
	argBytes, err := json.Marshal(argsCopy)
	if err != nil {
		if logger != nil {
			logger.Warn("failed marshaling tool call arguments for trajectory record", "tool", call.Name, "error", err)
		}
		argBytes = []byte("{}")
	}
	return cognition.TrajectoryEvent{
		Role:    "model",
		Content: fmt.Sprintf("ToolCall %s(%s)", call.Name, string(argBytes)),
		ToolCall: &cognition.ToolCallRecord{
			ID:               call.ID,
			Name:             call.Name,
			Args:             argsCopy,
			ThoughtSignature: slices.Clone(call.ThoughtSignature),
		},
	}
}

func buildToolResponseEvent(call llm.ToolCall, output string) cognition.TrajectoryEvent {
	trimmed := strings.TrimSpace(output)
	return cognition.TrajectoryEvent{
		Role:    "user",
		Content: trimmed,
		ToolResponse: &cognition.ToolResponseRecord{
			ID:     call.ID,
			Name:   call.Name,
			Output: trimmed,
		},
	}
}

// stripReadOnlyToolsForFinalPass clones reg without non-yielding read-only lookup/tagging tools
// (inspect_workspace, query_lens, update_focus_tags) so the final iteration must synthesize an answer or dispatch an action.
func stripReadOnlyToolsForFinalPass(reg *tools.Registry) *tools.Registry {
	if reg == nil {
		return nil
	}
	out := tools.NewRegistry()
	if t, ok := reg.GetScaffoldThinkState(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetEscalateToArchitect(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetProposeChange(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetProposeGuidedEpic(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetProposeEpic(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetCreateDigest(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetAdjudicateWave(); ok && t != nil {
		out.Register(t)
	}
	if t, ok := reg.GetAdjudicateChallenge(); ok && t != nil {
		out.Register(t)
	}
	return out
}

// mergeGroundingMetadata reconciles provider-returned URLs (which may be RetrievalURLs) back to
// the canonical URL and Title supplied on the ThinkBundle's ContextSources.
func mergeGroundingMetadata(
	attached []cognition.ContextSource,
	rawSources []llm.URLSourceStatus,
	rawCitations []llm.CitationSpan,
) ([]llm.URLSourceStatus, []llm.CitationSpan) {
	canonicalByRetrieval := make(map[string]string, len(attached))
	titleByURL := make(map[string]string, len(attached)*2)
	for _, a := range attached {
		canon := strings.TrimSpace(a.URL)
		ret := strings.TrimSpace(a.RetrievalURL)
		title := strings.TrimSpace(a.Title)
		if canon != "" && ret != "" {
			canonicalByRetrieval[ret] = canon
		}
		if canon != "" && title != "" {
			titleByURL[canon] = title
		}
		if ret != "" && title != "" {
			titleByURL[ret] = title
		}
	}

	resolveCanonicalURL := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		if mapped, ok := canonicalByRetrieval[trimmed]; ok {
			return mapped
		}
		return trimmed
	}

	var sources []llm.URLSourceStatus
	idxByURL := make(map[string]int)
	for _, src := range rawSources {
		u := resolveCanonicalURL(src.URL)
		if u == "" {
			continue
		}
		title := strings.TrimSpace(src.Title)
		if title == "" {
			title = titleByURL[u]
		}
		if idx, exists := idxByURL[u]; exists {
			if sources[idx].Title == "" && title != "" {
				sources[idx].Title = title
			}
			if sources[idx].Status == "" && src.Status != "" {
				sources[idx].Status = src.Status
			}
			continue
		}
		idxByURL[u] = len(sources)
		sources = append(sources, llm.URLSourceStatus{
			URL:    u,
			Title:  title,
			Status: src.Status,
		})
	}

	type spanKey struct {
		start int
		end   int
		url   string
	}
	seenSpans := make(map[spanKey]bool, len(rawCitations))
	var citations []llm.CitationSpan
	for _, cit := range rawCitations {
		u := resolveCanonicalURL(cit.URL)
		if u == "" || cit.EndIndex <= 0 || cit.EndIndex < cit.StartIndex {
			continue
		}
		key := spanKey{start: cit.StartIndex, end: cit.EndIndex, url: u}
		if seenSpans[key] {
			continue
		}
		seenSpans[key] = true
		title := strings.TrimSpace(cit.Title)
		if title == "" {
			title = titleByURL[u]
		}
		citations = append(citations, llm.CitationSpan{
			StartIndex: cit.StartIndex,
			EndIndex:   cit.EndIndex,
			URL:        u,
			Title:      title,
		})
	}

	return sources, citations
}

func inspectBundleContext(bundle cognition.ThinkBundle) (workbenchFiles []string, mapbookLayers []string, mapbookLayerBytes map[string]int, hasGolangAST bool) {
	workbenchFiles = make([]string, 0, len(bundle.Workbench))
	for _, item := range bundle.Workbench {
		workbenchFiles = append(workbenchFiles, item.Path)
	}

	mapbookLayerBytes = make(map[string]int, len(bundle.Mapbook.Maps))
	for layer, content := range bundle.Mapbook.Maps {
		mapbookLayers = append(mapbookLayers, layer)
		trimmed := strings.TrimSpace(content)
		mapbookLayerBytes[layer] = len(content)

		lowerLayer := strings.ToLower(layer)
		if trimmed != "" && (strings.Contains(lowerLayer, "ast") || strings.Contains(lowerLayer, "skeleton")) {
			hasGolangAST = true
		}
		if trimmed != "" && (strings.Contains(content, "func ") || strings.Contains(content, "type ") || strings.Contains(content, "package ")) {
			hasGolangAST = true
		}
	}
	sort.Strings(mapbookLayers)
	return workbenchFiles, mapbookLayers, mapbookLayerBytes, hasGolangAST
}

func (e *TurnExecutor) recordIterationRecipe(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	targetNodeID uuid.UUID,
	parentID uuid.UUID,
	modelSpec thinkstate.ModelSpec,
	iteration int,
	thinkState thinkstate.ThinkState,
	bundle cognition.ThinkBundle,
	usage *llm.UsageMetadata,
) string {
	if e.workspaceService == nil || address == nil {
		return ""
	}
	store := e.workspaceService.RecipeStore(address)
	if store == nil {
		return ""
	}

	meta, _ := recipeMetaFromContext(ctx)
	meta.TargetNodeID = targetNodeID
	meta.Iteration = iteration
	if strings.TrimSpace(meta.Intention) == "" && strings.TrimSpace(modelSpec.Intention) != "" {
		meta.Intention = strings.TrimSpace(modelSpec.Intention)
	}
	meta.ModelFamily = modelSpec.Family
	meta.Model = modelSpec.Name
	meta.Thinking = modelSpec.Thinking
	if meta.ContextStrategy == "" && bundle.ContextStrategy != "" {
		meta.ContextStrategy = bundle.ContextStrategy
	}
	if usage != nil {
		meta.PromptTokens = usage.PromptTokens
		meta.CachedTokens = usage.CachedTokens
		meta.ThoughtsTokens = usage.ThoughtsTokens
		meta.OutputTokens = usage.CandidateTokens
	}
	if meta.SubGraphName == "" {
		meta.SubGraphName = address.SubGraph.Name
		if meta.SubGraphName == "" {
			meta.SubGraphName = thinkgraph.MainSubGraphName
		}
	}
	if meta.CatalystNodeID == uuid.Nil() {
		if bundle.Trajectory.Catalyst.ID != uuid.Nil() {
			meta.CatalystNodeID = bundle.Trajectory.Catalyst.ID
		} else {
			meta.CatalystNodeID = parentID
		}
	}
	if meta.Role == "" {
		if thinkgraph.IsFlowSubGraph(meta.SubGraphName) || thinkgraph.IsEpicSubGraph(meta.SubGraphName) {
			meta.Role = "worker"
		} else {
			meta.Role = "manager"
		}
	}
	if meta.ThinkState == "" && thinkState != nil {
		meta.ThinkState = thinkState.Config().Name
	}
	if len(meta.WorkbenchHeads) == 0 {
		meta.WorkbenchHeads = e.workspaceService.WorkbenchHeadsMap(context.Background())
	}
	meta.AsOfUnixNano = time.Now().UTC().UnixNano()

	recipe, err := cognition.BuildRecipeFromBundle(store, meta, bundle)
	if err != nil {
		if e.logger != nil {
			e.logger.WarnContext(ctx, "failed building context recipe", "error", err)
		}
		return ""
	}
	if err := store.SaveRecipe(recipe); err != nil {
		if e.logger != nil {
			e.logger.WarnContext(ctx, "failed saving context recipe", "recipe_id", recipe.ID, "error", err)
		}
		return ""
	}
	return recipe.ID.String()
}

func (e *TurnExecutor) applyNodeTags(ctx context.Context, address *thinkgraph.ChatAddress, nodeID uuid.UUID, tags []string, sink gate.EventSink) error {
	if nodeID == uuid.Nil() || len(tags) == 0 {
		return nil
	}
	mut := thinkgraph.TagsMutation{Tags: tags}
	mut.TargetID = nodeID
	mut.Type = thinkgraph.MutationTags
	mut.Timestamp = time.Now().UTC()
	return e.broadcaster.MutateAndStream(ctx, address, mut, nodeID, sink)
}

type modelAttemptResult struct {
	text       string
	toolCalls  []llm.ToolCall
	usage      *llm.UsageMetadata
	urlSources []llm.URLSourceStatus
	citations  []llm.CitationSpan
	elapsed    time.Duration
}

// withSlidingIdleTimeout wraps parent with both an outer safety ceiling (maxDuration) and a
// sliding inactivity timer (idleDuration) that resets every time touch() is called on a stream chunk.
func withSlidingIdleTimeout(
	parent context.Context,
	maxDuration time.Duration,
	idleDuration time.Duration,
) (ctx context.Context, touch func(), timedOutByIdle func() bool, cancel func()) {
	outerCtx, outerCancel := context.WithTimeout(parent, maxDuration)
	if idleDuration <= 0 || idleDuration >= maxDuration {
		return outerCtx, func() {}, func() bool { return false }, outerCancel
	}

	streamCtx, streamCancel := context.WithCancel(outerCtx)
	var idleTriggered atomic.Bool
	resetCh := make(chan struct{}, 1)
	doneCh := make(chan struct{})

	timer := time.NewTimer(idleDuration)
	go func() {
		defer timer.Stop()
		for {
			select {
			case <-doneCh:
				return
			case <-outerCtx.Done():
				return
			case <-resetCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(idleDuration)
			case <-timer.C:
				idleTriggered.Store(true)
				streamCancel()
				return
			}
		}
	}()

	touchFn := func() {
		select {
		case resetCh <- struct{}{}:
		default:
		}
	}

	cleanupFn := func() {
		select {
		case <-doneCh:
		default:
			close(doneCh)
		}
		streamCancel()
		outerCancel()
	}

	return streamCtx, touchFn, idleTriggered.Load, cleanupFn
}

func (e *TurnExecutor) streamModelAttempt(
	parentCtx context.Context,
	address *thinkgraph.ChatAddress,
	maxTimeout time.Duration,
	idleTimeout time.Duration,
	spec thinkstate.ModelSpec,
	responseID uuid.UUID,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
	sink gate.EventSink,
	emitter telemetry.Emitter,
) (modelAttemptResult, error) {
	streamStart := time.Now()
	streamCtx, touchLiveness, wasIdleTimeout, cancelStream := withSlidingIdleTimeout(parentCtx, maxTimeout, idleTimeout)
	defer cancelStream()

	telemetryChannel := telemetryChannelForAddress(address)

	stream := e.modelClient.GenerateContentStream(
		streamCtx,
		spec,
		bundle,
		registry,
		cfg,
	)

	var fullModelResponse strings.Builder
	var interceptedTools []llm.ToolCall
	var finalUsage *llm.UsageMetadata
	var rawSources []llm.URLSourceStatus
	var rawCitations []llm.CitationSpan

	for chunk, err := range stream {
		if err != nil {
			elapsed := time.Since(streamStart)
			mergedSources, mergedCitations := mergeGroundingMetadata(bundle.ContextSources, rawSources, rawCitations)
			normText, enrichedSources, enrichedCitations := enrichWithVirtualAttribution(
				bundle.Workbench,
				fullModelResponse.String(),
				mergedSources,
				mergedCitations,
			)
			partial := modelAttemptResult{
				text:       normText,
				toolCalls:  interceptedTools,
				usage:      finalUsage,
				urlSources: enrichedSources,
				citations:  enrichedCitations,
				elapsed:    elapsed,
			}
			if wasIdleTimeout() && parentCtx.Err() == nil {
				return partial, fmt.Errorf("generation stream stalled with no chunks for %s (after %s): %w", idleTimeout, elapsed.Round(time.Millisecond), context.DeadlineExceeded)
			}
			return partial, fmt.Errorf("generation stream failed after %s: %w", elapsed.Round(time.Millisecond), err)
		}

		touchLiveness()

		if chunk.Thought != "" && emitter != nil {
			if summary := summarizeThoughtChunk(chunk.Thought); summary != "" {
				emitter.Emit(telemetryChannel, telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "thought",
					Timestamp: time.Now(),
					Message:   fmt.Sprintf("Thinking (%s): %s", spec.Name, summary),
					Summary:   summary,
				})
			}
		}
		if chunk.Text != "" {
			if sink != nil {
				sink.StreamTextChunk(address, responseID, chunk.Text)
			}
			fullModelResponse.WriteString(chunk.Text)
		}
		if len(chunk.ToolCalls) > 0 {
			interceptedTools = append(interceptedTools, chunk.ToolCalls...)
		}
		if chunk.Usage != nil {
			finalUsage = chunk.Usage
		}
		if len(chunk.URLSources) > 0 {
			rawSources = append(rawSources, chunk.URLSources...)
		}
		if len(chunk.Citations) > 0 {
			rawCitations = append(rawCitations, chunk.Citations...)
		}
	}

	mergedSources, mergedCitations := mergeGroundingMetadata(bundle.ContextSources, rawSources, rawCitations)
	normText, enrichedSources, enrichedCitations := enrichWithVirtualAttribution(
		bundle.Workbench,
		fullModelResponse.String(),
		mergedSources,
		mergedCitations,
	)
	return modelAttemptResult{
		text:       normText,
		toolCalls:  interceptedTools,
		usage:      finalUsage,
		urlSources: enrichedSources,
		citations:  enrichedCitations,
		elapsed:    time.Since(streamStart),
	}, nil
}

func (e *TurnExecutor) persistModelProse(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	responseID uuid.UUID,
	parentID uuid.UUID,
	anticipateResponse bool,
	activeTags []string,
	recipeID string,
	attemptRes modelAttemptResult,
	interruptionReason string,
	sink gate.EventSink,
) error {
	if e.workspaceService == nil || address == nil || len(attemptRes.text) == 0 {
		return nil
	}

	writeCtx := ctx
	if writeCtx == nil || writeCtx.Err() != nil {
		writeCtx = context.Background()
	}

	var usage *telemetry.TokenUsage
	if attemptRes.usage != nil {
		usage = &telemetry.TokenUsage{
			PromptTokens:    attemptRes.usage.PromptTokens,
			CandidateTokens: attemptRes.usage.CandidateTokens,
			TotalTokens:     attemptRes.usage.TotalTokens,
		}
	}

	extraMeta := make(map[string]string)
	if recipeID != "" {
		extraMeta["context_recipe_id"] = recipeID
	}
	if interruptionReason != "" {
		extraMeta["stream_interrupted"] = "true"
		extraMeta["stream_error"] = interruptionReason
	}
	if len(attemptRes.urlSources) > 0 {
		rawSrc, mErr := json.Marshal(attemptRes.urlSources)
		if mErr != nil {
			if e.logger != nil {
				e.logger.WarnContext(writeCtx, "failed marshaling url_sources metadata", "response_id", responseID, "error", mErr)
			}
		} else {
			extraMeta["url_sources"] = string(rawSrc)
		}
	}
	if len(attemptRes.citations) > 0 {
		rawCit, mErr := json.Marshal(attemptRes.citations)
		if mErr != nil {
			if e.logger != nil {
				e.logger.WarnContext(writeCtx, "failed marshaling citations metadata", "response_id", responseID, "error", mErr)
			}
		} else {
			extraMeta["citations"] = string(rawCit)
		}
	}
	if len(extraMeta) == 0 {
		extraMeta = nil
	}

	if err := e.workspaceService.AppendModelResponseWithMeta(writeCtx, address, responseID, attemptRes.text, usage, parentID, extraMeta); err != nil {
		return fmt.Errorf("persisting model response: %w", err)
	}

	if anticipateResponse && len(activeTags) > 0 {
		if tagErr := e.applyNodeTags(writeCtx, address, responseID, activeTags, nil); tagErr != nil && e.logger != nil {
			e.logger.WarnContext(writeCtx, "failed applying inherited focus tags to model response", "error", tagErr)
		}
	}

	e.broadcaster.StreamNode(writeCtx, address, responseID, sink)
	return nil
}

func (e *TurnExecutor) Execute(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	responseID uuid.UUID,
	parentID uuid.UUID,
	model thinkstate.ModelSpec,
	anticipateResponse bool,
	thinkState thinkstate.ThinkState,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) (signals.EngineSignal, error) {
	if e == nil || e.modelClient == nil {
		return nil, fmt.Errorf("turn executor model client is not initialized")
	}

	var tsCfg thinkstate.Config
	if thinkState != nil {
		tsCfg = thinkState.Config()
	}
	turnTimeout := tsCfg.TurnTimeout()
	idleTimeout := tsCfg.IdleTimeout()

	targetSpec := model
	targetSpec.Name = strings.TrimSpace(targetSpec.Name)
	if targetSpec.Name == "" {
		targetSpec = tsCfg.RoleModelSpec("manager")
	}
	if strings.TrimSpace(targetSpec.Family) == "" {
		targetSpec.Family = "gemini"
	}

	meta, _ := recipeMetaFromContext(ctx)
	var spaceID, chatID string
	if address != nil {
		spaceID = address.ProjectID
		chatID = address.ChatID
	}
	telemetryChannel := telemetryChannelForAddress(address)

	const maxIterations = 5
	responseIDUsed := false
	currentParentID := parentID

	for iteration := 0; iteration < maxIterations; iteration++ {
		iterResponseID := responseID
		if responseIDUsed {
			iterResponseID = uuid.NewV7()
		}

		activeRegistry := registry
		if iteration == maxIterations-1 && registry != nil {
			activeRegistry = stripReadOnlyToolsForFinalPass(registry)
		}

		if emitter != nil {
			emitter.Emit(telemetryChannel, telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "log",
				Timestamp: time.Now(),
				Message:   fmt.Sprintf("Thinking (%s)...", targetSpec.Name),
			})
		}

		if e.logger != nil {
			wbFiles, mbLayers, mbBytes, hasGoAST := inspectBundleContext(bundle)
			e.logger.InfoContext(ctx, "TurnExecutor dispatching LLM context bundle",
				"family", targetSpec.Family,
				"model", targetSpec.Name,
				"thinking", targetSpec.Thinking,
				"fallback_model", targetSpec.FallbackName,
				"iteration", iteration,
				"workbench_file_count", len(wbFiles),
				"workbench_files", wbFiles,
				"context_sources_count", len(bundle.ContextSources),
				"mapbook_layers", mbLayers,
				"mapbook_layer_bytes", mbBytes,
				"has_golang_ast", hasGoAST,
				"working_memory_events", len(bundle.Trajectory.WorkingMemory),
				"in_turn_events", len(bundle.Trajectory.InTurnEvents),
				"long_term_memory_items", len(bundle.Trajectory.LongTermMemory),
			)
		}

		runSingleAttempt := func(spec thinkstate.ModelSpec) (modelAttemptResult, error) {
			return e.streamModelAttempt(
				ctx,
				address,
				turnTimeout,
				idleTimeout,
				spec,
				iterResponseID,
				bundle,
				activeRegistry,
				tsCfg,
				sink,
				emitter,
			)
		}

		effectiveSpec := targetSpec
		attemptRes, streamErr := runSingleAttempt(effectiveSpec)

		for streamErr != nil && len(attemptRes.text) == 0 && len(attemptRes.toolCalls) == 0 && ctx.Err() == nil && !isFallbackDisabled(ctx) {
			fallbackSpec, hasFallback := targetSpec.FallbackSpec()

			if mfg, ok := gatekeeper.(gate.ModelFallbackGatekeeper); ok {
				var fbName string
				if hasFallback {
					fbName = fallbackSpec.Name
				}
				decision := mfg.ResolveModelFallback(gate.ModelFallbackRequest{
					SpaceID:       spaceID,
					ChatID:        chatID,
					Role:          meta.Role,
					PrimaryModel:  effectiveSpec.Name,
					FallbackModel: fbName,
					Reason:        streamErr.Error(),
				})

				switch decision.Action {
				case gate.ModelFallbackRetryPrimary:
					if emitter != nil {
						emitter.Emit(telemetryChannel, telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "log",
							Timestamp: time.Now(),
							Message:   fmt.Sprintf("Retrying %s...", targetSpec.Name),
						})
					}
					effectiveSpec = targetSpec
					attemptRes, streamErr = runSingleAttempt(effectiveSpec)
					continue

				case gate.ModelFallbackUseFallback:
					if !hasFallback {
						break
					}
					if e.logger != nil {
						e.logger.WarnContext(ctx, "Switching to fallback model after pre-chunk failure",
							"primary_model", targetSpec.Name,
							"fallback_model", fallbackSpec.Name,
							"auto_resolved", decision.AutoResolved,
							"lease", decision.LeaseSummary,
							"primary_error", streamErr,
						)
					}
					if emitter != nil {
						leaseSuffix := ""
						if decision.LeaseSummary != "" {
							leaseSuffix = fmt.Sprintf(" [fallback active: %s]", decision.LeaseSummary)
						}
						emitter.Emit(telemetryChannel, telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "log",
							Timestamp: time.Now(),
							Message:   fmt.Sprintf("Using fallback model (%s)%s...", fallbackSpec.Name, leaseSuffix),
						})
					}
					effectiveSpec = fallbackSpec
					attemptRes, streamErr = runSingleAttempt(effectiveSpec)
					if streamErr == nil {
						targetSpec = fallbackSpec
					}
				}
				break
			}

			if hasFallback {
				if e.logger != nil {
					e.logger.WarnContext(ctx, "Primary model failed pre-chunk; attempting configured fallback model",
						"primary_model", targetSpec.Name,
						"fallback_model", fallbackSpec.Name,
						"primary_error", streamErr,
					)
				}
				if emitter != nil {
					emitter.Emit(telemetryChannel, telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "log",
						Timestamp: time.Now(),
						Message:   fmt.Sprintf("Primary model (%s) unavailable; retrying with fallback (%s)...", targetSpec.Name, fallbackSpec.Name),
					})
				}
				effectiveSpec = fallbackSpec
				attemptRes, streamErr = runSingleAttempt(effectiveSpec)
			}
			break
		}

		recipeID := e.recordIterationRecipe(ctx, address, iterResponseID, currentParentID, effectiveSpec, iteration, thinkState, bundle, attemptRes.usage)
		if streamErr != nil {
			if anticipateResponse && len(strings.TrimSpace(attemptRes.text)) > 0 {
				reason := formatStreamInterruptionReason(ctx, streamErr)
				if pErr := e.persistModelProse(ctx, address, iterResponseID, currentParentID, anticipateResponse, bundle.TagsToAutoStamp(), recipeID, attemptRes, reason, sink); pErr != nil && e.logger != nil {
					e.logger.WarnContext(ctx, "failed persisting partial streamed prose after stream interruption", "error", pErr)
				}
			}
			return nil, streamErr
		}

		responseText := attemptRes.text
		interceptedTools := attemptRes.toolCalls

		if e.logger != nil {
			toolNames := make([]string, 0, len(interceptedTools))
			for _, tc := range interceptedTools {
				toolNames = append(toolNames, tc.Name)
			}
			e.logger.InfoContext(ctx, "TurnExecutor LLM generation complete",
				"model", effectiveSpec.Name,
				"thinking", effectiveSpec.Thinking,
				"context_recipe_id", recipeID,
				"duration_ms", attemptRes.elapsed.Milliseconds(),
				"text_length", len(responseText),
				"tool_count", len(interceptedTools),
				"tools", toolNames,
				"url_sources_count", len(attemptRes.urlSources),
				"citations_count", len(attemptRes.citations),
				"response_id", iterResponseID,
			)
		}

		if len(responseText) > 0 {
			if err := e.persistModelProse(ctx, address, iterResponseID, currentParentID, anticipateResponse, bundle.TagsToAutoStamp(), recipeID, attemptRes, "", sink); err != nil {
				return nil, err
			}
			responseIDUsed = true
			currentParentID = iterResponseID

			bundle.Trajectory.InTurnEvents = append(bundle.Trajectory.InTurnEvents, cognition.TrajectoryEvent{
				ID:      iterResponseID,
				Role:    "model",
				Content: responseText,
			})
		}

		if len(interceptedTools) == 0 {
			return &signals.SignalTerminal{}, nil
		}

		var yieldedSignal signals.EngineSignal
		var mergedDispatch *signals.SignalDispatchFlow

		// Record all FunctionCalls first, then all FunctionResponses, so parallel tool calls in a
		// single iteration coalesce into one model turn followed by one user turn on the wire.
		var pendingCallEvents []cognition.TrajectoryEvent
		var pendingRespEvents []cognition.TrajectoryEvent

		for _, call := range interceptedTools {
			if e.logger != nil {
				e.logger.InfoContext(ctx, "tool call intercepted", "tool", call.Name)
			}

			var tool tools.Tool
			var exists bool
			if activeRegistry != nil {
				tool, exists = activeRegistry.Get(call.Name)
			}
			if !exists {
				if e.logger != nil {
					e.logger.WarnContext(ctx, "unknown tool call intercepted", "tool", call.Name)
				}
				pendingCallEvents = append(pendingCallEvents, buildToolCallEvent(e.logger, call))
				pendingRespEvents = append(pendingRespEvents, buildToolResponseEvent(call, fmt.Sprintf("Error: Tool '%s' is not available in the current environment.", call.Name)))
				continue
			}

			wmBefore := len(bundle.Trajectory.WorkingMemory)

			ec := tools.ExecutionContext{
				Address:      address,
				Bundle:       &bundle,
				Gate:         gatekeeper,
				Emitter:      emitter,
				RawArguments: call.Args,
			}

			toolCtx, toolCancel := context.WithTimeout(ctx, turnTimeout)
			tr, err := tool.Execute(toolCtx, ec)
			toolCancel()
			if err != nil {
				return nil, err
			}

			if len(bundle.Trajectory.WorkingMemory) > wmBefore {
				added := append([]cognition.TrajectoryEvent(nil), bundle.Trajectory.WorkingMemory[wmBefore:]...)
				bundle.Trajectory.WorkingMemory = bundle.Trajectory.WorkingMemory[:wmBefore]

				var combinedOut strings.Builder
				for _, item := range added {
					if combinedOut.Len() > 0 {
						combinedOut.WriteString("\n\n")
					}
					combinedOut.WriteString(strings.TrimSpace(item.Content))
				}

				pendingCallEvents = append(pendingCallEvents, buildToolCallEvent(e.logger, call))
				pendingRespEvents = append(pendingRespEvents, buildToolResponseEvent(call, combinedOut.String()))
			} else if tr.Content != "" && tr.Signal == nil {
				pendingCallEvents = append(pendingCallEvents, buildToolCallEvent(e.logger, call))
				pendingRespEvents = append(pendingRespEvents, buildToolResponseEvent(call, tr.Content))
			}

			var dispatchTags []string
			if tr.Signal != nil {
				if e.logger != nil {
					e.logger.InfoContext(ctx, "tool yielded control to supervisor", "signal_type", fmt.Sprintf("%T", tr.Signal))
				}
				if dispatchSig, ok := tr.Signal.(*signals.SignalDispatchFlow); ok {
					dispatchTags = dispatchSig.Tags
					if mergedDispatch == nil {
						mergedDispatch = &signals.SignalDispatchFlow{
							FlowName:      dispatchSig.FlowName,
							Goal:          dispatchSig.Goal,
							Invariants:    dispatchSig.Invariants,
							ExecutionMode: dispatchSig.ExecutionMode,
						}
					} else {
						if mergedDispatch.FlowName == "" && dispatchSig.FlowName != "" {
							mergedDispatch.FlowName = dispatchSig.FlowName
						}
						if mergedDispatch.ExecutionMode == "" && dispatchSig.ExecutionMode != "" {
							mergedDispatch.ExecutionMode = dispatchSig.ExecutionMode
						}
					}
					if dispatchSig.Intention != "" {
						if mergedDispatch.Intention == "" {
							mergedDispatch.Intention = dispatchSig.Intention
						} else if mergedDispatch.Intention != dispatchSig.Intention {
							mergedDispatch.Intention += " ; " + dispatchSig.Intention
						}
					}
					mergedDispatch.Tags = mergeUniqueTags(mergedDispatch.Tags, dispatchSig.Tags)
					for _, task := range dispatchSig.Tasks {
						if dispatchSig.FlowName == "" {
							task.AgentID = fmt.Sprintf("agent-%d", len(mergedDispatch.Tasks)+1)
						}
						mergedDispatch.Tasks = append(mergedDispatch.Tasks, task)
					}
					// Re-evaluate execution mode when 2+ parallel propose_change calls merge into one dispatch!
					if mergedDispatch.FlowName == "" && len(mergedDispatch.Tasks) > 1 {
						if mergedTasksAreDisjoint(mergedDispatch.Tasks) {
							if mergedDispatch.ExecutionMode == flows.ExecutionModeDirect || mergedDispatch.ExecutionMode == flows.ExecutionModeDefault {
								mergedDispatch.ExecutionMode = flows.ExecutionModeCollaborative
							}
						} else {
							mergedDispatch.ExecutionMode = flows.ExecutionModeCompetitive
						}
					}
					yieldedSignal = mergedDispatch
				} else if yieldedSignal == nil {
					yieldedSignal = tr.Signal
				}
			}

			if tr.Payload != nil || tr.Content != "" {
				toolNodeID := iterResponseID
				if responseIDUsed {
					toolNodeID = uuid.NewV7()
				} else {
					responseIDUsed = true
				}

				ev := thinkgraph.NewEvent(thinkgraph.EventModel, tr.Content)
				ev.ID = toolNodeID
				if recipeID != "" && toolNodeID == iterResponseID {
					ev.Metadata["context_recipe_id"] = recipeID
				}
				if len(dispatchTags) > 0 {
					ev.Tags = dispatchTags
				} else if anticipateResponse && len(bundle.TagsToAutoStamp()) > 0 {
					ev.Tags = bundle.TagsToAutoStamp()
				}

				if tr.Payload != nil {
					data, err := tr.Payload.GraphData()
					if err != nil {
						return nil, fmt.Errorf("failed to serialize tool payload: %w", err)
					}
					ev.Data = data
				}

				if currentParentID != uuid.Nil() {
					ev.Edges = map[string]string{"parent_id": currentParentID.String()}
				}
				currentParentID = toolNodeID

				if sink != nil && len(responseText) == 0 && tr.Content != "" {
					sink.StreamTextChunk(address, toolNodeID, tr.Content)
				}

				if err := e.broadcaster.AppendAndStream(ctx, address, ev, sink); err != nil {
					return nil, fmt.Errorf("persisting tool response node: %w", err)
				}
			}
		}

		bundle.Trajectory.InTurnEvents = append(bundle.Trajectory.InTurnEvents, pendingCallEvents...)
		bundle.Trajectory.InTurnEvents = append(bundle.Trajectory.InTurnEvents, pendingRespEvents...)

		if yieldedSignal != nil {
			if anticipateResponse && parentID != uuid.Nil() {
				var catalystTags []string
				if mergedDispatch != nil {
					catalystTags = mergedDispatch.Tags
				} else if escSig, ok := yieldedSignal.(*signals.SignalEscalate); ok {
					catalystTags = escSig.Tags
				}
				if len(catalystTags) > 0 {
					if tagErr := e.applyNodeTags(ctx, address, parentID, catalystTags, sink); tagErr != nil && e.logger != nil {
						e.logger.WarnContext(ctx, "failed applying assigned tags to catalyst prompt", "error", tagErr)
					}
				}
			}
			return yieldedSignal, nil
		}
	}

	return nil, fmt.Errorf("turn exceeded maximum tool-call iterations (%d)", maxIterations)
}