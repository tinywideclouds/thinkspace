package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"uuid"

	"github.com/coder/websocket"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type Server struct {
	ctx         context.Context
	logger      *slog.Logger
	registry    *config.Registry
	manager     *thinkspace.ServiceManager
	turnManager *session.Manager

	brokersMu sync.Mutex
	brokers   map[string]*ChatBroker
}

func NewServer(
	logger *slog.Logger,
	registry *config.Registry,
	manager *thinkspace.ServiceManager,
	turnManager *session.Manager,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	srv := &Server{
		ctx:         context.Background(),
		logger:      logger,
		registry:    registry,
		manager:     manager,
		turnManager: turnManager,
		brokers:     make(map[string]*ChatBroker),
	}
	if turnManager != nil {
		turnManager.SetDigestObserver(srv.broadcastDigestsUpserted)
	}
	return srv
}

func (server *Server) refreshBrokerWarmTurns(ctx context.Context, spaceID, chatID string, broker *ChatBroker) {
	if server == nil || server.turnManager == nil || broker == nil {
		return
	}
	checkCtx := ctx
	if checkCtx == nil || checkCtx.Err() != nil {
		checkCtx = context.Background()
	}
	if sess, err := server.turnManager.GetSession(checkCtx, spaceID, chatID); err == nil && sess != nil {
		broker.SetTagWarmTurns(sess.TagWarmTurns(checkCtx))
	}
}

func (server *Server) activateAndSendSyncHistory(
	ctx context.Context,
	cm *ConnectionManager,
	broker *ChatBroker,
	spaceID string,
	chatID string,
	opts session.ActivationOptions,
) {
	if server == nil || server.turnManager == nil || cm == nil {
		return
	}
	connEmitter := NewConnectionEmitter(cm)
	_, snap, err := server.turnManager.ActivateChat(ctx, spaceID, chatID, opts, connEmitter)
	if err != nil {
		server.logger.Error("Failed activating chat session",
			"space_id", spaceID,
			"chat_id", chatID,
			"branch", opts.Branch,
			"cursor", opts.Cursor,
			"error", err,
		)
		return
	}

	if opts.Cursor == "" && broker != nil {
		broker.SetTagWarmTurns(snap.TagState.WarmTurnsRemaining)
	}

	projectionID := thinkgraph.MainSubGraphName
	if snap.Address != nil && snap.Address.SubGraph.Name != "" {
		projectionID = snap.Address.SubGraph.Name
	} else if strings.TrimSpace(opts.Branch) != "" {
		projectionID = strings.TrimSpace(opts.Branch)
	}

	coordinate := facade.ProjectionCoordinate{
		SpaceID:      spaceID,
		ChatID:       chatID,
		ProjectionID: projectionID,
	}
	syncData, err := facade.MarshalSyncHistory(
		snap.RecentEvents,
		sortedDigestsFromMap(snap.Digests),
		snap.Focus,
		snap.NextCursor,
		snap.HasMore,
		coordinate,
		snap.TagState,
	)
	if err != nil {
		server.logger.Error("Failed marshaling sync_history payload",
			"space_id", spaceID,
			"chat_id", chatID,
			"error", err,
		)
		return
	}
	cm.SendBytes(syncData)

	if opts.Cursor == "" && snap.OrphanedFlow != nil && broker != nil {
		server.launchOrphanRecovery(spaceID, chatID, snap.OrphanedFlow, broker)
	}
}

func sortedDigestsFromMap(digestsMap map[string]thinkgraph.DigestMeta) []thinkgraph.DigestMeta {
	if len(digestsMap) == 0 {
		return nil
	}
	out := make([]thinkgraph.DigestMeta, 0, len(digestsMap))
	for _, d := range digestsMap {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID.String() < out[j].ID.String()
	})
	return out
}

func isValidWSChatCoordinate(spaceID, chatID string) bool {
	return isValidPathSegment(spaceID) &&
		isValidPathSegment(chatID) &&
		chatID != thinkspace.ConfigsLocation &&
		!strings.HasPrefix(chatID, ".")
}

// BroadcastGraphEvent live-streams a newly appended graph node to any active WebSocket client attached to address.
func (server *Server) BroadcastGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if server == nil || address == nil {
		return
	}
	key := address.ProjectID + ":" + address.ChatID
	server.brokersMu.Lock()
	broker := server.brokers[key]
	server.brokersMu.Unlock()
	if broker == nil || !broker.HasActiveConn() {
		return
	}
	broker.StreamGraphEvent(address, node)
}

