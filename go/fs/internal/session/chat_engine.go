package session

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
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type ChatEngine struct {
	logger           *slog.Logger
	session          *ChatSession
	registry         *config.Registry
	workspaceManager *workspace.ServiceManager
	workspaceService *workspace.Service
	bundleAssembler  *BundleAssembler
	digestManager    *DigestManager
	turnExecutor     *TurnExecutor
}

func NewChatEngine(
	logger *slog.Logger,
	session *ChatSession,
	registry *config.Registry,
	workspaceManager *workspace.ServiceManager,
	workspaceService *workspace.Service,
	bundleAssembler *BundleAssembler,
	digestManager *DigestManager,
	turnExecutor *TurnExecutor,
) *ChatEngine {
	return &ChatEngine{
		logger:           logger,
		session:          session,
		registry:         registry,
		workspaceManager: workspaceManager,
		workspaceService: workspaceService,
		bundleAssembler:  bundleAssembler,
		digestManager:    digestManager,
		turnExecutor:     turnExecutor,
	}
}

type inlineDigestCommitter struct {
	dm           *DigestManager
	ws           *workspace.Service
	workerModel  string
	workerPrompt string
}

func (c *inlineDigestCommitter) CommitDigest(ctx context.Context, address *thinkgraph.ChatAddress, topicName string, tags []string, isSticky bool, instruction string, contextData string, bundle *cognition.ThinkBundle) error {
	var workbench []cognition.WorkbenchItem
	var mapbook cognition.Mapbook
	if bundle != nil {
		workbench = bundle.Workbench
		mapbook = bundle.Mapbook
	}
	return c.dm.CreateManualDigest(ctx, c.ws, address, topicName, tags, isSticky, instruction, contextData, workbench, mapbook, c.workerModel, c.workerPrompt)
}

func (e *ChatEngine) Execute(ctx context.Context, address *thinkgraph.ChatAddress, turnID uuid.UUID, catalystID uuid.UUID, signal signals.EngineSignal, sink EventSink, gatekeeper Gatekeeper, emitter telemetry.Emitter) (signals.EngineSignal, error) {
	switch signal.(type) {
	case *signals.SignalExecuteChat:
		return e.runStandard(ctx, address, turnID, catalystID, sink, gatekeeper, emitter)
	default:
		return nil, fmt.Errorf("ChatEngine received unexpected signal type: %T", signal)
	}
}

func (e *ChatEngine) runStandard(ctx context.Context, address *thinkgraph.ChatAddress, turnID uuid.UUID, catalystID uuid.UUID, sink EventSink, gatekeeper Gatekeeper, emitter telemetry.Emitter) (signals.EngineSignal, error) {
	if emitter != nil {
		emitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "log",
			Timestamp: time.Now(),
			Message:   "Initializing workspace turn...",
		})
	}

	e.session.mu.RLock()
	activeThinkState := e.session.Meta.ActiveThinkState
	digestionHorizon := e.session.Meta.DigestionHorizon
	activeBranch := e.session.Meta.ActiveBranch
	e.session.mu.RUnlock()

	thinkState, ok := e.registry.GetThinkState(activeThinkState)
	if !ok {
		return nil, fmt.Errorf("think state configuration not found: %s", activeThinkState)
	}

	if e.logger != nil {
		e.logger.InfoContext(ctx, "assembling context bundle", "think_state", activeThinkState, "branch", activeBranch)
	}
	bundle, graphData, err := e.bundleAssembler.Assemble(ctx, address, digestionHorizon, catalystID, activeThinkState, thinkState)
	if err != nil {
		if e.logger != nil {
			e.logger.ErrorContext(ctx, "failed assembling bundle", "error", err)
		}
		return nil, fmt.Errorf("assembling bundle: %w", err)
	}

	effectiveGatekeeper := e.session.wrapPolicyGatekeeper(gatekeeper)
	turnContext := ProjectTurnContext(e.session.SpaceID, e.session.ChatID, turnID, ContextStageManager, &bundle, graphData.Focus)
	turnContext.PreviewMarkdown = FormatBundlePreviewMarkdown("Manager Turn Context Preview", &bundle)

	if !applyContextGate(effectiveGatekeeper, turnContext, &bundle) {
		return &signals.SignalTerminal{}, nil
	}

	registry := tools.NewRegistry()

	allConfigs := e.registry.GetAllThinkStates()
	validStates := make([]string, 0, len(allConfigs))
	for k := range allConfigs {
		validStates = append(validStates, k)
	}
	sort.Strings(validStates)
	registry.Register(tools.NewTransitionThinkStateTool(validStates))

	if thinkState.Config().Roles.Manager.Tools.QueryLens.Description != "" {
		registry.Register(tools.NewQueryLensTool(e.workspaceService))
	}

	if thinkState.Config().Roles.Manager.Tools.ProposeChange.Description != "" {
		registry.Register(tools.NewProposeChangeTool())
	}

	if thinkState.Config().Roles.Manager.Tools.CreateDigest.Description != "" {
		committer := &inlineDigestCommitter{
			dm:           e.digestManager,
			ws:           e.workspaceService,
			workerModel:  thinkState.Config().Roles.Worker.Model,
			workerPrompt: thinkState.Config().WorkerSystemPrompt(),
		}
		registry.Register(tools.NewCreateDigestTool(committer))
	}

	managerModel := thinkState.Config().Roles.Manager.Model
	signal, err := e.turnExecutor.Execute(ctx, address, turnID, catalystID, managerModel, true, thinkState, bundle, registry, sink, effectiveGatekeeper, emitter)
	if err == nil {
		e.evaluateAndTriggerDigestion(ctx, address, thinkState.Config().Memory)
	}

	return signal, err
}

