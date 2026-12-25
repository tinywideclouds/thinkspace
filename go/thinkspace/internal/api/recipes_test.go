package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestRecipeAPI_CompareSentModeAndListByNode(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	manager := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner {
		return &wbTestVersioner{}
	}, graphDB)
	manager.SetConfigScaffolder(func(configsDir string) {
		config.ScaffoldDefaults(logger, configsDir)
	})

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	recipeAPI := api.NewRecipeAPI(logger, registry, manager)
	mux := http.NewServeMux()
	recipeAPI.RegisterHandlers(mux)

	spaceID := "golang"
	chatID := "chat-recipes"
	svc := manager.GetService(spaceID)
	chatAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Original API design prompt")
	promptEv.GraphID = chatAddr.GraphID
	if err := svc.Dispatcher().AppendEvent(ctx, chatAddr, promptEv); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	targetNodeID := uuid.NewV7()
	store := svc.RecipeStore(chatAddr)
	spaceProv, _ := registry.GetProvenance("golang")

	recipe, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID:     targetNodeID,
		CatalystNodeID:   promptEv.ID,
		SubGraphName:     "main",
		Role:             "manager",
		Intention:        "architect",
		ModelFamily:      "gemini",
		Model:            "gemini-4-carbon",
		Thinking:         "high",
		ContextStrategy:  "long",
		RouterMode:       "deterministic",
		RoutingReason:    "warm workspace prefix active",
		CacheAffinityHit: true,
		ThinkState:       "golang",
		ConfigScope:      "space",
		ConfigRawYAML:    spaceProv.RawYAML,
	}, cognition.ThinkBundle{
		Rules:           cognition.SystemRules{Persona: "Original persona"},
		ContextStrategy: "long",
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{
				ID:      promptEv.ID,
				Role:    "user",
				Content: "Original API design prompt",
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if err := store.SaveRecipe(recipe); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	if err := svc.SaveMutation(ctx, chatAddr, thinkgraph.ContentMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  promptEv.ID,
			Type:      thinkgraph.MutationContent,
			Timestamp: time.Now().UTC(),
		},
		Content: "Amended API design prompt v2",
	}); err != nil {
		t.Fatalf("SaveMutation failed: %v", err)
	}

	chatOverrideDir := filepath.Join(baseRoot, spaceID, "chats", chatID, "configs")
	if err := os.MkdirAll(chatOverrideDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chatOverrideDir, "golang.yaml"), []byte(`golang:
  version: 1
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Chat override Go rules."
  roles:
    manager:
      intention: "simple_chat"
    worker:
      intention: "code_generation"
`), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	// 1. Test mode=sent (including intention and turn-router provenance fields)
	sentReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/recipes/"+recipe.ID.String()+"?mode=sent", nil)
	sentRR := httptest.NewRecorder()
	mux.ServeHTTP(sentRR, sentReq)
	if sentRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for mode=sent, got %d (%s)", sentRR.Code, sentRR.Body.String())
	}

	var sentResp pb.RecipeInspectionResponse
	if err := strictProtoUnmarshaler.Unmarshal(sentRR.Body.Bytes(), &sentResp); err != nil {
		t.Fatalf("strict protojson decode sentResp failed: %v", err)
	}
	if sentResp.Mode != pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_SENT ||
		sentResp.AsNow != nil ||
		sentResp.AsSent.GetCatalyst().GetContent() != "Original API design prompt" {
		t.Errorf("unexpected sent response: %+v", &sentResp)
	}
	if sentResp.GetRecipe().GetIntention() != "architect" ||
		sentResp.GetRecipe().GetRouterMode() != "deterministic" ||
		sentResp.GetRecipe().GetRoutingReason() != "warm workspace prefix active" ||
		!sentResp.GetRecipe().GetCacheAffinityHit() {
		t.Errorf("expected routing provenance on GET recipe response, got %+v", sentResp.GetRecipe())
	}

	// 2. Test default mode=compare
	cmpReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/recipes/"+recipe.ID.String(), nil)
	cmpRR := httptest.NewRecorder()
	mux.ServeHTTP(cmpRR, cmpReq)
	if cmpRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for mode=compare, got %d (%s)", cmpRR.Code, cmpRR.Body.String())
	}

	var cmpResp pb.RecipeInspectionResponse
	if err := strictProtoUnmarshaler.Unmarshal(cmpRR.Body.Bytes(), &cmpResp); err != nil {
		t.Fatalf("strict protojson decode cmpResp failed: %v", err)
	}
	if cmpResp.AsNow == nil || cmpResp.Delta == nil {
		t.Fatalf("expected non-nil AsNow and Delta in compare response")
	}
	if !cmpResp.Delta.CatalystChanged || cmpResp.AsNow.GetCatalyst().GetContent() != "Amended API design prompt v2" {
		t.Errorf("expected CatalystChanged with amended content, got %+v", cmpResp.AsNow.GetCatalyst())
	}
	if !cmpResp.Delta.ConfigChanged ||
		cmpResp.CurrentConfigScope != pb.ConfigScope_CONFIG_SCOPE_CHAT ||
		!strings.Contains(cmpResp.AsNow.Persona, "Chat override Go rules.") {
		t.Errorf("expected ConfigChanged with chat scope override, got scope=%v delta=%+v", cmpResp.CurrentConfigScope, cmpResp.Delta)
	}

	// 3. Test listing recipes by target node ID
	listReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/nodes/"+targetNodeID.String()+"/recipes", nil)
	listRR := httptest.NewRecorder()
	mux.ServeHTTP(listRR, listReq)
	if listRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for node recipes list, got %d", listRR.Code)
	}
	var listResp pb.ContextRecipeList
	if err := strictProtoUnmarshaler.Unmarshal(listRR.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("strict protojson decode listResp failed: %v", err)
	}
	if len(listResp.Recipes) != 1 || listResp.Recipes[0].Id != recipe.ID.String() || listResp.Recipes[0].Intention != "architect" {
		t.Errorf("unexpected node recipes list: %+v", &listResp)
	}

	// 4. Test 404 on unknown UUID and 400 on malformed UUID
	notFoundReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/recipes/"+uuid.NewV7().String(), nil)
	notFoundRR := httptest.NewRecorder()
	mux.ServeHTTP(notFoundRR, notFoundReq)
	if notFoundRR.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown recipe UUID, got %d", notFoundRR.Code)
	}

	badIDReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/recipes/not-a-uuid", nil)
	badIDRR := httptest.NewRecorder()
	mux.ServeHTTP(badIDRR, badIDReq)
	if badIDRR.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for malformed recipe UUID, got %d", badIDRR.Code)
	}
}