func (server *Server) broadcastDigestsUpserted(address *thinkgraph.ChatAddress, digests []thinkgraph.DigestMeta) {
	if server == nil || address == nil || len(digests) == 0 {
		return
	}
	var mainDigests []thinkgraph.DigestMeta
	for _, d := range digests {
		if !d.IsAside() {
			mainDigests = append(mainDigests, d)
		}
	}
	if len(mainDigests) == 0 {
		return
	}

	key := address.ProjectID + ":" + address.ChatID
	server.brokersMu.Lock()
	broker := server.brokers[key]
	server.brokersMu.Unlock()
	if broker == nil || !broker.HasActiveConn() {
		return
	}

	payload, err := facade.MarshalDigestsUpserted(address.ProjectID, address.ChatID, mainDigests)
	if err != nil {
		server.logger.Error("Failed marshaling digests_upserted", "error", err)
		return
	}
	broker.Emit("manager", payload)
}

func (server *Server) getOrCreateBroker(spaceID, chatID string) *ChatBroker {
	key := spaceID + ":" + chatID
	server.brokersMu.Lock()
	defer server.brokersMu.Unlock()

	if broker, ok := server.brokers[key]; ok {
		broker.SetCoordinate(spaceID, chatID)
		return broker
	}
	broker := NewChatBroker(server.ctx, server.logger)
	broker.SetCoordinate(spaceID, chatID)
	server.brokers[key] = broker
	return broker
}

func (server *Server) emitAsideError(broker *ChatBroker, message string) {
	if broker == nil {
		return
	}
	emitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("aside", data) }}
	emitter.Emit("aside", telemetry.Event{
		ID:        uuid.NewV7(),
		Type:      "error",
		Timestamp: time.Now(),
		Message:   message,
	})
}

func (server *Server) launchAsideTurn(
	broker *ChatBroker,
	spaceID string,
	chatID string,
	asideBranch string,
	text string,
	opts session.TurnOptions,
) {
	asideCtx, started := broker.TryStartAsideTurnContext(asideBranch)
	if !started {
		server.logger.Warn("Ignored aside prompt submission while aside turn is already active",
			"space_id", spaceID,
			"chat_id", chatID,
			"aside_branch", asideBranch,
		)
		return
	}

	emitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("aside", data) }}

	go func(aCtx context.Context, b *ChatBroker) {
		defer b.FinishAsideTurn(asideBranch)
		runErr := server.turnManager.RunAsideTurn(aCtx, spaceID, chatID, asideBranch, text, opts, b, b, emitter)
		b.FinishAsideTurn(asideBranch)
		if runErr != nil {
			if errors.Is(runErr, context.Canceled) {
				server.logger.Info("Aside turn cancelled by user",
					"space_id", spaceID,
					"chat_id", chatID,
					"aside_branch", asideBranch,
				)
				emitter.Emit("aside", telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "turn_cancelled",
					Timestamp: time.Now(),
					Message:   "Aside turn cancelled by user.",
				})
			} else {
				server.logger.Error("aside turn failed in execution",
					"space_id", spaceID,
					"chat_id", chatID,
					"aside_branch", asideBranch,
					"error", runErr,
				)
				emitter.Emit("aside", telemetry.Event{
					ID:        uuid.NewV7(),
					Type:      "error",
					Timestamp: time.Now(),
					Message:   fmt.Sprintf("Aside Error: %v", runErr),
				})
			}
		} else {
			emitter.Emit("aside", telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "aside_turn_complete",
				Timestamp: time.Now(),
			})
		}
	}(asideCtx, broker)
}

func (server *Server) launchOrphanRecovery(spaceID, chatID string, orphan *session.OrphanedFlow, broker *ChatBroker) {
	if server == nil || broker == nil || orphan == nil || server.turnManager == nil {
		return
	}
	turnCtx, started := broker.TryStartTurnContext()
	if !started {
		return
	}
	managerEmitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("manager", data) }}
	systemEmitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("system", data) }}
	go func(sID, cID string, rec *session.OrphanedFlow, tCtx context.Context, b *ChatBroker) {
		defer b.FinishTurn()
		recErr := server.turnManager.RecoverOrphanedFlowWithEmitter(tCtx, sID, cID, rec, b, b, managerEmitter)
		b.FinishTurn()
		if recErr != nil && !errors.Is(recErr, context.Canceled) {
			server.logger.Error("orphan flow recovery failed",
				"space_id", sID,
				"chat_id", cID,
				"flow_id", rec.FlowID,
				"error", recErr,
			)
			systemEmitter.Emit("system", telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "error",
				Timestamp: time.Now(),
				Message:   fmt.Sprintf("Flow recovery failed: %v", recErr),
			})
		}
		managerEmitter.Emit("manager", telemetry.Event{
			ID:        uuid.NewV7(),
			Type:      "turn_complete",
			Timestamp: time.Now(),
		})
	}(spaceID, chatID, orphan, turnCtx, broker)
}

