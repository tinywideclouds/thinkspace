package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// RecipeAPI serves compact ContextRecipe manifests, bit-for-bit As-Sent bundles,
// and live As-Now counterfactual comparisons strictly serialized via Protobuf JSON.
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

	activeBranch := thinkgraph.MainSubGraphName
	sourceRoot := thinkspace.DefaultSourceRootID
	var activeGraphID thinkgraph.GraphID
	if meta, err := api.manager.GetChatMeta(spaceID, chatID); err == nil {
		sourceRoot = meta.EffectiveSourceRoot()
		if meta.ActiveBranch != "" {
			activeBranch = meta.ActiveBranch
		}
		if rawID, ok := meta.BranchGraphIDs[activeBranch]; ok && strings.TrimSpace(rawID) != "" {
			if parsed, parseErr := thinkgraph.ParseGraphID(rawID); parseErr == nil {
				activeGraphID = parsed
			}
		}
	}

	svc := api.manager.GetServiceForRoot(spaceID, sourceRoot)
	if svc == nil {
		http.Error(w, "Invalid space_id", http.StatusBadRequest)
		return nil, nil, false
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

	compiler := bundle.NewRecipeCompiler(api.logger, api.registry, svc, nil)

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

		data, err := facade.MarshalRESTRecipeSent(recipe, sentBundle)
		if err != nil {
			http.Error(w, "Failed encoding recipe response", http.StatusInternalServerError)
			return
		}
		writeProtoJSON(w, http.StatusOK, data)
		return
	}

	comparison, err := compiler.Compare(r.Context(), chatAddr, recipeID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Context recipe not found", http.StatusNotFound)
			return
		}
		recipe, sentBundle, sentErr := compiler.CompileAsSent(r.Context(), chatAddr, recipeID)
		if sentErr != nil {
			if errors.Is(sentErr, os.ErrNotExist) {
				http.Error(w, "Context recipe not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		data, marshalErr := facade.MarshalRESTRecipeSent(recipe, sentBundle)
		if marshalErr != nil {
			http.Error(w, "Failed encoding recipe response", http.StatusInternalServerError)
			return
		}
		writeProtoJSON(w, http.StatusOK, data)
		return
	}

	data, err := facade.MarshalRESTRecipeComparison(
		comparison.Recipe,
		comparison.AsSent,
		comparison.AsNow,
		comparison.Delta,
		comparison.CurrentConfigScope,
		comparison.CurrentConfigSHA,
	)
	if err != nil {
		http.Error(w, "Failed encoding recipe comparison", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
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

	data, err := facade.MarshalRESTContextRecipeList(recipes)
	if err != nil {
		http.Error(w, "Failed encoding node recipes", http.StatusInternalServerError)
		return
	}
	writeProtoJSON(w, http.StatusOK, data)
}
