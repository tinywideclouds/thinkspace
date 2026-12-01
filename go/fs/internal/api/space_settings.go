package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// SpaceShortcutsResponse exposes the active ThinkState's role configuration, adversarial capability,
// legacy shortcuts list, and unified slash command catalog.
type SpaceShortcutsResponse struct {
	ThinkState                string                      `json:"thinkState"`
	HasChatRole               bool                        `json:"hasChatRole"`
	SupportsChallenge         bool                        `json:"supportsChallenge"`
	DefaultChallengeTrigger   string                      `json:"defaultChallengeTrigger,omitempty"`
	DefaultChallengeRetention string                      `json:"defaultChallengeRetention,omitempty"`
	Shortcuts                 []thinkstate.ShortcutConfig `json:"shortcuts"`
	Commands                  []flows.SlashCommand        `json:"commands"`
}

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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(settings); err != nil {
		http.Error(w, "Failed to encode space settings", http.StatusInternalServerError)
	}
}

func (api *ManagementAPI) handleUpdateSpaceSettings(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	var incoming thinkspace.SpaceSettings
	if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(updated); err != nil {
		http.Error(w, "Failed to encode updated space settings", http.StatusInternalServerError)
	}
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

	resp := SpaceShortcutsResponse{
		ThinkState: targetThinkState,
		Shortcuts:  []thinkstate.ShortcutConfig{},
		Commands:   []flows.SlashCommand{},
	}
	if effectiveRegistry != nil {
		if cfg, ok := effectiveRegistry.GetConfig(targetThinkState); ok {
			resp.HasChatRole = cfg.HasChatRole()
			if len(cfg.Shortcuts) > 0 {
				resp.Shortcuts = append([]thinkstate.ShortcutConfig(nil), cfg.Shortcuts...)
			}
		}
		if ts, ok := effectiveRegistry.GetThinkState(targetThinkState); ok && thinkstate.ResolveChallenger(ts) != nil {
			resp.SupportsChallenge = true
			resp.DefaultChallengeTrigger = string(ts.Config().Challenge.DefaultTrigger)
			resp.DefaultChallengeRetention = string(ts.Config().Challenge.DefaultRetention)
		}

		slashReg := effectiveRegistry.SlashRegistryForThinkState(targetThinkState)
		resp.Commands = slashReg.Available(flows.SlashGateContext{
			ThinkState:        targetThinkState,
			HasChatRole:       resp.HasChatRole,
			SupportsChallenge: resp.SupportsChallenge && !challengeDisabledBySpace,
			AllowGuidedEpic:   allowGuidedEpic,
			AllowAgenticEpic:  allowAgenticEpic,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "Failed to encode space shortcuts", http.StatusInternalServerError)
	}
}