func (server *Server) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/previews/{chat_id}/{preview_id}", server.handleGetPreview)
	mux.HandleFunc("/ws", server.HandleWebSocket)
}

func (server *Server) handleGetPreview(w http.ResponseWriter, r *http.Request) {
	chatID := r.PathValue("chat_id")
	previewID := r.PathValue("preview_id")
	spaceID := r.URL.Query().Get("space")

	if !isValidWSChatCoordinate(spaceID, chatID) || previewID == "" {
		http.Error(w, "Missing or invalid required parameters", http.StatusBadRequest)
		return
	}

	service := server.manager.GetService(spaceID)
	if service == nil {
		http.Error(w, "Invalid space parameter", http.StatusBadRequest)
		return
	}
	chatAddress := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
	}

	data, err := service.GetContextPreview(r.Context(), chatAddress, previewID)
	if err != nil {
		http.Error(w, "Preview not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "text/markdown")
	if _, err := w.Write(data); err != nil {
		server.logger.WarnContext(r.Context(), "failed writing preview response", "error", err)
	}
}

func (server *Server) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		server.logger.Error("WebSocket upgrade failed", "error", err)
		return
	}
	connection.SetReadLimit(maxProtoRequestBytes)
	defer connection.Close(websocket.StatusInternalError, "closing connection")

	connCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	connectionManager := NewConnectionManager(connCtx, connection, server.logger)

	var activeBroker *ChatBroker
	bindBroker := func(spaceID, chatID string) *ChatBroker {
		broker := server.getOrCreateBroker(spaceID, chatID)
		if activeBroker == broker {
			return broker
		}
		if activeBroker != nil {
			activeBroker.Detach(connectionManager)
		}
		activeBroker = broker
		broker.Attach(connectionManager)
		return broker
	}
	defer func() {
		if activeBroker != nil {
			activeBroker.Detach(connectionManager)
		}
	}()

	spaceIDs, err := server.manager.ListSpaces(connCtx)
	if err != nil {
		server.logger.Error("Failed to list spaces during handshake", "error", err)
	}

	var availableSpaces []facade.SpaceState
	for _, id := range spaceIDs {
		if id == "configs" {
			continue
		}

		isConfigured := false
		displayName := id
		state, stateErr := server.manager.GetSpaceState(id)
		if stateErr == nil {
			displayName = state.DisplayName(id)
			isConfigured = isSpaceConfiguredInRegistry(state, server.registry)
		}

		availableSpaces = append(availableSpaces, facade.SpaceState{
			ID:           id,
			Name:         displayName,
			IsConfigured: isConfigured,
		})
	}

	handshakeBytes, err := facade.MarshalAvailableSpaces(availableSpaces)
	if err != nil {
		server.logger.Error("Failed to marshal available spaces", "error", err)
	} else {
		connectionManager.SendBytes(handshakeBytes)
	}

	for {
		_, msgBytes, err := connection.Read(connCtx)
		if err != nil {
			server.logger.Info("WebSocket client disconnected or read failed", "error", err)
			break
		}

		inbound, err := facade.UnmarshalInbound(msgBytes)
		if err != nil {
			server.logger.Warn("invalid websocket message", "error", err)
			continue
		}

		switch inbound.Type {
		case "submit_prompt":
			payload := inbound.SubmitPrompt
			if payload == nil ||
				(payload.Text == "" && payload.AdditionalContext == "" && payload.EffectiveTargetFlow() == "" && len(payload.ContextSources) == 0) ||
				!isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) {
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)

			steerText := strings.TrimSpace(payload.Text)
			if extra := strings.TrimSpace(payload.AdditionalContext); extra != "" {
				if steerText != "" {
					steerText = steerText + "\n\n" + extra
				} else {
					steerText = extra
				}
			}
			if broker.SteerPhaseGateIfActive(steerText) {
				server.logger.Info("Routed inbound prompt as steering guidance on active phase gate",
					"space_id", payload.SpaceID,
					"chat_id", payload.ChatID,
				)
				continue
			}

			if broker.HasPendingPrompt() {
				broker.CancelPendingGateAndWait(2 * time.Second)
			}

			turnCtx, started := broker.TryStartTurnContext()
			if !started {
				server.logger.Warn("Ignored prompt submission while turn is already active", "space_id", payload.SpaceID, "chat_id", payload.ChatID)
				broker.EmitRuntimeState()
				continue
			}

			emitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("manager", data) }}

			go func(req facade.SubmitPrompt, tCtx context.Context, b *ChatBroker) {
				defer b.FinishTurn()
				targetFlow := req.EffectiveTargetFlow()
				server.logger.Info("Starting RunTurn goroutine",
					"space_id", req.SpaceID,
					"chat_id", req.ChatID,
					"role_override", req.RoleOverride,
					"context_strategy", req.ContextStrategy,
					"model_override", req.ModelOverride,
					"thinking_override", req.ThinkingOverride,
					"target_flow", targetFlow,
					"context_sources", len(req.ContextSources),
				)

				turnOpts := session.TurnOptions{
					FlowOverride:      targetFlow,
					RoleOverride:      req.RoleOverride,
					ContextStrategy:   req.ContextStrategy,
					ModelOverride:     req.ModelOverride,
					ThinkingOverride:  req.ThinkingOverride,
					AdditionalContext: req.AdditionalContext,
					ContextSources:    req.ContextSources,
				}
				
				runErr := server.turnManager.RunTurnWithOptions(tCtx, req.SpaceID, req.ChatID, req.Text, turnOpts, b, b, emitter)
				server.refreshBrokerWarmTurns(tCtx, req.SpaceID, req.ChatID, b)
				b.FinishTurn()

				if runErr != nil {
					if errors.Is(runErr, context.Canceled) {
						server.logger.Info("Turn cancelled by user", "space_id", req.SpaceID, "chat_id", req.ChatID)
						emitter.Emit("manager", telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "turn_cancelled",
							Timestamp: time.Now(),
							Message:   "Turn cancelled by user.",
						})
					} else {
						server.logger.Error("turn failed in execution", "space_id", req.SpaceID, "chat_id", req.ChatID, "error", runErr)
						emitter.Emit("system", telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "error",
							Timestamp: time.Now(),
							Message:   fmt.Sprintf("System Error: %v", runErr),
						})
					}
				} else {
					server.logger.Info("Finished RunTurn goroutine successfully", "space_id", req.SpaceID, "chat_id", req.ChatID)
					emitter.Emit("manager", telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "turn_complete",
						Timestamp: time.Now(),
					})
				}
			}(*payload, turnCtx, broker)

		case "retry_turn":
			payload := inbound.RetryTurn
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) || payload.TargetEventID == "" {
				continue
			}
			targetID, parseErr := uuid.Parse(payload.TargetEventID)
			if parseErr != nil {
				server.logger.Warn("Invalid target_event_id for retry_turn", "target_event_id", payload.TargetEventID, "error", parseErr)
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)
			if broker.HasPendingPrompt() {
				broker.CancelPendingGateAndWait(2 * time.Second)
			}
			turnCtx, started := broker.TryStartTurnContext()
			if !started {
				server.logger.Warn("Ignored retry_turn while turn is already active", "space_id", payload.SpaceID, "chat_id", payload.ChatID)
				broker.EmitRuntimeState()
				continue
			}

			emitter := &WebSocketEmitter{sendFn: func(data []byte) { broker.Emit("manager", data) }}

			go func(req facade.RetryTurn, evID uuid.UUID, tCtx context.Context, b *ChatBroker) {
				defer b.FinishTurn()
				server.logger.Info("Starting RetryTurn goroutine",
					"space_id", req.SpaceID,
					"chat_id", req.ChatID,
					"target_event_id", evID,
					"role_override", req.RoleOverride,
					"context_strategy", req.ContextStrategy,
					"model_override", req.ModelOverride,
					"thinking_override", req.ThinkingOverride,
					"target_flow", req.TargetFlow,
				)

				turnOpts := session.TurnOptions{
					FlowOverride:     req.TargetFlow,
					RoleOverride:     req.RoleOverride,
					ContextStrategy:  req.ContextStrategy,
					ModelOverride:    req.ModelOverride,
					ThinkingOverride: req.ThinkingOverride,
				}
				
				runErr := server.turnManager.RetryTurn(tCtx, req.SpaceID, req.ChatID, evID, turnOpts, b, b, emitter)
				server.refreshBrokerWarmTurns(tCtx, req.SpaceID, req.ChatID, b)
				b.FinishTurn()
				if runErr != nil {
					if errors.Is(runErr, context.Canceled) {
						server.logger.Info("Retry turn cancelled by user", "space_id", req.SpaceID, "chat_id", req.ChatID)
						emitter.Emit("manager", telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "turn_cancelled",
							Timestamp: time.Now(),
							Message:   "Turn cancelled by user.",
						})
					} else {
						server.logger.Error("retry turn failed in execution", "space_id", req.SpaceID, "chat_id", req.ChatID, "error", runErr)
						emitter.Emit("system", telemetry.Event{
							ID:        uuid.NewV7(),
							Type:      "error",
							Timestamp: time.Now(),
							Message:   fmt.Sprintf("System Error: %v", runErr),
						})
					}
				} else {
					server.logger.Info("Finished RetryTurn goroutine successfully", "space_id", req.SpaceID, "chat_id", req.ChatID)
					emitter.Emit("manager", telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "turn_complete",
						Timestamp: time.Now(),
					})
				}
			}(*payload, targetID, turnCtx, broker)

		case "cancel_turn":
			var targetBroker *ChatBroker
			if inbound.CancelTurn != nil && isValidWSChatCoordinate(inbound.CancelTurn.SpaceID, inbound.CancelTurn.ChatID) {
				targetBroker = server.getOrCreateBroker(inbound.CancelTurn.SpaceID, inbound.CancelTurn.ChatID)
			} else {
				targetBroker = activeBroker
			}
			if targetBroker != nil && targetBroker.CancelActiveTurn() {
				server.logger.Info("Cancelled active turn on client request")
			}

		case "start_aside":
			payload := inbound.StartAside
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) {
				continue
			}

			var explicitFork uuid.UUID
			if payload.ForkPoint != "" {
				parsed, parseErr := uuid.Parse(payload.ForkPoint)
				if parseErr != nil {
					server.logger.Warn("Invalid fork_point UUID for start_aside", "fork_point", payload.ForkPoint, "error", parseErr)
					errBytes, mErr := facade.MarshalTelemetryEvent("aside", telemetry.Event{
						ID:        uuid.NewV7(),
						Type:      "error",
						Timestamp: time.Now(),
						Message:   fmt.Sprintf("Invalid fork_point UUID %q: %v", payload.ForkPoint, parseErr),
					})
					if mErr == nil {
						connectionManager.SendBytes(errBytes)
					}
					continue
				}
				explicitFork = parsed
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)

			asideAddr, forkPoint, err := server.turnManager.StartAsideBranch(connCtx, payload.SpaceID, payload.ChatID, explicitFork, broker)
			if err != nil {
				server.logger.Error("Failed starting aside branch", "space_id", payload.SpaceID, "chat_id", payload.ChatID, "error", err)
				server.emitAsideError(broker, fmt.Sprintf("Failed to start aside: %v", err))
				continue
			}

			startedBytes, marshalErr := facade.MarshalAsideStarted(payload.SpaceID, payload.ChatID, asideAddr.SubGraph.Name, forkPoint.String())
			if marshalErr != nil {
				server.logger.Error("Failed marshaling aside_started", "error", marshalErr)
			} else {
				broker.Emit("aside", startedBytes)
			}

			if strings.TrimSpace(payload.InitialPrompt) != "" || len(payload.ContextSources) > 0 {
				server.launchAsideTurn(broker, payload.SpaceID, payload.ChatID, asideAddr.SubGraph.Name, payload.InitialPrompt, session.TurnOptions{
					ContextStrategy: payload.ContextStrategy,
					ContextSources:  payload.ContextSources,
				})
			}

		case "submit_aside_prompt":
			payload := inbound.SubmitAsidePrompt
			if payload == nil ||
				!isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) ||
				!isValidPathSegment(payload.AsideBranch) ||
				(strings.TrimSpace(payload.Text) == "" && strings.TrimSpace(payload.AdditionalContext) == "" && len(payload.ContextSources) == 0) {
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)
			server.launchAsideTurn(broker, payload.SpaceID, payload.ChatID, payload.AsideBranch, payload.Text, session.TurnOptions{
				ContextStrategy:   payload.ContextStrategy,
				ModelOverride:     payload.ModelOverride,
				ThinkingOverride:  payload.ThinkingOverride,
				AdditionalContext: payload.AdditionalContext,
				ContextSources:    payload.ContextSources,
			})

		case "park_aside":
			payload := inbound.ParkAside
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) || !isValidPathSegment(payload.AsideBranch) {
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)
			if err := server.turnManager.ParkAsideBranch(connCtx, payload.SpaceID, payload.ChatID, payload.AsideBranch, broker); err != nil {
				server.logger.Warn("Failed parking aside branch",
					"space_id", payload.SpaceID,
					"chat_id", payload.ChatID,
					"aside_branch", payload.AsideBranch,
					"error", err,
				)
				server.emitAsideError(broker, fmt.Sprintf("Failed to park aside: %v", err))
			}

		case "rejoin_aside":
			payload := inbound.RejoinAside
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) || !isValidPathSegment(payload.AsideBranch) {
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)
			if broker.IsTurnActive() {
				server.logger.Warn("Rejected rejoin_aside while primary turn is still active",
					"space_id", payload.SpaceID,
					"chat_id", payload.ChatID,
					"aside_branch", payload.AsideBranch,
				)
				server.emitAsideError(broker, "Cannot rejoin aside while the primary turn is still running.")
				continue
			}

			rejoinCtx, acquired := broker.TryStartAsideTurnContext(payload.AsideBranch)
			if !acquired {
				server.logger.Warn("Rejected rejoin_aside while aside turn is still active",
					"space_id", payload.SpaceID,
					"chat_id", payload.ChatID,
					"aside_branch", payload.AsideBranch,
				)
				server.emitAsideError(broker, "Cannot rejoin aside while an aside turn is still running.")
				continue
			}

			go func(req facade.RejoinAside, rCtx context.Context, b *ChatBroker) {
				defer b.FinishAsideTurn(req.AsideBranch)
				res, err := server.turnManager.RejoinAsideBranch(rCtx, req.SpaceID, req.ChatID, req.AsideBranch, req.Mode, b)
				b.FinishAsideTurn(req.AsideBranch)
				if err != nil {
					server.logger.Error("Failed rejoining aside branch",
						"space_id", req.SpaceID,
						"chat_id", req.ChatID,
						"aside_branch", req.AsideBranch,
						"mode", req.Mode,
						"error", err,
					)
					server.emitAsideError(b, fmt.Sprintf("Failed to rejoin aside: %v", err))
					return
				}

				rejoinedBytes, marshalErr := facade.MarshalAsideRejoined(
					req.SpaceID,
					req.ChatID,
					res.JoinedBranch,
					res.ParentBranch,
					res.JoinNodeID.String(),
					res.Mode,
					res.Digests,
				)
				if marshalErr != nil {
					server.logger.Error("Failed marshaling aside_rejoined", "error", marshalErr)
					return
				}
				b.Emit("aside", rejoinedBytes)
			}(*payload, rejoinCtx, broker)

		case "cancel_aside_turn":
			var targetBroker *ChatBroker
			var asideBranch string
			if inbound.CancelAsideTurn != nil {
				asideBranch = inbound.CancelAsideTurn.AsideBranch
				if isValidWSChatCoordinate(inbound.CancelAsideTurn.SpaceID, inbound.CancelAsideTurn.ChatID) {
					targetBroker = server.getOrCreateBroker(inbound.CancelAsideTurn.SpaceID, inbound.CancelAsideTurn.ChatID)
				} else {
					targetBroker = activeBroker
				}
			} else {
				targetBroker = activeBroker
			}
			if targetBroker != nil && targetBroker.CancelAsideTurn(asideBranch) {
				server.logger.Info("Cancelled active aside turn on client request", "aside_branch", asideBranch)
			}

		case "load_history":
			payload := inbound.LoadHistory
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) {
				continue
			}

			if server.manager.GetService(payload.SpaceID) == nil {
				server.logger.Warn("Invalid space_id for load_history", "space_id", payload.SpaceID)
				continue
			}

			limit := payload.Limit
			if limit <= 0 {
				limit = 20
			}
			cursor := strings.TrimSpace(payload.Cursor)

			var broker *ChatBroker
			digestLimit := 0
			if cursor == "" {
				// Bind broker upfront on initial chat activation so ChatRuntimeState and any
				// parked gate prompt stream to the client immediately.
				broker = bindBroker(payload.SpaceID, payload.ChatID)
				digestLimit = payload.DigestLimit
				if digestLimit <= 0 {
					digestLimit = 10
				}
			}

			server.activateAndSendSyncHistory(connCtx, connectionManager, broker, payload.SpaceID, payload.ChatID, session.ActivationOptions{
				Cursor:      cursor,
				PageLimit:   limit,
				DigestLimit: digestLimit,
			})

		case "load_sub_graph":
			payload := inbound.LoadSubGraph
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) || !isValidPathSegment(payload.GraphID) {
				continue
			}

			service := server.manager.GetService(payload.SpaceID)
			if service == nil {
				server.logger.Warn("Invalid space_id for load_sub_graph", "space_id", payload.SpaceID)
				continue
			}

			bindBroker(payload.SpaceID, payload.ChatID)

			var chatAddress *thinkgraph.ChatAddress
			if thinkgraph.IsAsideSubGraph(payload.GraphID) {
				chatSession, sessErr := server.turnManager.GetSession(connCtx, payload.SpaceID, payload.ChatID)
				if sessErr != nil {
					server.logger.Error("Failed retrieving session for aside subgraph", "error", sessErr)
					continue
				}
				resolvedAddr, exists, resErr := chatSession.LookupBranchAddress(payload.GraphID)
				if resErr != nil || !exists {
					server.logger.Warn("Requested aside subgraph does not exist", "graph_id", payload.GraphID, "error", resErr)
					continue
				}
				chatAddress = resolvedAddr
			} else {
				var targetGraphID thinkgraph.GraphID
				if thinkgraph.IsFlowSubGraph(payload.GraphID) {
					uuidStr := strings.TrimPrefix(payload.GraphID, thinkgraph.FlowSubGraphPrefix)
					if parsedUUID, err := uuid.Parse(uuidStr); err == nil {
						targetGraphID = thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: parsedUUID}
					} else {
						server.logger.Warn("Invalid UUID in flow projection ID", "graph_id", payload.GraphID, "error", err)
						continue
					}
				} else if thinkgraph.IsEpicSubGraph(payload.GraphID) {
					uuidStr := strings.TrimPrefix(payload.GraphID, thinkgraph.EpicSubGraphPrefix)
					if parsedUUID, err := uuid.Parse(uuidStr); err == nil {
						targetGraphID = thinkgraph.GraphID{Prefix: thinkgraph.PrefixEpic, UUID: parsedUUID}
					} else {
						server.logger.Warn("Invalid UUID in epic projection ID", "graph_id", payload.GraphID, "error", err)
						continue
					}
				}

				chatAddress = &thinkgraph.ChatAddress{
					ChatID:    payload.ChatID,
					ProjectID: payload.SpaceID,
					SubGraph: thinkgraph.SubGraph{
						Name:    payload.GraphID,
						GraphID: targetGraphID,
					},
				}
			}

			if err := service.SyncGraphContext(connCtx, chatAddress); err != nil {
				server.logger.Error("Failed JIT sync during load_sub_graph", "error", err)
			}

			engine := thinkgraph.NewTraversalEngine(server.manager.GraphRepository())
			events, err := engine.GetFullTimeline(connCtx, chatAddress)
			if err != nil {
				server.logger.Error("Failed to fetch subgraph timeline", "error", err)
				continue
			}

			coordinate := facade.ProjectionCoordinate{SpaceID: payload.SpaceID, ChatID: payload.ChatID, ProjectionID: payload.GraphID}
			syncData, err := facade.MarshalSyncSubGraph(events, coordinate)
			if err != nil {
				server.logger.Error("Failed to marshal sync subgraph payload", "error", err)
				continue
			}
			connectionManager.SendBytes(syncData)

		case "fork_chat":
			payload := inbound.ForkChat
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) {
				continue
			}

			if server.manager.GetService(payload.SpaceID) == nil {
				server.logger.Warn("Invalid space_id for fork_chat", "space_id", payload.SpaceID)
				continue
			}

			targetID, err := uuid.Parse(payload.TargetEventID)
			if err != nil {
				server.logger.Error("Failed parsing target event ID for fork", "target_id", payload.TargetEventID, "error", err)
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)
			newTrackID, chatAddress, err := server.turnManager.ForkMainTrack(connCtx, payload.SpaceID, payload.ChatID, targetID, broker)
			if err != nil || chatAddress == nil {
				server.logger.Error("Failed forking main conversation track", "error", err)
				continue
			}

			server.activateAndSendSyncHistory(connCtx, connectionManager, broker, payload.SpaceID, payload.ChatID, session.ActivationOptions{
				Branch:      newTrackID,
				PageLimit:   20,
				DigestLimit: -1,
			})

		case "inline_edit":
			payload := inbound.InlineEdit
			if payload == nil || !isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) || strings.TrimSpace(payload.NewText) == "" {
				continue
			}

			targetID, err := uuid.Parse(payload.TargetEventID)
			if err != nil {
				server.logger.Error("Failed parsing target event ID for inline edit", "target_id", payload.TargetEventID, "error", err)
				continue
			}

			service := server.manager.GetService(payload.SpaceID)
			if service == nil {
				server.logger.Warn("Invalid space_id for inline_edit", "space_id", payload.SpaceID)
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)

			chatSession, err := server.turnManager.GetSession(connCtx, payload.SpaceID, payload.ChatID)
			if err != nil {
				server.logger.Error("Failed retrieving session for inline edit", "error", err)
				continue
			}

			chatAddress := chatSession.GetActiveAddress()
			if chatAddress == nil {
				continue
			}

			mut := thinkgraph.ContentMutation{
				BaseMutation: thinkgraph.BaseMutation{
					TargetID:  targetID,
					Type:      thinkgraph.MutationContent,
					Timestamp: time.Now().UTC(),
				},
				Content: payload.NewText,
			}
			if err := service.SaveMutation(connCtx, chatAddress, mut); err != nil {
				server.logger.Error("Failed saving mutation for inline edit", "error", err)
				continue
			}
			if service.Graph() != nil {
				if updated, getErr := service.Graph().GetNodes(connCtx, chatAddress, []string{targetID.String()}); getErr == nil && len(updated) > 0 {
					broker.StreamGraphEvent(chatAddress, updated[0])
				}
			}

		case "switch_branch":
			payload := inbound.SwitchBranch
			if payload == nil ||
				!isValidWSChatCoordinate(payload.SpaceID, payload.ChatID) ||
				!isValidPathSegment(payload.TargetBranch) ||
				strings.HasPrefix(payload.TargetBranch, ".") {
				continue
			}

			if server.manager.GetService(payload.SpaceID) == nil {
				server.logger.Warn("Invalid space_id for switch_branch", "space_id", payload.SpaceID)
				continue
			}

			broker := bindBroker(payload.SpaceID, payload.ChatID)

			chatSession, err := server.turnManager.GetSession(connCtx, payload.SpaceID, payload.ChatID)
			if err != nil {
				server.logger.Error("Failed retrieving session for switch branch", "error", err)
				continue
			}

			if err := chatSession.SetActiveBranch(payload.TargetBranch); err != nil {
				server.logger.Error("Failed updating meta on switch branch", "error", err)
				continue
			}

			server.activateAndSendSyncHistory(connCtx, connectionManager, broker, payload.SpaceID, payload.ChatID, session.ActivationOptions{
				Branch:      payload.TargetBranch,
				PageLimit:   20,
				DigestLimit: -1,
			})

		case "select_strategy":
			if inbound.SelectStrategy != nil {
				if activeBroker != nil {
					activeBroker.PushStrategy(inbound.SelectStrategy.StrategyID, inbound.SelectStrategy.AutoAccept, inbound.SelectStrategy.ChallengeRetention)
				} else {
					connectionManager.PushStrategy(inbound.SelectStrategy.StrategyID, inbound.SelectStrategy.AutoAccept, inbound.SelectStrategy.ChallengeRetention)
				}
			}

		case "review_decision":
			if inbound.ReviewDecision != nil {
				if activeBroker != nil {
					activeBroker.PushReviewDecision(
						inbound.ReviewDecision.Branch,
						inbound.ReviewDecision.Accepted,
						inbound.ReviewDecision.Reason,
						inbound.ReviewDecision.SelectedBranches...,
					)
				} else {
					connectionManager.PushReviewDecision(
						inbound.ReviewDecision.Branch,
						inbound.ReviewDecision.Accepted,
						inbound.ReviewDecision.Reason,
						inbound.ReviewDecision.SelectedBranches...,
					)
				}
			}

		case "approve_context":
			if inbound.ApproveContext != nil {
				decision := gate.ContextApprovalDecision{
					Approved:               inbound.ApproveContext.Approved,
					RetainedFilePaths:      inbound.ApproveContext.RetainedFilePaths,
					RetainedHistoryIndices: inbound.ApproveContext.RetainedHistoryIndices,
					RetainedDigestIndices:  inbound.ApproveContext.RetainedDigestIndices,
					BranchInstructions:     inbound.ApproveContext.BranchInstructions,
				}
				if activeBroker != nil {
					activeBroker.PushContextApproval(decision)
				} else {
					connectionManager.PushContextApproval(decision)
				}
			}

		case "scaffold_decision":
			if inbound.ScaffoldDecision != nil {
				decision := tools.ScaffoldApprovalDecision{
					Approved:         inbound.ScaffoldDecision.Approved,
					SelectedRuntime:  inbound.ScaffoldDecision.SelectedRuntime,
					LocalVerify:      inbound.ScaffoldDecision.LocalVerify,
					CustomConfigYAML: inbound.ScaffoldDecision.CustomConfigYAML,
				}
				if activeBroker != nil {
					activeBroker.PushScaffoldDecisionResult(decision)
				} else {
					connectionManager.PushScaffoldDecisionResult(decision)
				}
			}

		case "phase_gate_decision":
			if inbound.PhaseGateDecision != nil && activeBroker != nil {
				activeBroker.PushPhaseGateDecision(flows.PhaseGateDecision{
					Action:   inbound.PhaseGateDecision.Action,
					Guidance: inbound.PhaseGateDecision.Guidance,
				})
			}

		case "pause_phase_gate":
			if inbound.PausePhaseGate != nil && activeBroker != nil {
				activeBroker.SetPhaseGatePaused(inbound.PausePhaseGate.Paused)
			}

		case "plan_review_decision":
			if inbound.PlanReviewDecision != nil && activeBroker != nil {
				activeBroker.PushPlanReviewDecision(*inbound.PlanReviewDecision)
			}

		case "flow_recovery_decision":
			if inbound.FlowRecoveryDecision != nil && activeBroker != nil {
				activeBroker.PushFlowRecoveryDecision(flows.NodeRecoveryDecision{
					Action:           inbound.FlowRecoveryDecision.Action,
					TargetPackageIDs: inbound.FlowRecoveryDecision.TargetPackageIDs,
					Guidance:         inbound.FlowRecoveryDecision.Guidance,
					AgentCount:       inbound.FlowRecoveryDecision.AgentCount,
				})
			}

		case "model_fallback_decision":
			if inbound.ModelFallbackDecision != nil && activeBroker != nil {
				activeBroker.PushModelFallbackDecision(gate.ModelFallbackDecision{
					Action: inbound.ModelFallbackDecision.Action,
					Scope:  inbound.ModelFallbackDecision.Scope,
				})
			}
		}
	}
}