package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type TrajectoryEventDTO struct {
	ID      string `json:"id,omitempty"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

type WorkbenchItemDTO struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	TokenCount int    `json:"tokenCount"`
}

type MapbookLayerDTO struct {
	Layer   string `json:"layer"`
	Content string `json:"content"`
}

type CompiledBundleDTO struct {
	Persona               string               `json:"persona"`
	FormattingConstraints string               `json:"formattingConstraints"`
	MapbookLayers         []MapbookLayerDTO    `json:"mapbookLayers"`
	LongTermMemory        []string             `json:"longTermMemory"`
	WorkingMemory         []TrajectoryEventDTO `json:"workingMemory"`
	Catalyst              TrajectoryEventDTO   `json:"catalyst"`
	Workbench             []WorkbenchItemDTO   `json:"workbench"`
	ActiveTags            []string             `json:"activeTags"`
}

type RecipeTokenSummaryDTO struct {
	RulesTokens      int `json:"rulesTokens"`
	MapbookTokens    int `json:"mapbookTokens"`
	LongTermTokens   int `json:"longTermTokens"`
	WorkingMemTokens int `json:"workingMemTokens"`
	CatalystTokens   int `json:"catalystTokens"`
	WorkbenchTokens  int `json:"workbenchTokens"`
	TotalTokens      int `json:"totalTokens"`
}

type ContextRecipeDTO struct {
	ID               string                `json:"id"`
	TargetNodeID     string                `json:"targetNodeId"`
	CatalystNodeID   string                `json:"catalystNodeId,omitempty"`
	SubGraphName     string                `json:"subGraphName"`
	Role             string                `json:"role"`
	Model            string                `json:"model"`
	ThinkState       string                `json:"thinkState"`
	ConfigScope      string                `json:"configScope,omitempty"`
	ConfigBlobSHA    string                `json:"configBlobSha,omitempty"`
	Iteration        int                   `json:"iteration"`
	CreatedAt        string                `json:"createdAt"`
	WorkbenchHeads   map[string]string     `json:"workbenchHeads"`
	PrimaryFocus     []string              `json:"primaryFocus"`
	RelatedContext   []string              `json:"relatedContext"`
	DormantLenses    []string              `json:"dormantLenses"`
	DroppedNodeIDs   []string              `json:"droppedNodeIds"`
	DroppedFilePaths []string              `json:"droppedFilePaths"`
	TokenSummary     RecipeTokenSummaryDTO `json:"tokenSummary"`
}

type FileContextDeltaDTO struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	OldTokens int    `json:"oldTokens"`
	NewTokens int    `json:"newTokens"`
}

type ContextDeltaDTO struct {
	Identical             bool                  `json:"identical"`
	ConfigChanged         bool                  `json:"configChanged"`
	OldConfigScope        string                `json:"oldConfigScope,omitempty"`
	NewConfigScope        string                `json:"newConfigScope,omitempty"`
	PersonaChanged        bool                  `json:"personaChanged"`
	FormattingChanged     bool                  `json:"formattingChanged"`
	ChangedMapbookLayers  []string              `json:"changedMapbookLayers"`
	AddedLongTermCount    int                   `json:"addedLongTermCount"`
	RemovedLongTermCount  int                   `json:"removedLongTermCount"`
	WorkingMemoryOldCount int                   `json:"workingMemoryOldCount"`
	WorkingMemoryNewCount int                   `json:"workingMemoryNewCount"`
	WorkingMemoryChanged  bool                  `json:"workingMemoryChanged"`
	CatalystChanged       bool                  `json:"catalystChanged"`
	FileDeltas            []FileContextDeltaDTO `json:"fileDeltas"`
	TokenDelta            int                   `json:"tokenDelta"`
}

type RecipeInspectionResponse struct {
	Mode               string             `json:"mode"`
	Recipe             ContextRecipeDTO   `json:"recipe"`
	AsSent             CompiledBundleDTO  `json:"asSent"`
	AsNow              *CompiledBundleDTO `json:"asNow,omitempty"`
	CurrentConfigScope string             `json:"currentConfigScope,omitempty"`
	CurrentConfigSHA   string             `json:"currentConfigSha,omitempty"`
	Delta              *ContextDeltaDTO   `json:"delta,omitempty"`
}

// RecipeAPI serves compact ContextRecipe manifests, bit-for-bit As-Sent bundles,
// and live As-Now counterfactual comparisons.
type RecipeAPI struct {
	logger   *slog.Logger
	registry *config.Registry
	manager  *thinkspace.ServiceManager
}

func NewRecipeAPI(logger *slog.Logger, registry *config.Registry, manager *thinkspace.ServiceManager) *RecipeAPI {
	if logger == nil {
		logger = slog.Default()
	}
	return &RecipeAPI{
		logger:   logger,
		registry: registry,
		manager:  manager,
	}
}

func (api *RecipeAPI) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/recipes/{recipe_id}", api.handleGetRecipe)
	mux.HandleFunc("GET /api/spaces/{space_id}/chats/{chat_id}/nodes/{node_id}/recipes", api.handleListNodeRecipes)
}

func isValidPathSegment(seg string) bool {
	return seg != "" &&
		seg != "." &&
		seg != ".." &&
		!strings.Contains(seg, "/") &&
		!strings.Contains(seg, "\\")
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func uuidsToStrings(ids []uuid.UUID) []string {
	if len(ids) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil() {
			out = append(out, id.String())
		}
	}
	return out
}

func mapRecipeDTO(r cognition.ContextRecipe) ContextRecipeDTO {
	heads := make(map[string]string, len(r.WorkbenchHeads))
	for k, v := range r.WorkbenchHeads {
		heads[k] = v
	}

	var catID string
	if r.CatalystNodeID != uuid.Nil() {
		catID = r.CatalystNodeID.String()
	}

	return ContextRecipeDTO{
		ID:               r.ID.String(),
		TargetNodeID:     r.TargetNodeID.String(),
		CatalystNodeID:   catID,
		SubGraphName:     r.SubGraphName,
		Role:             r.Role,
		Model:            r.Model,
		ThinkState:       r.ThinkState,
		ConfigScope:      r.ConfigScope,
		ConfigBlobSHA:    r.ConfigBlobSHA,
		Iteration:        r.Iteration,
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339),
		WorkbenchHeads:   heads,
		PrimaryFocus:     nonNilStrings(r.PrimaryFocus),
		RelatedContext:   nonNilStrings(r.RelatedContext),
		DormantLenses:    nonNilStrings(r.DormantLenses),
		DroppedNodeIDs:   uuidsToStrings(r.DroppedNodeIDs),
		DroppedFilePaths: nonNilStrings(r.DroppedFilePaths),
		TokenSummary: RecipeTokenSummaryDTO{
			RulesTokens:      r.TokenSummary.RulesTokens,
			MapbookTokens:    r.TokenSummary.MapbookTokens,
			LongTermTokens:   r.TokenSummary.LongTermTokens,
			WorkingMemTokens: r.TokenSummary.WorkingMemTokens,
			CatalystTokens:   r.TokenSummary.CatalystTokens,
			WorkbenchTokens:  r.TokenSummary.WorkbenchTokens,
			TotalTokens:      r.TokenSummary.TotalTokens,
		},
	}
}

func mapBundleDTO(b cognition.ThinkBundle) CompiledBundleDTO {
	layerNames := make([]string, 0, len(b.Mapbook.Maps))
	for k := range b.Mapbook.Maps {
		layerNames = append(layerNames, k)
	}
	sort.Strings(layerNames)

	layers := make([]MapbookLayerDTO, 0, len(layerNames))
	for _, name := range layerNames {
		layers = append(layers, MapbookLayerDTO{
			Layer:   name,
			Content: b.Mapbook.Maps[name],
		})
	}

	working := make([]TrajectoryEventDTO, 0, len(b.Trajectory.WorkingMemory))
	for _, ev := range b.Trajectory.WorkingMemory {
		var idStr string
		if ev.ID != uuid.Nil() {
			idStr = ev.ID.String()
		}
		working = append(working, TrajectoryEventDTO{
			ID:      idStr,
			Role:    ev.Role,
			Content: ev.Content,
		})
	}

	var catID string
	if b.Trajectory.Catalyst.ID != uuid.Nil() {
		catID = b.Trajectory.Catalyst.ID.String()
	}

	wb := make([]WorkbenchItemDTO, 0, len(b.Workbench))
	for _, item := range b.Workbench {
		tok := item.TokenCount
		if tok <= 0 && item.Content != "" {
			tok = cognition.EstimateTextTokens(item.Content)
		}
		wb = append(wb, WorkbenchItemDTO{
			Path:       item.Path,
			Content:    item.Content,
			TokenCount: tok,
		})
	}

	return CompiledBundleDTO{
		Persona:               b.Rules.Persona,
		FormattingConstraints: b.Rules.FormattingConstraints,
		MapbookLayers:         layers,
		LongTermMemory:        nonNilStrings(b.Trajectory.LongTermMemory),
		WorkingMemory:         working,
		Catalyst: TrajectoryEventDTO{
			ID:      catID,
			Role:    b.Trajectory.Catalyst.Role,
			Content: b.Trajectory.Catalyst.Content,
		},
		Workbench:  wb,
		ActiveTags: nonNilStrings(b.ActiveTags),
	}
}

func mapDeltaDTO(d cognition.ContextDelta) ContextDeltaDTO {
	fileDeltas := make([]FileContextDeltaDTO, 0, len(d.FileDeltas))
	for _, fd := range d.FileDeltas {
		fileDeltas = append(fileDeltas, FileContextDeltaDTO{
			Path:      fd.Path,
			Status:    fd.Status,
			OldTokens: fd.OldTokens,
			NewTokens: fd.NewTokens,
		})
	}

	return ContextDeltaDTO{
		Identical:             d.Identical,
		ConfigChanged:         d.ConfigChanged,
		OldConfigScope:        d.OldConfigScope,
		NewConfigScope:        d.NewConfigScope,
		PersonaChanged:        d.PersonaChanged,
		FormattingChanged:     d.FormattingChanged,
		ChangedMapbookLayers:  nonNilStrings(d.ChangedMapbookLayers),
		AddedLongTermCount:    d.AddedLongTermCount,
		RemovedLongTermCount:  d.RemovedLongTermCount,
		WorkingMemoryOldCount: d.WorkingMemoryOldCount,
		WorkingMemoryNewCount: d.WorkingMemoryNewCount,
		WorkingMemoryChanged:  d.WorkingMemoryChanged,
		CatalystChanged:       d.CatalystChanged,
		FileDeltas:            fileDeltas,
		TokenDelta:            d.TokenDelta,
	}
}

func (api *RecipeAPI) resolveServiceAndChat(w http.ResponseWriter, r *http.Request) (*thinkspace.Service, *thinkgraph.ChatAddress, bool) {
	spaceID := r.PathValue("space_id")
	chatID := r.PathValue("chat_id")
	if !isValidPathSegment(spaceID) || !isValidPathSegment(chatID) || chatID == thinkspace.ConfigsLocation {
		http.Error(w, "Invalid space_id or chat_id", http.StatusBadRequest)
		return nil, nil, false
	}
	if api.manager == nil {
		http.Error(w, "Service manager is not initialized", http.StatusInternalServerError)
		return nil, nil, false
	}
	svc := api.manager.GetService(spaceID)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return nil, nil, false
	}

	activeBranch := thinkgraph.MainSubGraphName
	var activeGraphID thinkgraph.GraphID
	if meta, err := api.manager.GetChatMeta(spaceID, chatID); err == nil {
		if meta.ActiveBranch != "" {
			activeBranch = meta.ActiveBranch
		}
		if rawID, ok := meta.BranchGraphIDs[activeBranch]; ok && strings.TrimSpace(rawID) != "" {
			if parsed, parseErr := thinkgraph.ParseGraphID(rawID); parseErr == nil {
				activeGraphID = parsed
			}
		}
	}

	addr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    activeBranch,
			GraphID: activeGraphID,
		},
	}
	return svc, addr, true
}

func (api *RecipeAPI) handleGetRecipe(w http.ResponseWriter, r *http.Request) {
	recipeID := strings.TrimSpace(r.PathValue("recipe_id"))
	if _, err := uuid.Parse(recipeID); err != nil {
		http.Error(w, "Invalid recipe_id UUID", http.StatusBadRequest)
		return
	}

	svc, chatAddr, ok := api.resolveServiceAndChat(w, r)
	if !ok {
		return
	}

	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "" {
		mode = "compare"
	}
	if mode != "compare" && mode != "sent" {
		http.Error(w, "Unsupported mode (expected 'compare' or 'sent')", http.StatusBadRequest)
		return
	}

	compiler := turn.NewRecipeCompiler(api.logger, api.registry, svc, nil)

	if mode == "sent" {
		recipe, sentBundle, err := compiler.CompileAsSent(r.Context(), chatAddr, recipeID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.Error(w, "Context recipe not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		resp := RecipeInspectionResponse{
			Mode:   "sent",
			Recipe: mapRecipeDTO(recipe),
			AsSent: mapBundleDTO(sentBundle),
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, "Failed encoding recipe response", http.StatusInternalServerError)
		}
		return
	}

	comparison, err := compiler.Compare(r.Context(), chatAddr, recipeID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Context recipe not found", http.StatusNotFound)
			return
		}
		// If T_now simulation fails (e.g., deleted ThinkState), fall back gracefully to T_sent
		recipe, sentBundle, sentErr := compiler.CompileAsSent(r.Context(), chatAddr, recipeID)
		if sentErr != nil {
			if errors.Is(sentErr, os.ErrNotExist) {
				http.Error(w, "Context recipe not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp := RecipeInspectionResponse{
			Mode:   "sent",
			Recipe: mapRecipeDTO(recipe),
			AsSent: mapBundleDTO(sentBundle),
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	nowDTO := mapBundleDTO(comparison.AsNow)
	deltaDTO := mapDeltaDTO(comparison.Delta)
	resp := RecipeInspectionResponse{
		Mode:               "compare",
		Recipe:             mapRecipeDTO(comparison.Recipe),
		AsSent:             mapBundleDTO(comparison.AsSent),
		AsNow:              &nowDTO,
		CurrentConfigScope: comparison.CurrentConfigScope,
		CurrentConfigSHA:   comparison.CurrentConfigSHA,
		Delta:              &deltaDTO,
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "Failed encoding recipe comparison", http.StatusInternalServerError)
	}
}

func (api *RecipeAPI) handleListNodeRecipes(w http.ResponseWriter, r *http.Request) {
	nodeIDStr := strings.TrimSpace(r.PathValue("node_id"))
	nodeID, err := uuid.Parse(nodeIDStr)
	if err != nil {
		http.Error(w, "Invalid node_id UUID", http.StatusBadRequest)
		return
	}

	svc, chatAddr, ok := api.resolveServiceAndChat(w, r)
	if !ok {
		return
	}

	store := svc.RecipeStore(chatAddr)
	if store == nil {
		http.Error(w, "Recipe store unavailable", http.StatusInternalServerError)
		return
	}

	recipes, err := store.ListRecipesForNode(nodeID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	dtos := make([]ContextRecipeDTO, 0, len(recipes))
	for _, rec := range recipes {
		dtos = append(dtos, mapRecipeDTO(rec))
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(dtos); err != nil {
		http.Error(w, "Failed encoding node recipes", http.StatusInternalServerError)
	}
}
