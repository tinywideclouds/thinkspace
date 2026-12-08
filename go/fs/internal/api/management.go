package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type ManagementAPI struct {
	registry *config.Registry
	manager  *thinkspace.ServiceManager
	appCfg   thinkspace.AppConfig
}

func NewManagementAPI(registry *config.Registry, manager *thinkspace.ServiceManager, appCfg thinkspace.AppConfig) *ManagementAPI {
	return &ManagementAPI{
		registry: registry,
		manager:  manager,
		appCfg:   appCfg,
	}
}

func (api *ManagementAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config", api.handleGetConfig)
	mux.HandleFunc("GET /api/spaces", api.handleGetSpaces)
	mux.HandleFunc("GET /api/spaces/{space_id}/settings", api.handleGetSpaceSettings)
	mux.HandleFunc("PUT /api/spaces/{space_id}/settings", api.handleUpdateSpaceSettings)
	mux.HandleFunc("GET /api/spaces/{space_id}/shortcuts", api.handleGetSpaceShortcuts)
	mux.HandleFunc("GET /api/spaces/{space_id}/repos", api.handleListRepos)
	mux.HandleFunc("POST /api/spaces/{space_id}/repos", api.handleMountRepo)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats", api.handleListChats)
	mux.HandleFunc("POST /api/spaces/{space_id}/chats", api.handleCreateChat)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/events", api.handleGetEvents)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/digests", api.handleGetDigests)
	mux.HandleFunc("PATCH /api/spaces/{space_id}/chats/{chat_id}/digests/{id}", api.handlePatchDigest)

	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/contexts", api.handleGetContexts)
	mux.HandleFunc("POST /api/spaces/{space_id}/chats/{chat_id}/contexts", api.handleCreateContext)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/lenses/{tag}", api.handleGetLenses)

	mux.HandleFunc("PUT /api/spaces/{space_id}/chats/{chat_id}/events/{id}", api.handleUpdateEvent)
	mux.HandleFunc("PATCH /api/spaces/{space_id}/chats/{chat_id}/events/{id}/pin", api.handlePinEvent)

	mux.HandleFunc("DELETE /api/spaces/{space_id}/chats/{chat_id}/events/{id}", api.handleTombstoneEvent)
	mux.HandleFunc("POST /api/spaces/{space_id}/chats/{chat_id}/events/{id}/detach", api.handleDetachEvent)
	mux.HandleFunc("POST /api/spaces/{space_id}/chats/{chat_id}/events/{id}/restore", api.handleRestoreEvent)
}

