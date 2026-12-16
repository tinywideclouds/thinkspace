package session

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type SystemEngine struct {
	logger           *slog.Logger
	session          *ChatSession
	registry         *config.Registry
	workspaceService *thinkspace.Service
	broadcaster      *topology.Broadcaster
}

func NewSystemEngine(
	logger *slog.Logger,
	session *ChatSession,
	registry *config.Registry,
	workspaceService *thinkspace.Service,
) *SystemEngine {
	return &SystemEngine{
		logger:           logger,
		session:          session,
		registry:         registry,
		workspaceService: workspaceService,
		broadcaster:      topology.NewBroadcasterFromService(logger, workspaceService),
	}
}

func (e *SystemEngine) scaffoldTargetThinkStateYAML(targetThinkState string) (config.ScaffoldResult, bool) {
	if e == nil || e.registry == nil || e.workspaceService == nil || e.session == nil {
		return config.ScaffoldResult{}, false
	}
	root := e.workspaceService.WorkspaceRoot()
	if root == "" || e.session.SpaceID == "" {
		return config.ScaffoldResult{}, false
	}
	configsDir := filepath.Join(root, e.session.SpaceID, "chats", thinkspace.ConfigsLocation)
	res, found, err := e.registry.ScaffoldThinkStateConfig(e.logger, configsDir, targetThinkState)
	if err != nil {
		if e.logger != nil {
			e.logger.Warn("failed lazily scaffolding ThinkState YAML on transition",
				"space_id", e.session.SpaceID,
				"think_state", targetThinkState,
				"error", err,
			)
		}
		return config.ScaffoldResult{}, false
	}
	return res, found
}

