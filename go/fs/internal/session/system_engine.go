package session

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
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

func (e *SystemEngine) Execute(ctx context.Context, address *thinkgraph.ChatAddress, turnID uuid.UUID, catalystID uuid.UUID, signal signals.EngineSignal, sink turn.EventSink, gatekeeper turn.Gatekeeper, emitter telemetry.Emitter) (signals.EngineSignal, error) {
	sig, ok := signal.(*signals.SignalTransition)
	if !ok {
		return nil, fmt.Errorf("SystemEngine expected SignalTransition, got %T", signal)
	}

	targetThinkState := sig.TargetThinkState
	targetSpace, exists := e.registry.GetThinkState(targetThinkState)
	if !exists {
		if sink != nil {
			sink.OnTextChunk(thinkspace.NodeChunk{NodeID: turnID, Text: fmt.Sprintf("\n\n⚠️ **System Error:** Think state '%s' does not exist in registry. Transition aborted.\n", targetThinkState)})
		}
		return nil, fmt.Errorf("invalid transition target: %s", targetThinkState)
	}

	workbenchDir := e.workspaceService.WorkbenchDirectory(e.session.SpaceID)

	e.session.mu.Lock()
	hasInitialized := false
	for _, d := range e.session.Meta.InitializedThinkStates {
		if d == targetThinkState {
			hasInitialized = true
			break
		}
	}

	if !hasInitialized {
		if initErr := targetSpace.Initialize(ctx, workbenchDir); initErr != nil {
			e.session.mu.Unlock()
			return nil, fmt.Errorf("failed to initialize thinkstate %s: %w", targetThinkState, initErr)
		}
		e.session.Meta.InitializedThinkStates = append(e.session.Meta.InitializedThinkStates, targetThinkState)
	}

	e.session.Meta.ActiveThinkState = targetThinkState
	if err := e.session.flushMetaLocked(); err != nil {
		e.session.mu.Unlock()
		return nil, fmt.Errorf("persisting thinkstate transition in chat meta: %w", err)
	}
	e.session.mu.Unlock()

	if emitter != nil {
		emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "thinkstate_transition",
			Timestamp: time.Now(),
			Message:   fmt.Sprintf("Workspace transitioned to %s thinkstate.", targetThinkState),
			Payload: flows.TransitionTelemetry{
				TargetThinkState: targetThinkState,
			},
		})
	}

	sysAddress := e.session.GetSystemAddress()
	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, fmt.Sprintf("Workspace transitioned to %s", targetThinkState))
	if err := e.broadcaster.AppendAndStream(ctx, sysAddress, sysEv, nil); err != nil {
		return nil, fmt.Errorf("appending transition system event: %w", err)
	}

	if catalystID != uuid.Nil() {
		mut := thinkgraph.MetadataMutation{
			Metadata: map[string]string{"transitioned_to": targetThinkState},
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