func (api *ManagementAPI) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	data, err := facade.MarshalRESTAppConfig(api.appCfg)
	if err != nil {
		http.Error(w, "Failed to encode config", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleGetSpaces(w http.ResponseWriter, r *http.Request) {
	spaceIDs, err := api.manager.ListSpaces(r.Context())
	if err != nil {
		http.Error(w, "Failed to list spaces", http.StatusInternalServerError)
		return
	}

	var states []facade.SpaceState
	for _, id := range spaceIDs {
		if id == "configs" {
			continue
		}

		isConfigured := false
		state, stateErr := api.manager.GetSpaceState(id)
		if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
			slog.WarnContext(r.Context(), "failed reading space state", "space_id", id, "error", stateErr)
		}

		if stateErr == nil && state.ThinkState != "" {
			if _, ok := api.registry.GetThinkState(state.ThinkState); ok {
				isConfigured = true
			}
		}

		states = append(states, facade.SpaceState{
			ID:           id,
			Name:         id,
			IsConfigured: isConfigured,
		})
	}

	responseBytes, err := facade.MarshalRESTSpaces(states)
	if err != nil {
		http.Error(w, "Failed to marshal spaces", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, responseBytes)
}

func (api *ManagementAPI) handleListRepos(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	repos, err := api.manager.ListRepos(spaceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTRepoMountList(repos)
	if err != nil {
		http.Error(w, "Failed to encode repos", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleMountRepo(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	mount, err := facade.UnmarshalRESTRepoMount(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	if err := api.manager.MountRepo(r.Context(), spaceID, mount); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	data, err := facade.MarshalRESTRepoMount(mount)
	if err != nil {
		http.Error(w, "Failed to encode repo mount", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (api *ManagementAPI) handleListChats(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	chats, err := api.manager.ListChats(r.Context(), spaceID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTChatMetaList(chats)
	if err != nil {
		http.Error(w, "Failed to encode chats", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleCreateChat(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if spaceID == "" {
		http.Error(w, "Missing space_id", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	requestedName, err := facade.UnmarshalRESTCreateChatRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	meta, err := api.manager.CreateChat(r.Context(), spaceID, requestedName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTChatMeta(meta)
	if err != nil {
		http.Error(w, "Failed to encode chat meta", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (api *ManagementAPI) handleGetEvents(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	idsParam := r.URL.Query().Get("ids")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	activeBranch := thinkgraph.MainSubGraphName
	var activeGraphID thinkgraph.GraphID
	meta, metaErr := api.manager.GetChatMeta(spaceID, chatID)
	if metaErr == nil {
		if meta.ActiveBranch != "" {
			activeBranch = meta.ActiveBranch
		}
		if rawID, ok := meta.BranchGraphIDs[activeBranch]; ok && strings.TrimSpace(rawID) != "" {
			if parsed, parseErr := thinkgraph.ParseGraphID(rawID); parseErr == nil {
				activeGraphID = parsed
			}
		}
	} else if !errors.Is(metaErr, os.ErrNotExist) {
		slog.WarnContext(r.Context(), "failed reading chat meta for events query", "space_id", spaceID, "chat_id", chatID, "error", metaErr)
	}

	chat := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    activeBranch,
			GraphID: activeGraphID,
		},
	}
	var events []thinkgraph.Node
	var err error

	if idsParam != "" {
		ids := strings.Split(idsParam, ",")
		events, err = api.manager.GraphRepository().GetNodes(r.Context(), chat, ids)
	} else {
		limit := 50
		if l, parseErr := strconv.Atoi(r.URL.Query().Get("limit")); parseErr == nil && l > 0 {
			limit = l
		}
		cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
		after := strings.TrimSpace(r.URL.Query().Get("after"))

		var timeline []thinkgraph.Node
		engine := thinkgraph.NewTraversalEngine(api.manager.GraphRepository())
		timeline, err = engine.GetFullTimeline(r.Context(), chat)

		if err == nil {
			endIdx := len(timeline)
			if cursor != "" {
				for i, n := range timeline {
					if n.ID.String() == cursor {
						endIdx = i
						break
					}
				}
			}

			minStartIdx := 0
			if after != "" {
				for i, n := range timeline {
					if n.ID.String() == after {
						minStartIdx = i + 1
						break
					}
				}
			}

			startIdx := endIdx - limit
			if startIdx < minStartIdx {
				startIdx = minStartIdx
			}

			if startIdx < endIdx {
				events = timeline[startIdx:endIdx]
			} else {
				events = []thinkgraph.Node{}
			}
		}
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTGraphEvents(events)
	if err != nil {
		http.Error(w, "Failed to encode events", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleGetDigests(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}
	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	digests, err := api.manager.GraphRepository().GetDigests(r.Context(), chat)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	sort.Slice(digests, func(i, j int) bool {
		return digests[i].ID.String() < digests[j].ID.String()
	})

	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	endIdx := len(digests)
	if cursor != "" {
		for i, d := range digests {
			if d.ID.String() == cursor {
				endIdx = i
				break
			}
		}
	}

	startIdx := 0
	if l, parseErr := strconv.Atoi(r.URL.Query().Get("limit")); parseErr == nil && l > 0 && endIdx-l > 0 {
		startIdx = endIdx - l
	}

	var slice []thinkgraph.DigestMeta
	if startIdx < endIdx {
		slice = digests[startIdx:endIdx]
	} else {
		slice = []thinkgraph.DigestMeta{}
	}

	data, err := facade.MarshalRESTDigestList(slice)
	if err != nil {
		http.Error(w, "Failed to encode digests", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handlePatchDigest(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	digestIDStr := r.PathValue("id")
	if spaceID == "" || chatID == "" || digestIDStr == "" {
		http.Error(w, "Missing space_id, chat_id, or id parameter", http.StatusBadRequest)
		return
	}

	digestID, err := uuid.Parse(digestIDStr)
	if err != nil {
		http.Error(w, "Invalid digest ID", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	patch, err := facade.UnmarshalRESTPatchDigestRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil || svc.Graph() == nil || svc.Dispatcher() == nil {
		http.Error(w, "Workspace service or graph unavailable", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	digests, err := svc.Graph().GetDigests(r.Context(), chat)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var target *thinkgraph.DigestMeta
	for i := range digests {
		if digests[i].ID == digestID {
			found := digests[i]
			target = &found
			break
		}
	}
	if target == nil {
		http.Error(w, "Digest not found", http.StatusNotFound)
		return
	}

	if patch.IsSticky != nil {
		target.IsSticky = *patch.IsSticky
	}
	if patch.Title != nil {
		target.Title = strings.TrimSpace(*patch.Title)
	}

	if err := svc.Dispatcher().SaveDigest(r.Context(), chat, *target); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTDigestMeta(*target)
	if err != nil {
		http.Error(w, "Failed to encode updated digest", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handlePinEvent(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	targetIDStr := r.PathValue("id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	pinReq, err := facade.UnmarshalRESTPinEventRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}

	metaPatch := make(map[string]string, 2)
	if pinReq.PinUI != nil {
		if *pinReq.PinUI {
			metaPatch["pinned_ui"] = "true"
		} else {
			metaPatch["pinned_ui"] = ""
		}
	}
	if pinReq.PinContext != nil {
		if *pinReq.PinContext {
			metaPatch["pinned_context"] = "true"
			metaPatch["pinned_ui"] = "true"
		} else {
			metaPatch["pinned_context"] = ""
		}
	}
	if len(metaPatch) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	mut := thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: metaPatch,
	}

	if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (api *ManagementAPI) handleGetContexts(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	contexts, err := api.manager.GraphRepository().GetSpaceContexts(r.Context(), chat)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTSpaceContextList(contexts)
	if err != nil {
		http.Error(w, "Failed to encode contexts", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleCreateContext(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	content, tags, err := facade.UnmarshalRESTCreateSpaceContextRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	sc := thinkgraph.SpaceContext{
		ID:      uuid.NewV7(),
		Content: content,
		Tags:    tags,
	}

	if err := svc.SaveSpaceContext(r.Context(), chat, sc); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTSpaceContext(sc)
	if err != nil {
		http.Error(w, "Failed to encode created context", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (api *ManagementAPI) handleGetLenses(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	tag := r.PathValue("tag")

	if spaceID == "" || chatID == "" || tag == "" {
		http.Error(w, "Missing space_id, chat_id, or tag parameter", http.StatusBadRequest)
		return
	}

	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	result, err := api.manager.GraphRepository().GetLenses(r.Context(), chat, tag)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data, err := facade.MarshalRESTLensResult(tag, result)
	if err != nil {
		http.Error(w, "Failed to encode lens result", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleTombstoneEvent(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	targetIDStr := r.PathValue("id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	mut := thinkgraph.TombstoneMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationTombstone,
			Timestamp: time.Now().UTC(),
		},
	}

	if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (api *ManagementAPI) handleRestoreEvent(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	targetIDStr := r.PathValue("id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	mut := thinkgraph.RestoreMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationRestore,
			Timestamp: time.Now().UTC(),
		},
	}

	if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (api *ManagementAPI) handleUpdateEvent(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	targetIDStr := r.PathValue("id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	content, err := facade.UnmarshalRESTUpdateEventRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	mut := thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: content,
	}

	if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (api *ManagementAPI) handleDetachEvent(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	targetIDStr := r.PathValue("id")

	if spaceID == "" || chatID == "" {
		http.Error(w, "Missing space_id or chat_id parameter", http.StatusBadRequest)
		return
	}

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	body, _ := readRequestBody(r)
	reason, err := facade.UnmarshalRESTDetachEventRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}

	mut := thinkgraph.DetachMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  targetID,
			Type:      thinkgraph.MutationDetach,
			Timestamp: time.Now().UTC(),
		},
		Reason: reason,
	}

	if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
