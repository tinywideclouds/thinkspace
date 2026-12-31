package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSpaceSettingsAPI_VerifyLevelChallengePeekDisablesChallengeShortcutsInSafeAndNoneModes(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	// 1. Explicit VerifyLevelFull supports challenge on local 'main' root
	_, _ = mgr.UpdateRoot("go-space", "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"golang"}
	})
	_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
		s.SetThinkStateLocalVerify("golang", thinkstate.VerifyLevelFull)
	})
	req1 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)
	cat1, err := facade.UnmarshalRESTSpaceShortcuts(rr1.Body.Bytes())
	if err != nil || !cat1.SupportsChallenge || cat1.SourceRoot != "main" {
		t.Fatalf("expected SupportsChallenge=true on main when LocalVerify=full, got %+v (err=%v)", cat1, err)
	}

	// 2. VerifyLevelSafe (strict default) and VerifyLevelNone (draft) disable SupportsChallenge on local 'main' root
	for _, lvl := range []thinkstate.LocalVerifyLevel{thinkstate.VerifyLevelSafe, thinkstate.VerifyLevelNone} {
		_ = mgr.UpdateSpaceState("go-space", func(s *thinkspace.SpaceState) {
			s.SetThinkStateLocalVerify("golang", lvl)
		})
		req2 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts", nil)
		rr2 := httptest.NewRecorder()
		mux.ServeHTTP(rr2, req2)
		cat2, err := facade.UnmarshalRESTSpaceShortcuts(rr2.Body.Bytes())
		if err != nil || cat2.SupportsChallenge {
			t.Fatalf("expected SupportsChallenge=false when LocalVerify=%q on local root, got %+v (err=%v)", lvl, cat2, err)
		}
	}

	// 3. A chat bound to a containerized sibling root ('docker-go') still gets SupportsChallenge=true!
	_, _ = mgr.CreateOrCloneRoot(ctx, "go-space", thinkspace.SourceRoot{
		ID:          "docker-go",
		Runtime:     thinkstate.RuntimeContainer,
		ThinkStates: []string{"golang"},
	})
	chatMeta, err := mgr.CreateChatWithOptions(ctx, "go-space", thinkspace.CreateChatOptions{
		Name:             "Containerized Go Chat",
		SourceRoot:       "docker-go",
		ActiveThinkState: "golang",
	})
	if err != nil {
		t.Fatalf("CreateChatWithOptions failed: %v", err)
	}

	req3 := httptest.NewRequest(http.MethodGet, "/api/spaces/go-space/shortcuts?chat_id="+chatMeta.ID, nil)
	rr3 := httptest.NewRecorder()
	mux.ServeHTTP(rr3, req3)
	cat3, err := facade.UnmarshalRESTSpaceShortcuts(rr3.Body.Bytes())
	if err != nil || !cat3.SupportsChallenge || cat3.SourceRoot != "docker-go" {
		t.Fatalf("expected containerized sibling root 'docker-go' to report SupportsChallenge=true, got %+v (err=%v)", cat3, err)
	}
}

func TestSpaceSettingsAPI_ExposesResolvedComposerModePresets(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	_ = mgr.UpdateSpaceState("go-modes", func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
	})

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/spaces/go-modes/shortcuts", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rr.Code)
	}

	cat, err := facade.UnmarshalRESTSpaceShortcuts(rr.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTSpaceShortcuts failed: %v", err)
	}
	if len(cat.ModePresets) != 3 {
		t.Fatalf("expected 3 ModePresets [auto, chat, architect], got %+v", cat.ModePresets)
	}
	if cat.ModePresets[0].ID != "auto" ||
		cat.ModePresets[1].ID != "chat" || cat.ModePresets[1].Model != "gemini-4-neon" || cat.ModePresets[1].DefaultStrategy != "medium" ||
		cat.ModePresets[2].ID != "architect" || cat.ModePresets[2].Model != "gemini-4-carbon" || cat.ModePresets[2].DefaultStrategy != "long" {
		t.Errorf("unexpected ModePresets on golang catalog: %+v", cat.ModePresets)
	}
}