func (e *ChatEngine) evaluateAndTriggerDigestion(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig) {
	if e.workspaceManager == nil || e.digestManager == nil {
		return
	}
	graphRepository := e.workspaceManager.GraphRepository()
	if graphRepository == nil {
		return
	}

	traversalEngine := thinkgraph.NewTraversalEngine(graphRepository)
	timeline, err := traversalEngine.GetFullTimeline(ctx, address)
	if err != nil {
		if e.logger != nil {
			e.logger.WarnContext(ctx, "failed to load timeline for digestion evaluation", "error", err)
		}
		return
	}
	if len(timeline) == 0 {
		return
	}

	var volatileEvents []thinkgraph.Event
	horizonIndex, evalIndex := -1, -1

	e.session.mu.RLock()
	digestionHorizon := e.session.Meta.DigestionHorizon
	evaluationHorizon := e.session.Meta.EvaluationHorizon
	e.session.mu.RUnlock()

	for i, ev := range timeline {
		if ev.ID == digestionHorizon {
			horizonIndex = i
		}
		if ev.ID == evaluationHorizon {
			evalIndex = i
		}
	}

	if horizonIndex >= 0 && horizonIndex+1 < len(timeline) {
		for _, n := range timeline[horizonIndex+1:] {
			volatileEvents = append(volatileEvents, n.Event)
		}
	} else if horizonIndex == -1 {
		for _, n := range timeline {
			volatileEvents = append(volatileEvents, n.Event)
		}
	}

	if len(volatileEvents) == 0 {
		return
	}

	forceDigest := false
	if len(volatileEvents) >= memoryConfig.MaxVolatile {
		forceDigest = true
	} else if len(volatileEvents) >= memoryConfig.TriggerThreshold {
		evalDistance := len(timeline) - 1 - evalIndex
		if evalIndex != -1 && evalDistance < 4 {
			return
		}
	} else {
		return
	}

	splitIndex := len(volatileEvents) - memoryConfig.ActiveBuffer
	if splitIndex <= 0 {
		return
	}

	targetWindow := volatileEvents[:splitIndex]
	activeBuffer := volatileEvents[splitIndex:]
	newEvalHorizonEvent := timeline[len(timeline)-1]
	targetWindowHorizonEvent := targetWindow[len(targetWindow)-1]

	e.session.mu.Lock()
	e.session.Meta.EvaluationHorizon = newEvalHorizonEvent.ID
	if flushErr := e.session.flushMetaLocked(); flushErr != nil && e.logger != nil {
		e.logger.ErrorContext(ctx, "failed to flush evaluation horizon metadata", "error", flushErr)
	}
	e.session.mu.Unlock()

	go e.executeBackgroundDigestion(address, targetWindow, activeBuffer, forceDigest, targetWindowHorizonEvent.ID)
}

func (e *ChatEngine) executeBackgroundDigestion(
	address *thinkgraph.ChatAddress,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	forceDigest bool,
	targetWindowHorizonEventID uuid.UUID,
) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	e.session.mu.RLock()
	activeThinkState := e.session.Meta.ActiveThinkState
	e.session.mu.RUnlock()

	thinkState, ok := e.registry.GetThinkState(activeThinkState)
	if !ok {
		return
	}

	count, digestErr := e.digestManager.CreateBackgroundDigest(
		bgCtx,
		e.workspaceService,
		address,
		targetWindow,
		activeBuffer,
		forceDigest,
		thinkState.Config().Roles.Worker.Model,
		thinkState.Config().WorkerSystemPrompt(),
	)
	if digestErr != nil {
		if e.logger != nil {
			e.logger.ErrorContext(bgCtx, "background digestion failed", "error", digestErr)
		}
		return
	}

	if count > 0 {
		e.session.mu.Lock()
		e.session.Meta.DigestionHorizon = targetWindowHorizonEventID
		if flushErr := e.session.flushMetaLocked(); flushErr != nil && e.logger != nil {
			e.logger.ErrorContext(bgCtx, "failed to flush digestion horizon metadata", "error", flushErr)
		}
		e.session.mu.Unlock()

		if e.workspaceService != nil {
			commitMsg := fmt.Sprintf("digest(background): compressed %d event(s) into %d digest(s)", len(targetWindow), count)
			if _, archiveErr := e.workspaceService.ArchiveLedger(bgCtx, address, commitMsg); archiveErr != nil && e.logger != nil {
				e.logger.WarnContext(bgCtx, "failed archiving background digest to chats git timeline", "error", archiveErr)
			}
		}
	}
}

// streamMultiplexer implements EventSink to buffer generated text for internal subgraph turns
// while forwarding persisted graph nodes so subgraph views stay live without leaking raw patches
// into the main chat text stream.
type streamMultiplexer struct {
	buffer           strings.Builder
	sink             EventSink
	streamTextChunks bool
}

func (m *streamMultiplexer) OnTextChunk(chunk workspace.NodeChunk) {
	m.buffer.WriteString(chunk.Text)
	if m.streamTextChunks && m.sink != nil {
		m.sink.OnTextChunk(chunk)
	}
}

func (m *streamMultiplexer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if m.sink != nil {
		m.sink.StreamGraphEvent(address, node)
	}
}

func (m *streamMultiplexer) GetChunkChannel() chan<- workspace.NodeChunk {
	if m.sink != nil {
		return m.sink.GetChunkChannel()
	}
	return nil
}
