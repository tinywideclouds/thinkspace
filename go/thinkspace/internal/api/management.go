package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type ManagementAPI struct {
	registry    *config.Registry
	manager     *thinkspace.ServiceManager
	appCfg      thinkspace.AppConfig
	settings    *SpaceSettingsAPI
	broadcaster GraphEventBroadcaster
}

func NewManagementAPI(registry *config.Registry, manager *thinkspace.ServiceManager, appCfg thinkspace.AppConfig) *ManagementAPI {
	return &ManagementAPI{
		registry: registry,
		manager:  manager,
		appCfg:   appCfg,
		settings: NewSpaceSettingsAPI(registry, manager),
	}
}

func (api *ManagementAPI) SetModelClient(client llm.ModelClient) {
	if api != nil && api.settings != nil {
		api.settings.SetModelClient(client)
	}
}

func (api *ManagementAPI) SetGraphBroadcaster(b GraphEventBroadcaster) {
	if api != nil {
		api.broadcaster = b
		if api.settings != nil {
			api.settings.SetGraphBroadcaster(b)
		}
	}
}

func (api *ManagementAPI) RegisterHandlers(mux *http.ServeMux) {
	if api.settings != nil {
		api.settings.RegisterHandlers(mux)
	}
	mux.HandleFunc("GET /api/config", api.handleGetConfig)
	mux.HandleFunc("GET /api/spaces", api.handleGetSpaces)
	mux.HandleFunc("POST /api/spaces", api.handleCreateSpace)
	mux.HandleFunc("GET /api/spaces/{space_id}/repos", api.handleListRepos)
	mux.HandleFunc("POST /api/spaces/{space_id}/repos", api.handleMountRepo)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats", api.handleListChats)
	mux.HandleFunc("POST /api/spaces/{space_id}/chats", api.handleCreateChat)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/events", api.handleGetEvents)
	mux.HandleFunc("PATCH /api/spaces/{space_id}/chats/{chat_id}/events/tags", api.handleBatchUpdateEventTags)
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

func (api *ManagementAPI) handlePatchDigest(w http.ResponseWriter, r *http.Request) {
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	digestIDStr := r.PathValue("id")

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
	api.syncExistingChatLedger(r, chat)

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
	if patch.ReplaceTags {
		target.Tags = slices.Clone(patch.Tags)
	} else if len(patch.Tags) > 0 {
		target.Tags = thinkspace.NormalizeSemanticTags(append(append([]string(nil), target.Tags...), patch.Tags...))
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

func (api *ManagementAPI) handleBatchUpdateEventTags(w http.ResponseWriter, r *http.Request) {
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	req, err := facade.UnmarshalRESTBatchUpdateEventTagsRequest(body)
	if err != nil || len(req.EventIDs) == 0 {
		http.Error(w, "eventIds is required", http.StatusBadRequest)
		return
	}

	parsedIDs := make([]string, 0, len(req.EventIDs))
	seenID := make(map[string]bool, len(req.EventIDs))
	for _, rawID := range req.EventIDs {
		uid, parseErr := uuid.Parse(rawID)
		if parseErr != nil {
			http.Error(w, "Invalid event UUID: "+rawID, http.StatusBadRequest)
			return
		}
		str := uid.String()
		if !seenID[str] {
			seenID[str] = true
			parsedIDs = append(parsedIDs, str)
		}
	}

	svc := api.manager.GetService(spaceID)
	if svc == nil || svc.Graph() == nil {
		http.Error(w, "Workspace service or graph unavailable", http.StatusInternalServerError)
		return
	}

	activeBranch := thinkgraph.MainSubGraphName
	var activeGraphID thinkgraph.GraphID
	if meta, metaErr := api.manager.GetChatMeta(spaceID, chatID); metaErr == nil {
		if meta.ActiveBranch != "" {
			activeBranch = meta.ActiveBranch
		}
		if rawGID := meta.BranchGraphIDs[activeBranch]; rawGID != "" {
			if parsedGID, gErr := thinkgraph.ParseGraphID(rawGID); gErr == nil {
				activeGraphID = parsedGID
			}
		}
	}

	chat := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: activeBranch, GraphID: activeGraphID},
	}
	api.syncExistingChatLedger(r, chat)

	nodes, err := svc.Graph().GetNodes(r.Context(), chat, parsedIDs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	removeSet := make(map[string]bool, len(req.RemoveTags))
	for _, rem := range req.RemoveTags {
		removeSet[rem] = true
	}

	now := time.Now().UTC()
	updatedNodes := make([]thinkgraph.Node, 0, len(nodes))
	for _, node := range nodes {
		var nextTags []string
		if req.ClearExisting || len(req.ReplaceTags) > 0 {
			nextTags = slices.Clone(req.ReplaceTags)
		} else {
			for _, existing := range thinkspace.NormalizeSemanticTags(node.Tags) {
				if !removeSet[existing] {
					nextTags = append(nextTags, existing)
				}
			}
		}
		for _, add := range req.AddTags {
			if !removeSet[add] && !slices.Contains(nextTags, add) {
				nextTags = append(nextTags, add)
			}
		}
		nextTags = thinkspace.NormalizeSemanticTags(nextTags)

		mut := thinkgraph.TagsMutation{
			BaseMutation: thinkgraph.BaseMutation{
				TargetID:  node.ID,
				Type:      thinkgraph.MutationTags,
				Timestamp: now,
			},
			Tags: nextTags,
		}
		if err := svc.SaveMutation(r.Context(), chat, mut); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		node.Tags = nextTags
		updatedNodes = append(updatedNodes, node)
		if api.broadcaster != nil {
			api.broadcaster.BroadcastGraphEvent(chat, node)
		}
	}

	data, err := facade.MarshalRESTBatchUpdateEventTagsResponse(updatedNodes, activeBranch)
	if err != nil {
		http.Error(w, "Failed to encode updated events", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func validateSpaceAndChatSegments(w http.ResponseWriter, r *http.Request) (spaceID string, chatID string, ok bool) {
	spaceID = r.PathValue("space_id")
	chatID = r.PathValue("chat_id")
	if !isValidPathSegment(spaceID) || !isValidPathSegment(chatID) || chatID == thinkspace.ConfigsLocation || strings.HasPrefix(chatID, ".") {
		http.Error(w, "Invalid space_id or chat_id parameter", http.StatusBadRequest)
		return "", "", false
	}
	return spaceID, chatID, true
}

func isSpaceConfiguredInRegistry(state thinkspace.SpaceState, reg *config.Registry) bool {
	if reg == nil {
		return false
	}
	if ts := strings.TrimSpace(state.ThinkState); ts != "" {
		if _, ok := reg.GetThinkState(ts); ok {
			return true
		}
	}
	for _, root := range state.Roots {
		for _, ts := range root.ThinkStates {
			if _, ok := reg.GetThinkState(strings.TrimSpace(ts)); ok {
				return true
			}
		}
	}
	return false
}

func (api *ManagementAPI) syncExistingChatLedger(r *http.Request, chat *thinkgraph.ChatAddress) {
	if api == nil || api.manager == nil || chat == nil {
		return
	}
	root := api.manager.WorkspaceRoot()
	if root == "" {
		return
	}
	branchDir := thinkgraph.ResolveLogDirName(chat.SubGraph.Name)
	logsPath := filepath.Join(root, chat.ProjectID, "chats", chat.ChatID, "ledger", "logs", branchDir)
	if _, err := os.Stat(logsPath); err != nil {
		return
	}
	svc := api.manager.GetService(chat.ProjectID)
	if svc == nil {
		return
	}
	if repo := api.manager.GraphRepository(); repo != nil {
		if syncState, err := repo.GetSyncState(r.Context(), chat); err == nil && syncState != nil {
			if svc.Dispatcher() == nil || (!svc.Dispatcher().NeedsRebuild(chat) && !svc.Dispatcher().NeedsSubGraphSync(chat)) {
				return
			}
		}
	}
	if syncErr := svc.SyncGraphContext(r.Context(), chat); syncErr != nil {
		slog.WarnContext(r.Context(), "failed JIT ledger sync during REST read", "space_id", chat.ProjectID, "chat_id", chat.ChatID, "error", syncErr)
	}
}

func (api *ManagementAPI) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	effCfg := api.appCfg
	if len(effCfg.SupportedThinkStates) == 0 && api.registry != nil {
		all := api.registry.GetAllThinkStates()
		states := make([]string, 0, len(all))
		for k := range all {
			states = append(states, k)
		}
		sort.Strings(states)
		effCfg.SupportedThinkStates = states
	}
	data, err := facade.MarshalRESTAppConfig(effCfg)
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
		displayName := id
		state, stateErr := api.manager.GetSpaceState(id)
		if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
			slog.WarnContext(r.Context(), "failed reading space state", "space_id", id, "error", stateErr)
		}

		if stateErr == nil {
			displayName = state.DisplayName(id)
			isConfigured = isSpaceConfiguredInRegistry(state, api.registry)
		}

		states = append(states, facade.SpaceState{
			ID:           id,
			Name:         displayName,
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

func (api *ManagementAPI) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	if api == nil || api.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	req, err := facade.UnmarshalRESTCreateSpaceRequest(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	if req.ThinkState != "" && api.registry != nil {
		if _, ok := api.registry.GetConfig(req.ThinkState); !ok {
			http.Error(w, "Unknown think_state", http.StatusBadRequest)
			return
		}
	}

	spaceID, displayName, err := api.manager.CreateSpace(r.Context(), thinkspace.CreateSpaceOptions{
		ID:         req.ID,
		Name:       req.Name,
		ThinkState: req.ThinkState,
	})
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	isConfigured := false
	if state, stErr := api.manager.GetSpaceState(spaceID); stErr == nil {
		isConfigured = isSpaceConfiguredInRegistry(state, api.registry)
	}

	data, err := facade.MarshalRESTSpaceInfo(facade.SpaceState{
		ID:           spaceID,
		Name:         displayName,
		IsConfigured: isConfigured,
	})
	if err != nil {
		http.Error(w, "Failed to encode created space", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (api *ManagementAPI) handleListRepos(w http.ResponseWriter, r *http.Request) {
	spaceID := r.PathValue("space_id")
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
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
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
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
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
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
	if !isValidPathSegment(spaceID) {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return
	}

	body, err := readRequestBody(r)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
	chatOpts, err := facade.UnmarshalRESTCreateChatOptions(body)
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}

	if chatOpts.ActiveThinkState != "" && api.registry != nil {
		if _, ok := api.registry.GetConfig(chatOpts.ActiveThinkState); !ok {
			http.Error(w, "Unknown active_think_state", http.StatusBadRequest)
			return
		}
	}

	meta, err := api.manager.CreateChatWithOptions(r.Context(), spaceID, chatOpts)
	if err != nil {
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "reserved") {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if chatOpts.FocusPrompt != "" {
		if svc := api.manager.GetServiceForRoot(spaceID, meta.EffectiveSourceRoot()); svc != nil && svc.Dispatcher() != nil {
			chatAddr := &thinkgraph.ChatAddress{ChatID: meta.ID, ProjectID: spaceID}
			if ctxErr := svc.SaveSpaceContext(r.Context(), chatAddr, thinkgraph.SpaceContext{
				ID:      uuid.NewV7(),
				Content: chatOpts.FocusPrompt,
			}); ctxErr != nil {
				slog.WarnContext(r.Context(), "failed saving initial chat focus_prompt as SpaceContext",
					"space_id", spaceID,
					"chat_id", meta.ID,
					"error", ctxErr,
				)
			}
		}
	}

	data, err := facade.MarshalRESTChatMeta(meta)
	if err != nil {
		http.Error(w, "Failed to encode chat meta", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusCreated, data)
}

func (api *ManagementAPI) handleGetEvents(w http.ResponseWriter, r *http.Request) {
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	idsParam := r.URL.Query().Get("ids")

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
		if rawID, hasID := meta.BranchGraphIDs[activeBranch]; hasID && strings.TrimSpace(rawID) != "" {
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
	api.syncExistingChatLedger(r, chat)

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

	data, err := facade.MarshalRESTGraphEventsForTrack(events, activeBranch)
	if err != nil {
		http.Error(w, "Failed to encode events", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}

func (api *ManagementAPI) handleGetDigests(w http.ResponseWriter, r *http.Request) {
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	api.syncExistingChatLedger(r, chat)

	digests, err := api.manager.GraphRepository().GetDigests(r.Context(), chat)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	kindFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	if kindFilter == string(thinkgraph.DigestKindMain) || kindFilter == string(thinkgraph.DigestKindAside) {
		filtered := digests[:0]
		for _, d := range digests {
			if string(d.EffectiveKind()) == kindFilter {
				filtered = append(filtered, d)
			}
		}
		digests = filtered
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

func (api *ManagementAPI) handlePinEvent(w http.ResponseWriter, r *http.Request) {
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	targetIDStr := r.PathValue("id")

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
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}

	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	tag := r.PathValue("tag")
	if tag == "" {
		http.Error(w, "Missing tag parameter", http.StatusBadRequest)
		return
	}

	if api.manager.GraphRepository() == nil {
		http.Error(w, "Graph database is not initialized", http.StatusInternalServerError)
		return
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	targetIDStr := r.PathValue("id")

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
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	targetIDStr := r.PathValue("id")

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
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	targetIDStr := r.PathValue("id")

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
	api.syncExistingChatLedger(r, chat)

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
	spaceID, chatID, ok := validateSpaceAndChatSegments(w, r)
	if !ok {
		return
	}
	targetIDStr := r.PathValue("id")

	targetID, err := uuid.Parse(targetIDStr)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	body, readErr := readRequestBody(r)
	if readErr != nil {
		http.Error(w, "Invalid payload", http.StatusBadRequest)
		return
	}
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
	api.syncExistingChatLedger(r, chat)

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
