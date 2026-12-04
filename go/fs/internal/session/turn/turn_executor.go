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
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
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
	meta.ModelFamily = modelSpec.Family
	meta.Model = modelSpec.Name
	meta.Thinking = modelSpec.Thinking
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
		meta.WorkbenchHeads = e.workspaceService.WorkbenchHeadsMap(ctx)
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

func (e *TurnExecutor) streamModelAttempt(
	timeoutCtx context.Context,
	spec thinkstate.ModelSpec,
	responseID uuid.UUID,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
	sink gate.EventSink,
) (string, []llm.ToolCall, *llm.UsageMetadata, time.Duration, error) {
	streamStart := time.Now()
	stream := e.modelClient.GenerateContentStream(
		timeoutCtx,
		spec,
		bundle,
		registry,
		cfg,
	)

	var fullModelResponse strings.Builder
	var interceptedTools []llm.ToolCall
	var finalUsage *llm.UsageMetadata

	for chunk, err := range stream {
		if err != nil {
			elapsed := time.Since(streamStart)
			return fullModelResponse.String(), interceptedTools, finalUsage, elapsed, fmt.Errorf("generation stream failed after %s: %w", elapsed.Round(time.Millisecond), err)
		}
		if chunk.Text != "" {
			if sink != nil {
				sink.OnTextChunk(thinkspace.NodeChunk{NodeID: responseID, Text: chunk.Text})
			}
			fullModelResponse.WriteString(chunk.Text)
		}
		if len(chunk.ToolCalls) > 0 {
			interceptedTools = append(interceptedTools, chunk.ToolCalls...)
		}
		if chunk.Usage != nil {
			finalUsage = chunk.Usage
		}
	}

	return fullModelResponse.String(), interceptedTools, finalUsage, time.Since(streamStart), nil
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
	timeoutCtx, cancel := context.WithTimeout(ctx, thinkState.Config().TurnTimeout())
	defer cancel()

	targetSpec := model
	targetSpec.Name = strings.TrimSpace(targetSpec.Name)
	if targetSpec.Name == "" {
		targetSpec = thinkState.Config().RoleModelSpec("manager")
	}
	if strings.TrimSpace(targetSpec.Family) == "" {
		targetSpec.Family = "gemini"
	}

	maxIterations := 3

	for iteration := 0; iteration < maxIterations; iteration++ {
		if emitter != nil {
			emitter.Emit("manager", telemetry.Event{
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
				"mapbook_layers", mbLayers,
				"mapbook_layer_bytes", mbBytes,
				"has_golang_ast", hasGoAST,
				"working_memory_events", len(bundle.Trajectory.WorkingMemory),
				"long_term_memory_items", len(bundle.Trajectory.LongTermMemory),
			)
		}

		effectiveSpec := targetSpec
		responseText, interceptedTools, finalUsage, streamElapsed, streamErr := e.streamModelAttempt(
			timeoutCtx,
			effectiveSpec,
			responseID,
			bundle,
			registry,
			thinkState.Config(),
			sink,
		)

		if streamErr != nil && len(responseText) == 0 && len(interceptedTools) == 0 && timeoutCtx.Err() == nil && !isFallbackDisabled(ctx) {
			if fallbackSpec, hasFallback := targetSpec.FallbackSpec(); hasFallback {
				if e.logger != nil {
					e.logger.WarnContext(ctx, "Primary model failed pre-chunk; attempting configured fallback model",
						"primary_model", targetSpec.Name,
						"fallback_model", fallbackSpec.Name,
						"primary_error", streamErr,
					)
				}
				if emitter != nil {
					emitter.Emit("manager", telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "log",
						Timestamp: time.Now(),
						Message:   fmt.Sprintf("Primary model (%s) unavailable; retrying with fallback (%s)...", targetSpec.Name, fallbackSpec.Name),
					})
				}
				effectiveSpec = fallbackSpec
				responseText, interceptedTools, finalUsage, streamElapsed, streamErr = e.streamModelAttempt(
					timeoutCtx,
					effectiveSpec,
					responseID,
					bundle,
					registry,
					thinkState.Config(),
					sink,
				)
			}
		}

		recipeID := e.recordIterationRecipe(ctx, address, responseID, parentID, effectiveSpec, iteration, thinkState, bundle)

		if streamErr != nil {
			return nil, streamErr
		}

		if e.logger != nil {
			toolNames := make([]string, 0, len(interceptedTools))
			for _, tc := range interceptedTools {
				toolNames = append(toolNames, tc.Name)
			}
			e.logger.InfoContext(ctx, "TurnExecutor LLM generation complete",
				"model", effectiveSpec.Name,
				"thinking", effectiveSpec.Thinking,
				"context_recipe_id", recipeID,
				"duration_ms", streamElapsed.Milliseconds(),
				"text_length", len(responseText),
				"tool_count", len(interceptedTools),
				"tools", toolNames,
				"response_id", responseID,
			)
		}

		if len(responseText) > 0 {
			var usage *telemetry.TokenUsage
			if finalUsage != nil {
				usage = &telemetry.TokenUsage{
					PromptTokens:    finalUsage.PromptTokens,
					CandidateTokens: finalUsage.CandidateTokens,
					TotalTokens:     finalUsage.TotalTokens,
				}
			}

			var extraMeta map[string]string
			if recipeID != "" {
				extraMeta = map[string]string{"context_recipe_id": recipeID}
			}

			if err := e.workspaceService.AppendModelResponseWithMeta(timeoutCtx, address, responseID, responseText, usage, parentID, extraMeta); err != nil {
				return nil, fmt.Errorf("persisting model response: %w", err)
			}

			if anticipateResponse && len(bundle.ActiveTags) > 0 {
				if tagErr := e.applyNodeTags(ctx, address, responseID, bundle.ActiveTags, nil); tagErr != nil && e.logger != nil {
					e.logger.WarnContext(ctx, "failed applying inherited focus tags to model response", "error", tagErr)
				}
			}

			bundle.Trajectory.WorkingMemory = append(bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
				ID:      responseID,
				Role:    "model",
				Content: responseText,
			})

			e.broadcaster.StreamNode(ctx, address, responseID, sink)
		}

		if len(interceptedTools) == 0 {
			return &signals.SignalTerminal{}, nil
		}

		var yieldedSignal signals.EngineSignal
		var mergedDispatch *signals.SignalDispatchFlow

		for _, call := range interceptedTools {
			if e.logger != nil {
				e.logger.InfoContext(ctx, "tool call intercepted", "tool", call.Name)
			}

			var tool tools.Tool
			var exists bool
			if registry != nil {
				tool, exists = registry.Get(call.Name)
			}
			if !exists {
				if e.logger != nil {
					e.logger.WarnContext(ctx, "unknown tool call intercepted", "tool", call.Name)
				}
				bundle.Trajectory.WorkingMemory = append(bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
					Role:    "user",
					Content: fmt.Sprintf("[System Error: Tool '%s' is not available in the current environment.]", call.Name),
				})
				continue
			}

			ec := tools.ExecutionContext{
				Address:      address,
				Bundle:       &bundle,
				Gate:         gatekeeper,
				Emitter:      emitter,
				RawArguments: call.Args,
			}

			tr, err := tool.Execute(timeoutCtx, ec)
			if err != nil {
				return nil, err
			}

			if tr.Content != "" {
				bundle.Trajectory.WorkingMemory = append(bundle.Trajectory.WorkingMemory, cognition.TrajectoryEvent{
					Role:    "model",
					Content: tr.Content,
				})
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
							FlowName:   dispatchSig.FlowName,
							Goal:       dispatchSig.Goal,
							Invariants: dispatchSig.Invariants,
						}
					} else if mergedDispatch.FlowName == "" && dispatchSig.FlowName != "" {
						mergedDispatch.FlowName = dispatchSig.FlowName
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
					yieldedSignal = mergedDispatch
				} else if yieldedSignal == nil {
					yieldedSignal = tr.Signal
				}
			}

			if tr.Payload != nil || tr.Content != "" {
				toolNodeID := responseID
				if len(responseText) > 0 {
					toolNodeID = uuid.NewV7()
				}

				ev := thinkgraph.NewEvent(thinkgraph.EventModel, tr.Content)
				ev.ID = toolNodeID
				if recipeID != "" {
					ev.Metadata["context_recipe_id"] = recipeID
				}
				if len(dispatchTags) > 0 {
					ev.Tags = dispatchTags
				} else if anticipateResponse && len(bundle.ActiveTags) > 0 {
					ev.Tags = bundle.ActiveTags
				}

				if tr.Payload != nil {
					data, err := tr.Payload.GraphData()
					if err != nil {
						return nil, fmt.Errorf("failed to serialize tool payload: %w", err)
					}
					ev.Data = data
				}

				if toolNodeID != responseID {
					ev.Edges = map[string]string{"parent_id": responseID.String()}
				} else if parentID != uuid.Nil() {
					ev.Edges = map[string]string{"parent_id": parentID.String()}
				}

				if sink != nil && len(responseText) == 0 && tr.Content != "" {
					sink.OnTextChunk(thinkspace.NodeChunk{NodeID: responseID, Text: tr.Content})
				}

				if err := e.broadcaster.AppendAndStream(ctx, address, ev, sink); err != nil {
					return nil, fmt.Errorf("persisting tool response node: %w", err)
				}
			}
		}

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
