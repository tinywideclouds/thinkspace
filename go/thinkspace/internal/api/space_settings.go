package api

import (
	"fmt"
	"net/http"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type broadcasterEventSink struct {
	broadcaster GraphEventBroadcaster
}

func (s broadcasterEventSink) StreamTextChunk(*thinkgraph.ChatAddress, uuid.UUID, string) {}
func (s broadcasterEventSink) StreamGraphEvent(addr *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if s.broadcaster != nil {
		s.broadcaster.BroadcastGraphEvent(addr, node)
	}
}

// SpaceSettingsAPI serves space-level workflow settings, space-scoped model catalogs,
// 3-speed graph strategy presets/tailoring, and ThinkState/SourceRoot-scoped shortcut/slash catalogs.
type SpaceSettingsAPI struct {
	registry    *config.Registry
	manager     *thinkspace.ServiceManager
	modelClient llm.ModelClient
	broadcaster GraphEventBroadcaster
}

func NewSpaceSettingsAPI(registry *config.Registry, manager *thinkspace.ServiceManager) *SpaceSettingsAPI {
	return &SpaceSettingsAPI{
		registry: registry,
		manager:  manager,
	}
}

func (s *SpaceSettingsAPI) SetModelClient(client llm.ModelClient) {
	if s != nil {
		s.modelClient = client
	}
}

func (s *SpaceSettingsAPI) SetGraphBroadcaster(b GraphEventBroadcaster) {
	if s != nil {
		s.broadcaster = b
	}
}

func (s *SpaceSettingsAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/settings", s.handleGetSpaceSettings)
	mux.HandleFunc("PUT /api/spaces/{space_id}/settings", s.handleUpdateSpaceSettings)
	mux.HandleFunc("GET /api/spaces/{space_id}/models", s.handleGetSpaceModels)
	mux.HandleFunc("GET /api/spaces/{space_id}/shortcuts", s.handleGetSpaceShortcuts)
	mux.HandleFunc("GET /api/spaces/{space_id}/strategies", s.handleGetSpaceStrategies)
	mux.HandleFunc("POST /api/spaces/{space_id}/strategies", s.handleApplySpaceStrategy)
}

func resolveGraphStrategyFromRegistry(reg *config.Registry) facade.GraphStrategyConfig {
	out := facade.GraphStrategyConfig{
		TaggingProfile: "cohesive",
		DigestProfile:  "continuous",
		Cadence:        config.TagCadenceOnAction,
		AutoStampEpoch: true,
		FastDepth:      2,
	}
	if reg == nil {
		return out
	}
	graphCfg, hasGraph, err := reg.GraphRules()
	if err != nil || !hasGraph {
		return out
	}
	tagProf := graphCfg.Tagging.ResolveProfile("")
	digProf := graphCfg.Digest.ResolveProfile("", thinkstate.MemoryConfig{})
	if tagProf.ID != "" {
		out.TaggingProfile = tagProf.ID
	}
	if digProf.ID != "" {
		out.DigestProfile = digProf.ID
	}
	out.Cadence = tagProf.Cadence
	out.AutoStampEpoch = tagProf.AutoStampEpoch
	out.FastDepth = tagProf.FastDepth
	return out
}

func buildComposerModePresets(cfg thinkstate.Config) []facade.ComposerModePreset {
	hasChat := cfg.HasChatRole()
	mgrSpec := cfg.RoleModelSpec("manager")
	mgrStrategy := string(cfg.RoleBundleStrategy("manager", false, ""))

	autoDesc := fmt.Sprintf("Route directly to Lead Architect (%s)", mgrSpec.Name)
	autoDefaultStrategy := mgrStrategy
	if hasChat {
		chatSpec := cfg.RoleModelSpec("chat")
		autoDefaultStrategy = string(cfg.RoleBundleStrategy("chat", false, ""))
		autoDesc = fmt.Sprintf("Fast Chat (%s) with automatic escalation to Architect (%s)", chatSpec.Name, mgrSpec.Name)
	}

	presets := []facade.ComposerModePreset{
		{
			ID:              "auto",
			Label:           "Auto",
			Description:     autoDesc,
			Role:            "",
			DefaultStrategy: autoDefaultStrategy,
		},
	}

	if hasChat {
		chatSpec := cfg.RoleModelSpec("chat")
		chatStrategy := string(cfg.RoleBundleStrategy("chat", false, ""))
		presets = append(presets, facade.ComposerModePreset{
			ID:              "chat",
			Label:           "Chat",
			Description:     "Fast conversational advisor without automatic Architect escalation",
			Role:            "chat",
			Model:           chatSpec.Name,
			Thinking:        chatSpec.Thinking,
			DefaultStrategy: chatStrategy,
		})
	}

	presets = append(presets, facade.ComposerModePreset{
		ID:              "architect",
		Label:           "Architect",
		Description:     "Deep architectural reasoning, planning, and workspace delegation",
		Role:            "manager",
		Model:           mgrSpec.Name,
		Thinking:        mgrSpec.Thinking,
		DefaultStrategy: mgrStrategy,
	})

	return presets
}

func (s *SpaceSettingsAPI) handleGetSpaceSettings(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	settings, err := s.manager.GetSpaceSettings(spaceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTSpaceSettings(settings)
	if err != nil {
		http.Error(w, "Failed to encode space settings", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *SpaceSettingsAPI) handleUpdateSpaceSettings(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid settings payload", http.StatusBadRequest)
		return
	}
	incoming, err := facade.UnmarshalRESTSpaceSettings(body)
	if err != nil {
		http.Error(w, "Invalid settings payload", http.StatusBadRequest)
		return
	}

	if err := s.manager.UpdateSpaceSettings(spaceID, func(st *thinkspace.SpaceSettings) {
		*st = incoming
	}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	updated, err := s.manager.GetSpaceSettings(spaceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTSpaceSettings(updated)
	if err != nil {
		http.Error(w, "Failed to encode updated space settings", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *SpaceSettingsAPI) handleGetSpaceModels(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}

	effectiveRegistry := s.registry
	if effectiveRegistry != nil && s.manager != nil {
		if resolved, err := effectiveRegistry.ResolveForChat(s.manager.WorkspaceRoot(), spaceID, ""); err == nil && resolved != nil {
			effectiveRegistry = resolved
		}
	}

	catalog := facade.SpaceModelsCatalog{
		DefaultRouter: "off",
	}
	if effectiveRegistry != nil {
		catalog.AvailableModels = effectiveRegistry.AvailableModels()
		catalog.DefaultRouter = effectiveRegistry.DefaultRouterMode()
	}

	data, err := facade.MarshalRESTSpaceModels(catalog)
	if err != nil {
		http.Error(w, "Failed to encode space models catalog", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *SpaceSettingsAPI) handleGetSpaceShortcuts(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}

	chatID := strings.TrimSpace(r.URL.Query().Get("chat_id"))
	if chatID != "" && !isValidPathSegment(chatID) {
		http.Error(w, "Invalid chat_id", http.StatusBadRequest)
		return
	}

	rawRoot := strings.TrimSpace(r.URL.Query().Get("root"))
	if rawRoot == "" {
		rawRoot = strings.TrimSpace(r.URL.Query().Get("source_root"))
	}
	if rawRoot != "" && (!isValidPathSegment(rawRoot) || rawRoot == "chats" || strings.HasPrefix(rawRoot, ".")) {
		http.Error(w, "Invalid root", http.StatusBadRequest)
		return
	}

	var spaceState thinkspace.SpaceState
	if s.manager != nil {
		if st, err := s.manager.GetSpaceState(spaceID); err == nil {
			spaceState = st
		}
	}

	var chatMeta thinkspace.ChatMeta
	hasChatMeta := false
	if chatID != "" && s.manager != nil {
		if meta, err := s.manager.GetChatMeta(spaceID, chatID); err == nil {
			chatMeta = meta
			hasChatMeta = true
		}
	}

	targetRoot := thinkspace.DefaultSourceRootID
	if rawRoot != "" {
		targetRoot = thinkspace.NormalizeSourceRootID(rawRoot)
	} else if hasChatMeta {
		targetRoot = chatMeta.EffectiveSourceRoot()
	}

	targetThinkState := strings.TrimSpace(r.URL.Query().Get("think_state"))
	if targetThinkState == "" && hasChatMeta && chatMeta.ActiveThinkState != "" {
		targetThinkState = chatMeta.ActiveThinkState
	}
	if targetThinkState == "" {
		if rootCfg, ok := spaceState.Root(targetRoot); ok && len(rootCfg.ThinkStates) > 0 {
			targetThinkState = rootCfg.ThinkStates[0]
		}
	}
	if targetThinkState == "" && spaceState.ThinkState != "" {
		targetThinkState = spaceState.ThinkState
	}
	if targetThinkState == "" {
		targetThinkState = "intake"
	}

	allowGuidedEpic := true
	allowAgenticEpic := false
	challengeDisabledBySpace := false
	if s.manager != nil {
		if settings, err := s.manager.GetSpaceSettings(spaceID); err == nil {
			allowGuidedEpic = settings.AllowGuidedEpic
			allowAgenticEpic = settings.AllowAgenticEpic
			challengeDisabledBySpace = thinkstate.NormalizeChallengeTrigger(
				thinkstate.ChallengeTrigger(settings.ChallengeTrigger),
			) == thinkstate.ChallengeTriggerOff
		}
	}

	effectiveRegistry := s.registry
	if effectiveRegistry != nil && s.manager != nil {
		if resolved, err := effectiveRegistry.ResolveForChat(s.manager.WorkspaceRoot(), spaceID, chatID); err == nil && resolved != nil {
			effectiveRegistry = resolved
		}
	}

	catalog := facade.SpaceShortcutsCatalog{
		SourceRoot: targetRoot,
		ThinkState: targetThinkState,
	}
	if effectiveRegistry != nil {
		if cfg, ok := effectiveRegistry.GetConfig(targetThinkState); ok {
			catalog.HasChatRole = cfg.HasChatRole()
			if len(cfg.Shortcuts) > 0 {
				catalog.Shortcuts = append([]thinkstate.ShortcutConfig(nil), cfg.Shortcuts...)
			}
			catalog.ModePresets = buildComposerModePresets(cfg)
		}
		if ts, ok := effectiveRegistry.GetThinkState(targetThinkState); ok && thinkstate.ResolveChallenger(ts) != nil {
			tsCfg := ts.Config()
			verifyLevel := spaceState.EffectiveRootVerifyLevel(targetRoot, targetThinkState, tsCfg)
			if tsCfg.Challenge.CanRunAtLevel(verifyLevel) {
				catalog.SupportsChallenge = true
			}
			catalog.DefaultChallengeTrigger = string(tsCfg.Challenge.DefaultTrigger)
			catalog.DefaultChallengeRetention = string(tsCfg.Challenge.DefaultRetention)
		}

		slashReg := effectiveRegistry.SlashRegistryForThinkState(targetThinkState)
		catalog.Commands = slashReg.Available(flows.SlashGateContext{
			ThinkState:        targetThinkState,
			HasChatRole:       catalog.HasChatRole,
			SupportsChallenge: catalog.SupportsChallenge && !challengeDisabledBySpace,
			AllowGuidedEpic:   allowGuidedEpic,
			AllowAgenticEpic:  allowAgenticEpic,
		})
	}

	data, err := facade.MarshalRESTSpaceShortcuts(catalog)
	if err != nil {
		http.Error(w, "Failed to encode space shortcuts", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *SpaceSettingsAPI) handleGetSpaceStrategies(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chatID := strings.TrimSpace(r.URL.Query().Get("chat_id"))
	if chatID != "" && (!isValidPathSegment(chatID) || chatID == thinkspace.ConfigsLocation || strings.HasPrefix(chatID, ".")) {
		http.Error(w, "Invalid chat_id", http.StatusBadRequest)
		return
	}

	spaceReg := s.registry
	effectiveReg := s.registry
	if s.registry != nil && s.manager != nil {
		wsRoot := s.manager.WorkspaceRoot()
		if resolvedSpace, err := s.registry.ResolveForChat(wsRoot, spaceID, ""); err == nil && resolvedSpace != nil {
			spaceReg = resolvedSpace
			effectiveReg = resolvedSpace
		}
		if chatID != "" {
			if resolvedChat, err := s.registry.ResolveForChat(wsRoot, spaceID, chatID); err == nil && resolvedChat != nil {
				effectiveReg = resolvedChat
			}
		}
	}

	cat := facade.SpaceStrategiesCatalog{
		SpaceStrategy:     resolveGraphStrategyFromRegistry(spaceReg),
		EffectiveStrategy: resolveGraphStrategyFromRegistry(effectiveReg),
		Presets:           session.BuiltInStrategyPresets(),
	}

	data, err := facade.MarshalRESTSpaceStrategiesCatalog(cat)
	if err != nil {
		http.Error(w, "Failed to encode strategies catalog", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (s *SpaceSettingsAPI) handleApplySpaceStrategy(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	if s == nil || s.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req, err := facade.UnmarshalRESTApplyStrategyRequest(body)
	if err != nil {
		http.Error(w, "Invalid ApplyStrategyRequest payload", http.StatusBadRequest)
		return
	}
	if req.ChatID != "" && (!isValidPathSegment(req.ChatID) || req.ChatID == thinkspace.ConfigsLocation || strings.HasPrefix(req.ChatID, ".")) {
		http.Error(w, "Invalid chat_id", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.UserIntent) != "" && s.modelClient == nil {
		http.Error(w, "Strategy tailoring LLM client is not configured on this server", http.StatusServiceUnavailable)
		return
	}

	var sink gate.EventSink
	if s.broadcaster != nil {
		sink = broadcasterEventSink{broadcaster: s.broadcaster}
	}

	configurator := session.NewStrategyConfigurator(nil, s.registry, s.manager, s.modelClient)
	res, err := configurator.Apply(r.Context(), session.ApplyStrategyRequest{
		SpaceID:        spaceID,
		ChatID:         req.ChatID,
		Scope:          req.Scope,
		PresetID:       req.PresetID,
		TaggingProfile: req.TaggingProfile,
		DigestProfile:  req.DigestProfile,
		PinnedTags:     req.PinnedTags,
		UserIntent:     req.UserIntent,
		Sink:           sink,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTApplyStrategyResponse(res)
	if err != nil {
		http.Error(w, "Failed to encode strategy response", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}