func TestSpaceSettingsAPI_GetSpaceModelsResolvesSpaceScopedModelsAndGeminiYAML(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	// 1. Default space inherits embedded models.yaml + gemini.yaml
	req1 := httptest.NewRequest(http.MethodGet, "/api/spaces/default-space/models", nil)
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)
	if rr1.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", rr1.Code, rr1.Body.String())
	}
	cat1, err := facade.UnmarshalRESTSpaceModels(rr1.Body.Bytes())
	if err != nil || len(cat1.AvailableModels) != 3 || cat1.DefaultRouter != "off" {
		t.Fatalf("expected 3 default available models and default_router='off', got %+v (err=%v)", cat1, err)
	}

	// 2. Space-level models.yaml + gemini.yaml override updates that Space's catalog independently
	spaceCfgDir := filepath.Join(baseRoot, "custom-space", "chats", "configs")
	if err := os.MkdirAll(spaceCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	customGemini := `gemini:
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Custom Gemini"
  thinking_levels:
    low: "LOW"
    high: "HIGH"
  models:
    flash_exp:
      wire_name: "gemini-4.5-flash-exp"
      description: "Experimental fast engine"
    pro_exp:
      wire_name: "gemini-4.5-pro-exp"
      description: "Experimental deep engine"
`
	customModels := `models:
  version: 9
  type: "core"
  name: "Custom Space Models"
  default_router: "deterministic"
  model_tiers:
    fast: "gemini/flash_exp"
    chat: "gemini/flash_exp"
    deep: "gemini/pro_exp"
  intentions:
    simple_chat:
      model: "chat"
      thinking: "low"
    architect:
      model: "deep"
      thinking: "high"
`
	_ = os.WriteFile(filepath.Join(spaceCfgDir, "gemini.yaml"), []byte(customGemini), 0644)
	_ = os.WriteFile(filepath.Join(spaceCfgDir, "models.yaml"), []byte(customModels), 0644)

	req2 := httptest.NewRequest(http.MethodGet, "/api/spaces/custom-space/models", nil)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for custom-space, got %d (%s)", rr2.Code, rr2.Body.String())
	}
	cat2, err := facade.UnmarshalRESTSpaceModels(rr2.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTSpaceModels failed: %v", err)
	}
	if cat2.DefaultRouter != "deterministic" || len(cat2.AvailableModels) != 3 || cat2.AvailableModels[1].Name != "gemini-4.5-pro-exp" {
		t.Errorf("expected custom-space models catalog to reflect space YAML, got %+v", cat2)
	}
}

func TestSpaceSettingsAPI_StrategiesCatalogAndPresetActivationWithTagSubcommands(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	chatMeta, err := mgr.CreateChat(ctx, "movies", "noir")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}

	settingsAPI := api.NewSpaceSettingsAPI(reg, mgr)
	mux := http.NewServeMux()
	settingsAPI.RegisterHandlers(mux)

	// 1. Verify /shortcuts exposes /tag with its 6 3-speed subcommands
	scReq := httptest.NewRequest(http.MethodGet, "/api/spaces/movies/shortcuts", nil)
	scRR := httptest.NewRecorder()
	mux.ServeHTTP(scRR, scReq)
	scCat, err := facade.UnmarshalRESTSpaceShortcuts(scRR.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTSpaceShortcuts failed: %v", err)
	}
	foundTagSubcommands := false
	for _, cmd := range scCat.Commands {
		if cmd.Slash == "/tag" && len(cmd.Subcommands) == 6 {
			foundTagSubcommands = true
		}
	}
	if !foundTagSubcommands {
		t.Errorf("expected /tag command with 6 subcommands in SpaceShortcutsCatalog, got %+v", scCat.Commands)
	}

	// 2. GET /strategies returns default cohesive/continuous posture + 4 presets
	getReq := httptest.NewRequest(http.MethodGet, "/api/spaces/movies/strategies?chat_id="+chatMeta.ID, nil)
	getRR := httptest.NewRecorder()
	mux.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET /strategies returned %d: %s", getRR.Code, getRR.Body.String())
	}
	cat, err := facade.UnmarshalRESTSpaceStrategiesCatalog(getRR.Body.Bytes())
	if err != nil || len(cat.Presets) != 4 || cat.EffectiveStrategy.TaggingProfile != "cohesive" {
		t.Fatalf("unexpected initial SpaceStrategiesCatalog: %+v (err=%v)", cat, err)
	}

	// 3. POST /strategies activates episodic_salon at space scope
	applyBody, _ := facade.MarshalRESTApplyStrategyRequest(facade.ApplyStrategyInput{
		ChatID:     chatMeta.ID,
		Scope:      "space",
		PresetID:   "episodic_salon",
		PinnedTags: []string{"[Film]"},
	})
	postReq := httptest.NewRequest(http.MethodPost, "/api/spaces/movies/strategies", strings.NewReader(string(applyBody)))
	postRR := httptest.NewRecorder()
	mux.ServeHTTP(postRR, postReq)
	if postRR.Code != http.StatusOK {
		t.Fatalf("POST /strategies returned %d: %s", postRR.Code, postRR.Body.String())
	}
	res, err := facade.UnmarshalRESTApplyStrategyResponse(postRR.Body.Bytes())
	if err != nil || res.TaggingProfile != "episodic" || res.DigestProfile != "episodic" || len(res.PinnedTags) != 1 || res.PinnedTags[0] != "film" {
		t.Fatalf("unexpected ApplyStrategyResponse: %+v (err=%v)", res, err)
	}

	// Subsequent GET /strategies reflects the new episodic ON_TURN posture
	getReq2 := httptest.NewRequest(http.MethodGet, "/api/spaces/movies/strategies?chat_id="+chatMeta.ID, nil)
	getRR2 := httptest.NewRecorder()
	mux.ServeHTTP(getRR2, getReq2)
	cat2, _ := facade.UnmarshalRESTSpaceStrategiesCatalog(getRR2.Body.Bytes())
	if cat2.EffectiveStrategy.TaggingProfile != "episodic" || cat2.EffectiveStrategy.Cadence != config.TagCadenceOnTurn {
		t.Errorf("expected GET /strategies to reflect episodic on_turn profile, got %+v", cat2.EffectiveStrategy)
	}
}