func (e *SystemEngine) Execute(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	turnID uuid.UUID,
	catalystID uuid.UUID,
	signal signals.EngineSignal,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) (signals.EngineSignal, error) {
	sig, ok := signal.(*signals.SignalTransition)
	if !ok {
		return nil, fmt.Errorf("SystemEngine expected SignalTransition, got %T", signal)
	}

	targetThinkState := sig.TargetThinkState
	targetSpace, exists := e.registry.GetThinkState(targetThinkState)
	if !exists {
		if sink != nil {
			sink.StreamTextChunk(address, turnID, fmt.Sprintf("\n\n⚠️ **System Error:** Think state '%s' does not exist in registry. Transition aborted.\n", targetThinkState))
		}
		return nil, fmt.Errorf("invalid transition target: %s", targetThinkState)
	}

	// Lazily materialize <spaceID>/chats/configs/<targetThinkState>.yaml so user-editable prompts
	// exist on disk immediately for this space without cluttering unrelated spaces!
	scaffoldRes, hasScaffoldedYAML := e.scaffoldTargetThinkStateYAML(targetThinkState)

	// Re-resolve against the space tier in case the space already had a customized <targetThinkState>.yaml
	effectiveReg := e.session.resolveEffectiveRegistry(address)
	if effectiveReg != nil {
		if resolvedTarget, rOk := effectiveReg.GetThinkState(targetThinkState); rOk && resolvedTarget != nil {
			targetSpace = resolvedTarget
		}
	}

	// Record ActiveThinkState BEFORE Initialize so WorkbenchRouter immediately knows if this space
	// now needs a containerized workbench (unless SpaceState.Runtime explicitly pinned "local")!
	e.session.mu.Lock()
	previousThinkState := e.session.Meta.ActiveThinkState
	hasInitialized := false
	for _, d := range e.session.Meta.InitializedThinkStates {
		if d == targetThinkState {
			hasInitialized = true
			break
		}
	}
	e.session.Meta.ActiveThinkState = targetThinkState
	if err := e.session.flushMetaLocked(); err != nil {
		e.session.Meta.ActiveThinkState = previousThinkState
		e.session.mu.Unlock()
		return nil, fmt.Errorf("persisting thinkstate transition in chat meta: %w", err)
	}
	e.session.mu.Unlock()

	workspaceFS := e.workspaceService.WorkspaceFS(e.session.SpaceID)

	if !hasInitialized {
		if initErr := targetSpace.Initialize(ctx, workspaceFS); initErr != nil {
			e.session.mu.Lock()
			e.session.Meta.ActiveThinkState = previousThinkState
			_ = e.session.flushMetaLocked()
			e.session.mu.Unlock()
			return nil, fmt.Errorf("failed to initialize thinkstate %s: %w", targetThinkState, initErr)
		}
		e.session.mu.Lock()
		e.session.Meta.InitializedThinkStates = append(e.session.Meta.InitializedThinkStates, targetThinkState)
		if err := e.session.flushMetaLocked(); err != nil {
			e.session.mu.Unlock()
			return nil, fmt.Errorf("persisting initialized thinkstates in chat meta: %w", err)
		}
		e.session.mu.Unlock()
	}

	transitionMsg := fmt.Sprintf("Workspace transitioned to %s thinkstate.", targetThinkState)
	if hasScaffoldedYAML && scaffoldRes.Path != "" {
		displayPath := filepath.ToSlash(scaffoldRes.Path)
		switch scaffoldRes.Action {
		case config.ScaffoldActionCreated:
			transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Scaffolded %s.yaml — edit anytime at: %s", targetThinkState, targetThinkState, displayPath)
			if sink != nil {
				sink.StreamTextChunk(address, turnID, fmt.Sprintf("\n\n> **ThinkState `%s` configured:** Default configuration written to `%s` (edit anytime to customize prompts, roles, or verification commands).\n\n", targetThinkState, displayPath))
			}
		case config.ScaffoldActionUpgraded:
			transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Upgraded %s.yaml (previous version backed up to %s).", targetThinkState, targetThinkState, filepath.ToSlash(scaffoldRes.BackupPath))
		default:
			transitionMsg = fmt.Sprintf("Workspace transitioned to %s (using config at %s).", targetThinkState, displayPath)
		}
	}

	if emitter != nil {
		emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "thinkstate_transition",
			Timestamp: time.Now(),
			Message:   transitionMsg,
			Payload: flows.TransitionTelemetry{
				TargetThinkState: targetThinkState,
			},
		})
	}

	sysAddress := e.session.GetSystemAddress()
	sysContent := fmt.Sprintf("Workspace transitioned to %s", targetThinkState)
	if hasScaffoldedYAML && scaffoldRes.Path != "" {
		sysContent = fmt.Sprintf("Workspace transitioned to %s (config: %s)", targetThinkState, filepath.ToSlash(scaffoldRes.Path))
	}
	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, sysContent)
	if hasScaffoldedYAML && scaffoldRes.Path != "" {
		sysEv.Metadata["config_path"] = filepath.ToSlash(scaffoldRes.Path)
		sysEv.Metadata["config_action"] = string(scaffoldRes.Action)
	}
	if err := e.broadcaster.AppendAndStream(ctx, sysAddress, sysEv, nil); err != nil {
		return nil, fmt.Errorf("appending transition system event: %w", err)
	}

	if catalystID != uuid.Nil() {
		metaMap := map[string]string{"transitioned_to": targetThinkState}
		if hasScaffoldedYAML && scaffoldRes.Path != "" {
			metaMap["config_path"] = filepath.ToSlash(scaffoldRes.Path)
		}
		mut := thinkgraph.MetadataMutation{
			Metadata: metaMap,
		}
		mut.TargetID = catalystID
		mut.Type = thinkgraph.MutationMetadata
		mut.Timestamp = time.Now().UTC()

		if err := e.broadcaster.MutateAndStream(ctx, address, mut, catalystID, sink); err != nil {
			return nil, fmt.Errorf("mutating catalyst transition metadata: %w", err)
		}
	}

	return &signals.SignalExecuteChat{}, nil
}
