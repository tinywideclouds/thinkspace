package session

import (
	"context"
	"log/slog"
	"sync"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// Manager acts as the top-level orchestrator, encapsulating dependencies
// and managing the lifecycle and caching of active chat sessions.
type Manager struct {
	logger             *slog.Logger
	registry           *config.Registry
	workspaceManager   *thinkspace.ServiceManager
	modelClient        llm.ModelClient
	fanOutFlow         flows.Flow
	digestManager      *DigestManager
	containerInspector thinkspace.ContainerInspector

	sessionMu sync.Mutex
	sessions  map[string]*ChatSession
}

func NewManager(
	logger *slog.Logger,
	registry *config.Registry,
	workspaceManager *thinkspace.ServiceManager,
	modelClient llm.ModelClient,
	fanOutFlow flows.Flow,
	digestManager *DigestManager,
) *Manager {
	return &Manager{
		logger:           logger,
		registry:         registry,
		workspaceManager: workspaceManager,
		modelClient:      modelClient,
		fanOutFlow:       fanOutFlow,
		digestManager:    digestManager,
		sessions:         make(map[string]*ChatSession),
	}
}

func (m *Manager) SetDigestObserver(obs DigestObserver) {
	if m != nil && m.digestManager != nil {
		m.digestManager.SetObserver(obs)
	}
}

func (m *Manager) SetContainerInspector(inspector thinkspace.ContainerInspector) {
	if m == nil {
		return
	}
	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()
	m.containerInspector = inspector
	for _, s := range m.sessions {
		s.SetContainerInspector(inspector)
	}
}

func (m *Manager) GetSession(ctx context.Context, spaceID, chatID string) (*ChatSession, error) {
	sessionID := spaceID + ":" + chatID

	m.sessionMu.Lock()
	defer m.sessionMu.Unlock()

	if s, exists := m.sessions[sessionID]; exists {
		return s, nil
	}

	s, err := NewChatSession(
		ctx,
		m.logger,
		m.registry,
		m.workspaceManager,
		m.modelClient,
		m.fanOutFlow,
		m.digestManager,
		spaceID,
		chatID,
	)
	if err != nil {
		return nil, err
	}
	if m.containerInspector != nil {
		s.SetContainerInspector(m.containerInspector)
	}

	m.sessions[sessionID] = s
	return s, nil
}

func (m *Manager) RunTurn(ctx context.Context, spaceID, chatID, prompt string, sink gate.EventSink, gatekeeper gate.Gatekeeper, emitter telemetry.Emitter) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.RunTurn(ctx, prompt, sink, gatekeeper, emitter)
}

func (m *Manager) RunTurnWithOptions(ctx context.Context, spaceID, chatID, prompt string, opts TurnOptions, sink gate.EventSink, gatekeeper gate.Gatekeeper, emitter telemetry.Emitter) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.RunTurnWithOptions(ctx, prompt, opts, sink, gatekeeper, emitter)
}

func (m *Manager) StartAsideBranch(ctx context.Context, spaceID, chatID string, explicitForkPoint uuid.UUID, sink gate.EventSink) (*thinkgraph.ChatAddress, uuid.UUID, error) {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return nil, uuid.Nil(), err
	}
	return s.StartAsideBranch(ctx, explicitForkPoint, sink)
}

func (m *Manager) ParkAsideBranch(ctx context.Context, spaceID, chatID, asideBranch string, sink gate.EventSink) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.ParkAsideBranch(ctx, asideBranch, sink)
}

func (m *Manager) RunAsideTurn(
	ctx context.Context,
	spaceID, chatID, asideBranch, prompt string,
	opts TurnOptions,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.RunAsideTurn(ctx, asideBranch, prompt, opts, sink, gatekeeper, emitter)
}

func (m *Manager) RejoinAsideBranch(ctx context.Context, spaceID, chatID, asideBranch string, mode thinkgraph.BranchJoinMode, sink gate.EventSink) (AsideRejoinResult, error) {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return AsideRejoinResult{}, err
	}
	return s.RejoinAsideBranch(ctx, asideBranch, mode, sink)
}

func (m *Manager) ForkMainTrack(ctx context.Context, spaceID, chatID string, targetEventID uuid.UUID, sink gate.EventSink) (string, *thinkgraph.ChatAddress, error) {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return "", nil, err
	}
	return s.ForkMainTrack(ctx, targetEventID, sink)
}

func (m *Manager) RetryTurn(ctx context.Context, spaceID, chatID string, catalystID uuid.UUID, opts TurnOptions, sink gate.EventSink, gatekeeper gate.Gatekeeper, emitter telemetry.Emitter) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.RetryTurn(ctx, catalystID, opts, sink, gatekeeper, emitter)
}

func (m *Manager) FindOrphanedFlow(ctx context.Context, spaceID, chatID string, timeline []thinkgraph.Node) (*OrphanedFlow, bool) {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return nil, false
	}
	return s.FindOrphanedFlow(ctx, timeline)
}

func (m *Manager) RecoverOrphanedFlow(ctx context.Context, spaceID, chatID string, orphan *OrphanedFlow, sink gate.EventSink, gatekeeper gate.Gatekeeper) error {
	return m.RecoverOrphanedFlowWithEmitter(ctx, spaceID, chatID, orphan, sink, gatekeeper, nil)
}

func (m *Manager) RecoverOrphanedFlowWithEmitter(
	ctx context.Context,
	spaceID, chatID string,
	orphan *OrphanedFlow,
	sink gate.EventSink,
	gatekeeper gate.Gatekeeper,
	emitter telemetry.Emitter,
) error {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return err
	}
	return s.RecoverOrphanedFlowWithEmitter(ctx, orphan, sink, gatekeeper, emitter)
}

func (m *Manager) ActivateChat(
	ctx context.Context,
	spaceID, chatID string,
	opts ActivationOptions,
	emitter telemetry.Emitter,
) (*ChatSession, ActivationSnapshot, error) {
	s, err := m.GetSession(ctx, spaceID, chatID)
	if err != nil {
		return nil, ActivationSnapshot{}, err
	}
	snap, err := s.Activate(ctx, opts, emitter)
	if err != nil {
		return nil, ActivationSnapshot{}, err
	}
	return s, snap, nil
}