package api

import (
	"net/http"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func (api *ManagementAPI) handleGetSpaceSettings(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	settings, err := api.manager.GetSpaceSettings(spaceID)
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

func (api *ManagementAPI) handleUpdateSpaceSettings(w http.ResponseWriter, r *http.Request) {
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

	if err := api.manager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		*s = incoming
	}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	updated, err := api.manager.GetSpaceSettings(spaceID)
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

func (api *ManagementAPI) handleGetSpaceShortcuts(w http.ResponseWriter, r *http.Request) {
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

	targetThinkState := strings.TrimSpace(r.URL.Query().Get("think_state"))
	if targetThinkState == "" && chatID != "" {
		if meta, err := api.manager.GetChatMeta(spaceID, chatID); err == nil && meta.ActiveThinkState != "" {
			targetThinkState = meta.ActiveThinkState
		}
	}
	if targetThinkState == "" {
		if state, err := api.manager.GetSpaceState(spaceID); err == nil && state.ThinkState != "" {
			targetThinkState = state.ThinkState
		}
	}
	if targetThinkState == "" {
		targetThinkState = "intake"
	}

	allowGuidedEpic := true
	allowAgenticEpic := false
	challengeDisabledBySpace := false
	if api.manager != nil {
		if settings, err := api.manager.GetSpaceSettings(spaceID); err == nil {
			allowGuidedEpic = settings.AllowGuidedEpic
			allowAgenticEpic = settings.AllowAgenticEpic
			challengeDisabledBySpace = thinkstate.NormalizeChallengeTrigger(
				thinkstate.ChallengeTrigger(settings.ChallengeTrigger),
			) == thinkstate.ChallengeTriggerOff
		}
	}

	effectiveRegistry := api.registry
	if effectiveRegistry != nil && api.manager != nil {
		if resolved, err := effectiveRegistry.ResolveForChat(api.manager.WorkspaceRoot(), spaceID, chatID); err == nil && resolved != nil {
			effectiveRegistry = resolved
		}
	}

	catalog := facade.SpaceShortcutsCatalog{
		ThinkState: targetThinkState,
	}
	if effectiveRegistry != nil {
		if cfg, ok := effectiveRegistry.GetConfig(targetThinkState); ok {
			catalog.HasChatRole = cfg.HasChatRole()
			if len(cfg.Shortcuts) > 0 {
				catalog.Shortcuts = append([]thinkstate.ShortcutConfig(nil), cfg.Shortcuts...)
			}
		}
		if ts, ok := effectiveRegistry.GetThinkState(targetThinkState); ok && thinkstate.ResolveChallenger(ts) != nil {
			catalog.SupportsChallenge = true
			catalog.DefaultChallengeTrigger = string(ts.Config().Challenge.DefaultTrigger)
			catalog.DefaultChallengeRetention = string(ts.Config().Challenge.DefaultRetention)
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
