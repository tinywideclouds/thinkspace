package session

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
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

func (e *SystemEngine) scaffoldOrWriteThinkStateYAML(
	targetThinkState string,
	customYAML string,
) (config.ScaffoldResult, bool, error) {
	if e == nil || e.registry == nil || e.workspaceService == nil || e.session == nil {
		return config.ScaffoldResult{}, false, nil
	}
	root := e.workspaceService.WorkspaceRoot()
	if root == "" || e.session.SpaceID == "" {
		return config.ScaffoldResult{}, false, nil
	}
	configsDir := filepath.Join(root, e.session.SpaceID, "chats", thinkspace.ConfigsLocation)

	if trimmedCustom := strings.TrimSpace(customYAML); trimmedCustom != "" {
		parsed, parseErr := config.ParseConfigBytes([]byte(trimmedCustom))
		if parseErr != nil {
			return config.ScaffoldResult{}, false, fmt.Errorf("invalid custom %s.yaml configuration: %w", targetThinkState, parseErr)
		}
		if _, ok := parsed.ThinkStates[targetThinkState]; !ok {
			return config.ScaffoldResult{}, false, fmt.Errorf("custom configuration must define top-level ThinkState key %q", targetThinkState)
		}
		if err := os.MkdirAll(configsDir, 0755); err != nil {
			return config.ScaffoldResult{}, false, err
		}
		destPath := filepath.Join(configsDir, targetThinkState+".yaml")
		action := config.ScaffoldActionCreated
		if _, statErr := os.Stat(destPath); statErr == nil {
			action = config.ScaffoldActionUpgraded
		}
		payload := trimmedCustom
		if !strings.HasSuffix(payload, "\n") {
			payload += "\n"
		}
		if err := os.WriteFile(destPath, []byte(payload), 0644); err != nil {
			return config.ScaffoldResult{}, false, err
		}
		return config.ScaffoldResult{
			Path:   destPath,
			Action: action,
		}, true, nil
	}

	res, found, err := e.registry.ScaffoldThinkStateConfig(e.logger, configsDir, targetThinkState)
	if err != nil {
		if e.logger != nil {
			e.logger.Warn("failed lazily scaffolding ThinkState YAML on transition",
				"space_id", e.session.SpaceID,
				"think_state", targetThinkState,
				"error", err,
			)
		}
		return config.ScaffoldResult{}, false, nil
	}
	return res, found, nil
}

func (e *SystemEngine) persistSpaceRuntimeChoice(
	targetThinkState string,
	targetCfg thinkstate.Config,
	selectedRuntime thinkstate.Runtime,
	localVerify thinkstate.LocalVerifyLevel,
) {
	if e == nil || e.session == nil || e.session.workspaceManager == nil || e.session.SpaceID == "" {
		return
	}
	normRuntime := thinkstate.NormalizeRuntime(selectedRuntime)
	normVerify := thinkstate.NormalizeVerifyLevel(localVerify)
	rootID := e.session.SourceRoot()

	if normRuntime != thinkstate.RuntimeUnspecified {
		if _, err := e.session.workspaceManager.UpdateRoot(e.session.SpaceID, rootID, func(r *thinkspace.SourceRoot) {
			r.Runtime = normRuntime
		}); err != nil && e.logger != nil {
			e.logger.Warn("failed persisting source root runtime on transition",
				"space_id", e.session.SpaceID,
				"root_id", rootID,
				"runtime", normRuntime,
				"error", err,
			)
		}
	}

	effectiveRuntime := normRuntime
	if effectiveRuntime == thinkstate.RuntimeUnspecified {
		if st, err := e.session.workspaceManager.GetSpaceState(e.session.SpaceID); err == nil {
			effectiveRuntime = st.EffectiveRoot(rootID).EffectiveRuntime(targetCfg.EffectiveRuntime())
		} else {
			effectiveRuntime = targetCfg.EffectiveRuntime()
		}
	}

	desiredLocalVerify := normVerify
	if desiredLocalVerify == thinkstate.VerifyLevelUnspecified && effectiveRuntime == thinkstate.RuntimeLocal && targetCfg.HasToolchain() {
		desiredLocalVerify = targetCfg.EffectiveDefaultLocalVerify()
	}

	shouldPersist := normRuntime != thinkstate.RuntimeUnspecified ||
		desiredLocalVerify != thinkstate.VerifyLevelUnspecified ||
		targetThinkState != "intake"
	if !shouldPersist {
		return
	}

	if err := e.session.workspaceManager.UpdateSpaceState(e.session.SpaceID, func(st *thinkspace.SpaceState) {
		if strings.TrimSpace(st.ThinkState) == "" || st.ThinkState == "intake" {
			st.ThinkState = targetThinkState
		}
		st.AddThinkStateToRoot(rootID, targetThinkState)
		if effectiveRuntime == thinkstate.RuntimeLocal && desiredLocalVerify != thinkstate.VerifyLevelUnspecified {
			st.SetThinkStateLocalVerify(targetThinkState, desiredLocalVerify)
		}
	}); err != nil && e.logger != nil {
		e.logger.Warn("failed persisting ThinkState policy on transition",
			"space_id", e.session.SpaceID,
			"root_id", rootID,
			"think_state", targetThinkState,
			"local_verify", desiredLocalVerify,
			"error", err,
		)
	}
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
	targetCfg := targetSpace.Config()

	// Persist SourceRoot runtime ("local" vs "container") and per-ThinkState LocalVerifyLevel
	// BEFORE Initialize so WorkbenchRouter routes Initialize to local disk or containerized workbench.
	e.persistSpaceRuntimeChoice(targetThinkState, targetCfg, sig.SelectedRuntime, sig.LocalVerify)

	scaffoldRes, hasScaffoldedYAML, yamlErr := e.scaffoldOrWriteThinkStateYAML(targetThinkState, sig.CustomConfigYAML)
	if yamlErr != nil {
		if sink != nil {
			sink.StreamTextChunk(address, turnID, fmt.Sprintf("\n\n⚠️ **Configuration Error:** %v\n", yamlErr))
		}
		return nil, yamlErr
	}

	effectiveReg := e.session.resolveEffectiveRegistry(address)
	if effectiveReg != nil {
		if resolvedTarget, rOk := effectiveReg.GetThinkState(targetThinkState); rOk && resolvedTarget != nil {
			targetSpace = resolvedTarget
		}
	}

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
	initCtx := thinkstate.WithVerifyLevel(ctx, e.session.effectiveVerifyLevel(effectiveReg))

	if !hasInitialized {
		if initErr := targetSpace.Initialize(initCtx, workspaceFS); initErr != nil {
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
			if scaffoldRes.BackupPath != "" {
				transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Upgraded %s.yaml (previous version backed up to %s).", targetThinkState, targetThinkState, filepath.ToSlash(scaffoldRes.BackupPath))
			} else {
				transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Updated %s.yaml at %s.", targetThinkState, targetThinkState, displayPath)
			}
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
	if normRuntime := thinkstate.NormalizeRuntime(sig.SelectedRuntime); normRuntime != thinkstate.RuntimeUnspecified {
		sysEv.Metadata["runtime"] = string(normRuntime)
	}
	if normLvl := thinkstate.NormalizeVerifyLevel(sig.LocalVerify); normLvl != thinkstate.VerifyLevelUnspecified {
		sysEv.Metadata["local_verify"] = string(normLvl)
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