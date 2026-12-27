package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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
) (thinkstate.Runtime, thinkstate.LocalVerifyLevel) {
	normRuntime := thinkstate.NormalizeRuntime(selectedRuntime)
	normVerify := thinkstate.NormalizeVerifyLevel(localVerify)
	if e == nil || e.session == nil || e.session.workspaceManager == nil || e.session.SpaceID == "" {
		return normRuntime, normVerify
	}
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
		return effectiveRuntime, desiredLocalVerify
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

	return effectiveRuntime, desiredLocalVerify
}

func formatTransitionPillLabel(
	targetThinkState string,
	effectiveRuntime thinkstate.Runtime,
	effectiveVerify thinkstate.LocalVerifyLevel,
) string {
	var parts []string
	if normRT := thinkstate.NormalizeRuntime(effectiveRuntime); normRT != thinkstate.RuntimeUnspecified {
		parts = append(parts, string(normRT))
	}
	if normVerify := thinkstate.NormalizeVerifyLevel(effectiveVerify); normVerify != thinkstate.VerifyLevelUnspecified {
		parts = append(parts, "verify: "+string(normVerify))
	}
	if len(parts) > 0 {
		return fmt.Sprintf("Scaffolded %s ThinkState (%s)", targetThinkState, strings.Join(parts, " · "))
	}
	return fmt.Sprintf("Transitioned workspace to %s ThinkState", targetThinkState)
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
		return nil, fmt.Errorf("think state %q does not exist in registry", targetThinkState)
	}
	targetCfg := targetSpace.Config()

	// Persist SourceRoot runtime ("local" vs "container") and per-ThinkState LocalVerifyLevel
	// BEFORE Initialize so WorkbenchRouter routes Initialize to local disk or containerized workbench.
	effectiveRuntime, effectiveVerify := e.persistSpaceRuntimeChoice(
		targetThinkState,
		targetCfg,
		sig.SelectedRuntime,
		sig.LocalVerify,
	)

	scaffoldRes, hasScaffoldedYAML, yamlErr := e.scaffoldOrWriteThinkStateYAML(targetThinkState, sig.CustomConfigYAML)
	if yamlErr != nil {
		return nil, yamlErr
	}

	effectiveReg := e.session.resolveEffectiveRegistry(address)
	if effectiveReg != nil {
		if resolvedTarget, rOk := effectiveReg.GetThinkState(targetThinkState); rOk && resolvedTarget != nil {
			targetSpace = resolvedTarget
			targetCfg = targetSpace.Config()
		}
	}

	e.session.mu.Lock()
	previousThinkState := e.session.Meta.ActiveThinkState
	hasInitialized := slices.Contains(e.session.Meta.InitializedThinkStates, targetThinkState)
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

	var displayPath, backupDisplayPath, configAction string
	if hasScaffoldedYAML && scaffoldRes.Path != "" {
		displayPath = filepath.ToSlash(scaffoldRes.Path)
		configAction = string(scaffoldRes.Action)
		if scaffoldRes.BackupPath != "" {
			backupDisplayPath = filepath.ToSlash(scaffoldRes.BackupPath)
		}
	}

	transitionMsg := fmt.Sprintf("Workspace transitioned to %s thinkstate.", targetThinkState)
	if displayPath != "" {
		switch scaffoldRes.Action {
		case config.ScaffoldActionCreated:
			transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Scaffolded %s.yaml — edit anytime at: %s", targetThinkState, targetThinkState, displayPath)
		case config.ScaffoldActionUpgraded:
			if backupDisplayPath != "" {
				transitionMsg = fmt.Sprintf("Workspace transitioned to %s. Upgraded %s.yaml (previous version backed up to %s).", targetThinkState, targetThinkState, backupDisplayPath)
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

	// 1. Append full audit record onto the isolated "system" subgraph.
	sysAddress := e.session.GetSystemAddress()
	sysContent := fmt.Sprintf("Workspace transitioned to %s", targetThinkState)
	if displayPath != "" {
		sysContent = fmt.Sprintf("Workspace transitioned to %s (config: %s)", targetThinkState, displayPath)
	}
	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, sysContent)
	if catalystID != uuid.Nil() {
		sysEv.Edges = map[string]string{"parent_id": catalystID.String()}
	}
	if displayPath != "" {
		sysEv.Metadata["config_path"] = displayPath
		sysEv.Metadata["config_action"] = configAction
	}
	if normRuntime := thinkstate.NormalizeRuntime(effectiveRuntime); normRuntime != thinkstate.RuntimeUnspecified {
		sysEv.Metadata["runtime"] = string(normRuntime)
	}
	if normLvl := thinkstate.NormalizeVerifyLevel(effectiveVerify); normLvl != thinkstate.VerifyLevelUnspecified {
		sysEv.Metadata["local_verify"] = string(normLvl)
	}
	if err := e.broadcaster.AppendAndStream(ctx, sysAddress, sysEv, nil); err != nil {
		return nil, fmt.Errorf("appending transition system event: %w", err)
	}

	// 2. Append durable, inspectable EventThinkStateTransition pill onto the active conversation track
	// (instead of an ephemeral StreamTextChunk that disappears on reload and leaves an orphan node ID).
	if address != nil {
		pillPayload := thinkgraph.ThinkStateTransition{
			FromThinkState:      previousThinkState,
			ToThinkState:        targetThinkState,
			SourceRoot:          e.session.SourceRoot(),
			Runtime:             string(thinkstate.NormalizeRuntime(effectiveRuntime)),
			LocalVerify:         string(thinkstate.NormalizeVerifyLevel(effectiveVerify)),
			ConfigPath:          displayPath,
			ConfigAction:        configAction,
			BackupPath:          backupDisplayPath,
			ScaffoldDirectories: slices.Clone(targetCfg.ScaffoldDirectories),
			SystemEventID:       sysEv.ID,
		}
		pillBytes, marshalErr := json.Marshal(pillPayload)
		if marshalErr != nil {
			return nil, fmt.Errorf("marshaling thinkstate transition pill: %w", marshalErr)
		}

		pillEv := thinkgraph.NewEvent(
			thinkgraph.EventThinkStateTransition,
			formatTransitionPillLabel(targetThinkState, effectiveRuntime, effectiveVerify),
		)
		pillEv.Data = pillBytes
		if catalystID != uuid.Nil() {
			pillEv.Edges = map[string]string{"parent_id": catalystID.String()}
		}
		pillEv.Metadata["event_kind"] = string(thinkgraph.EventThinkStateTransition)
		pillEv.Metadata["from_think_state"] = previousThinkState
		pillEv.Metadata["to_think_state"] = targetThinkState
		pillEv.Metadata["source_root"] = e.session.SourceRoot()
		pillEv.Metadata["system_event_id"] = sysEv.ID.String()
		if pillPayload.Runtime != "" {
			pillEv.Metadata["runtime"] = pillPayload.Runtime
		}
		if pillPayload.LocalVerify != "" {
			pillEv.Metadata["local_verify"] = pillPayload.LocalVerify
		}
		if displayPath != "" {
			pillEv.Metadata["config_path"] = displayPath
			pillEv.Metadata["config_action"] = configAction
		}
		if backupDisplayPath != "" {
			pillEv.Metadata["backup_path"] = backupDisplayPath
		}

		if err := e.broadcaster.AppendAndStream(ctx, address, pillEv, sink); err != nil {
			return nil, fmt.Errorf("appending transition pill event: %w", err)
		}
	}

	// 3. Preserve catalyst prompt transition metadata for backwards-compatible prompt badges.
	if catalystID != uuid.Nil() {
		metaMap := map[string]string{"transitioned_to": targetThinkState}
		if displayPath != "" {
			metaMap["config_path"] = displayPath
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