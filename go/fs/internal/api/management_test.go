package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func setupManagementAPI(t *testing.T) (*http.ServeMux, *thinkspace.ServiceManager) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	baseRoot := t.TempDir()

	factory := func(repoRoot string) workbench.Versioner { return nil }

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	manager := thinkspace.NewServiceManager(logger, baseRoot, factory, graphDB)
	manager.SetRepoCloner(func(ctx context.Context, repoURL string, branch string, destDir string) error {
		return os.MkdirAll(filepath.Join(destDir, ".git"), 0755)
	})

	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	appCfg := thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}}

	mgmtAPI := api.NewManagementAPI(registry, manager, appCfg)
	mux := http.NewServeMux()
	mgmtAPI.RegisterHandlers(mux)

	return mux, manager
}

func TestManagementAPI_GetConfig(t *testing.T) {
	mux, _ := setupManagementAPI(t)

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	var cfg thinkspace.AppConfig
	if err := json.NewDecoder(rr.Body).Decode(&cfg); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(cfg.SupportedThinkStates) != 1 || cfg.SupportedThinkStates[0] != "golang" {
		t.Errorf("expected supported domains ['golang'], got '%v'", cfg.SupportedThinkStates)
	}
}

func TestManagementAPI_SpaceSettingsAndShortcuts(t *testing.T) {
	mux, manager := setupManagementAPI(t)
	spaceID := "golang-space"

	if err := manager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
	}); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	getSettingsReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/settings", nil)
	getSettingsRR := httptest.NewRecorder()
	mux.ServeHTTP(getSettingsRR, getSettingsReq)
	if getSettingsRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET settings, got %d", getSettingsRR.Code)
	}

	var initialSettings thinkspace.SpaceSettings
	if err := json.NewDecoder(getSettingsRR.Body).Decode(&initialSettings); err != nil {
		t.Fatalf("decode settings failed: %v", err)
	}
	if !initialSettings.AllowGuidedEpic || initialSettings.AllowAgenticEpic || initialSettings.GuidedAutoContinueSeconds != 300 {
		t.Errorf("unexpected default settings: %+v", initialSettings)
	}

	initialSettings.GuidedAutoContinueSeconds = 180
	initialSettings.AllowAgenticEpic = true
	bodyBytes, err := json.Marshal(initialSettings)
	if err != nil {
		t.Fatalf("marshal settings failed: %v", err)
	}

	putSettingsReq := httptest.NewRequest(http.MethodPut, "/api/spaces/"+spaceID+"/settings", bytes.NewReader(bodyBytes))
	putSettingsRR := httptest.NewRecorder()
	mux.ServeHTTP(putSettingsRR, putSettingsReq)
	if putSettingsRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for PUT settings, got %d (%s)", putSettingsRR.Code, putSettingsRR.Body.String())
	}

	var updatedSettings thinkspace.SpaceSettings
	if err := json.NewDecoder(putSettingsRR.Body).Decode(&updatedSettings); err != nil {
		t.Fatalf("decode updated settings failed: %v", err)
	}
	if updatedSettings.GuidedAutoContinueSeconds != 180 || !updatedSettings.AllowAgenticEpic {
		t.Errorf("unexpected updated settings: %+v", updatedSettings)
	}

	shortcutsReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/shortcuts", nil)
	shortcutsRR := httptest.NewRecorder()
	mux.ServeHTTP(shortcutsRR, shortcutsReq)
	if shortcutsRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET shortcuts, got %d", shortcutsRR.Code)
	}

	var shortcutsResp api.SpaceShortcutsResponse
	if err := json.NewDecoder(shortcutsRR.Body).Decode(&shortcutsResp); err != nil {
		t.Fatalf("decode shortcuts failed: %v", err)
	}
	if shortcutsResp.ThinkState != "golang" || !shortcutsResp.HasChatRole || len(shortcutsResp.Shortcuts) < 3 {
		t.Errorf("expected golang shortcuts with HasChatRole=true, got %+v", shortcutsResp)
	}
	foundEpicCmd := false
	foundGuidedCmd := false
	for _, cmd := range shortcutsResp.Commands {
		if cmd.Slash == "/epic" {
			foundEpicCmd = true
		}
		if cmd.Slash == "/guided" {
			foundGuidedCmd = true
		}
	}
	if !foundEpicCmd || !foundGuidedCmd {
		t.Errorf("expected /guided and /epic in commands when AllowAgenticEpic=true, got %+v", shortcutsResp.Commands)
	}
}

func TestManagementAPI_GetSpaces(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	baseRoot := t.TempDir()
	configsDir := filepath.Join(t.TempDir(), "configs")
	_ = os.MkdirAll(configsDir, 0755)

	yamlContent := `golang:
  type: thinkstate
  name: "Golang Domain"
`
	_ = os.WriteFile(filepath.Join(configsDir, "golang.yaml"), []byte(yamlContent), 0644)
	registry := config.NewRegistry()
	_ = registry.LoadDirectory(configsDir)

	manager := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	appCfg := thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}}

	mgmtAPI := api.NewManagementAPI(registry, manager, appCfg)
	mux := http.NewServeMux()
	mgmtAPI.RegisterHandlers(mux)

	opSpace := "sandbox-operational"
	_ = os.MkdirAll(filepath.Join(baseRoot, opSpace), 0755)
	_ = manager.UpdateSpaceState(opSpace, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	unconfigSpace := "sandbox-unconfigured"
	_ = os.MkdirAll(filepath.Join(baseRoot, unconfigSpace), 0755)

	req := httptest.NewRequest(http.MethodGet, "/api/spaces", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	spaces, err := facade.UnmarshalRESTSpaces(rr.Body.Bytes())
	if err != nil {
		t.Fatalf("failed to unmarshal response via facade: %v", err)
	}

	if len(spaces) != 2 {
		t.Fatalf("expected 2 spaces, got %d", len(spaces))
	}

	for _, s := range spaces {
		if s.ID == opSpace && !s.IsConfigured {
			t.Errorf("expected operational space to be configured")
		}
		if s.ID == unconfigSpace && s.IsConfigured {
			t.Errorf("expected missing state space to be unconfigured")
		}
	}
}

func TestManagementAPI_MountAndListRepos(t *testing.T) {
	mux, _ := setupManagementAPI(t)
	spaceID := "polyglot"

	postBody := `{"name":"go-server","repo_url":"https://github.com/myorg/go-server.git","default_branch":"main","think_state":"golang"}`
	req := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/repos", bytes.NewBufferString(postBody))
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d (%s)", rr.Code, rr.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/repos", nil)
	listRR := httptest.NewRecorder()
	mux.ServeHTTP(listRR, listReq)

	if listRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", listRR.Code)
	}

	var repos []workbench.RepoMount
	if err := json.NewDecoder(listRR.Body).Decode(&repos); err != nil {
		t.Fatalf("failed decoding repos: %v", err)
	}
	if len(repos) != 1 || repos[0].Name != "go-server" || repos[0].ThinkState != "golang" {
		t.Errorf("unexpected mounted repos: %+v", repos)
	}
}

func TestManagementAPI_CreateAndListChats(t *testing.T) {
	mux, _ := setupManagementAPI(t)
	spaceID := "sandbox"

	payload := `{"name": "REST Chat"}`
	req := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/chats", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", rr.Code)
	}

	emptyReq := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/chats", nil)
	emptyRR := httptest.NewRecorder()
	mux.ServeHTTP(emptyRR, emptyReq)
	if emptyRR.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for empty-body chat creation, got %d", emptyRR.Code)
	}

	reqList := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats", nil)
	rrList := httptest.NewRecorder()
	mux.ServeHTTP(rrList, reqList)

	if rrList.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rrList.Code)
	}
}

func TestManagementAPI_GetEvents_GapFillAndPinMutations(t *testing.T) {
	mux, manager := setupManagementAPI(t)
	spaceID := "sandbox"
	chatID := "chat-1"

	chat := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name: thinkgraph.MainSubGraphName,
		},
	}

	event1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "First test event")
	event1.Timestamp = time.Now().Add(-2 * time.Hour)
	event2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Second test event")
	event2.Timestamp = time.Now().Add(-1 * time.Hour)
	event3 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Third test event")
	event3.Timestamp = time.Now()

	_ = manager.GraphRepository().AppendNode(context.Background(), chat, thinkgraph.Node{Event: event1})
	_ = manager.GraphRepository().AppendNode(context.Background(), chat, thinkgraph.Node{Event: event2})
	_ = manager.GraphRepository().AppendNode(context.Background(), chat, thinkgraph.Node{Event: event3})

	t.Run("Fetch By Explicit IDs", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events?ids="+event1.ID.String(), nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rr.Code)
		}

		var nodes []thinkgraph.Node
		if err := json.NewDecoder(rr.Body).Decode(&nodes); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}

		if len(nodes) != 1 || nodes[0].ID != event1.ID {
			t.Errorf("Expected only event1 via ID fetch")
		}
	})

	t.Run("Gap Slice Between Cursor And After Stop Boundary", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodGet,
			"/api/spaces/"+spaceID+"/chats/"+chatID+"/events?limit=20&cursor="+event3.ID.String()+"&after="+event1.ID.String(),
			nil,
		)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rr.Code)
		}

		var nodes []thinkgraph.Node
		_ = json.NewDecoder(rr.Body).Decode(&nodes)

		if len(nodes) != 1 || nodes[0].ID != event2.ID {
			t.Fatalf("expected exact gap slice [event2] strictly between event1 and event3, got %+v", nodes)
		}
	})

	t.Run("Pin Event And Patch Digest Sticky State", func(t *testing.T) {
		pinReq := httptest.NewRequest(
			http.MethodPatch,
			"/api/spaces/"+spaceID+"/chats/"+chatID+"/events/"+event1.ID.String()+"/pin",
			bytes.NewBufferString(`{"pin_context":true}`),
		)
		pinRR := httptest.NewRecorder()
		mux.ServeHTTP(pinRR, pinReq)
		if pinRR.Code != http.StatusNoContent {
			t.Fatalf("expected 204 No Content on pin event, got %d", pinRR.Code)
		}

		nodes, _ := manager.GraphRepository().GetNodes(context.Background(), chat, []string{event1.ID.String()})
		if len(nodes) != 1 || nodes[0].Metadata["pinned_context"] != "true" || nodes[0].Metadata["pinned_ui"] != "true" {
			t.Errorf("expected pinned_context and pinned_ui metadata on event1, got %+v", nodes)
		}

		digestID := uuid.NewV7()
		svc := manager.GetService(spaceID)
		_ = svc.Dispatcher().SaveDigest(context.Background(), chat, thinkgraph.DigestMeta{
			ID:       digestID,
			Title:    "Initial Title",
			Summary:  "Summary body",
			IsSticky: false,
		})

		patchDigestReq := httptest.NewRequest(
			http.MethodPatch,
			"/api/spaces/"+spaceID+"/chats/"+chatID+"/digests/"+digestID.String(),
			bytes.NewBufferString(`{"is_sticky":true,"title":"Pinned Chapter"}`),
		)
		patchDigestRR := httptest.NewRecorder()
		mux.ServeHTTP(patchDigestRR, patchDigestReq)
		if patchDigestRR.Code != http.StatusOK {
			t.Fatalf("expected 200 OK on patch digest, got %d (%s)", patchDigestRR.Code, patchDigestRR.Body.String())
		}

		digests, _ := manager.GraphRepository().GetDigests(context.Background(), chat)
		if len(digests) != 1 || !digests[0].IsSticky || digests[0].Title != "Pinned Chapter" {
			t.Errorf("unexpected patched digest: %+v", digests)
		}
	})

	t.Run("Resolves GraphID From ChatMeta", func(t *testing.T) {
		ctx := context.Background()
		meta, err := manager.CreateChat(ctx, spaceID, "GraphID Chat")
		if err != nil {
			t.Fatalf("CreateChat failed: %v", err)
		}
		gID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
		if err := manager.UpdateChatMeta(spaceID, meta.ID, func(m *thinkspace.ChatMeta) {
			m.BranchGraphIDs = map[string]string{thinkgraph.MainSubGraphName: gID.String()}
		}); err != nil {
			t.Fatalf("UpdateChatMeta failed: %v", err)
		}

		scopedAddr := &thinkgraph.ChatAddress{
			ChatID:    meta.ID,
			ProjectID: spaceID,
			SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: gID},
		}
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Scoped GraphID prompt")
		ev.GraphID = gID
		if err := manager.GraphRepository().AppendNode(ctx, scopedAddr, thinkgraph.Node{Event: ev}); err != nil {
			t.Fatalf("AppendNode failed: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+meta.ID+"/events", nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rr.Code)
		}
		var nodes []thinkgraph.Node
		if err := json.NewDecoder(rr.Body).Decode(&nodes); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if len(nodes) != 1 || nodes[0].ID != ev.ID {
			t.Errorf("expected event %s from BranchGraphIDs, got %+v", ev.ID, nodes)
		}
	})
}

func TestManagementAPI_ContextsLensesAndEventMutations(t *testing.T) {
	mux, manager := setupManagementAPI(t)
	ctx := context.Background()
	spaceID := "sandbox"
	chatID := "chat-mut"

	ctxReq := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/chats/"+chatID+"/contexts", bytes.NewBufferString(`{"content":"Use Go 1.24","tags":["go"]}`))
	ctxRR := httptest.NewRecorder()
	mux.ServeHTTP(ctxRR, ctxReq)
	if ctxRR.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for context, got %d", ctxRR.Code)
	}

	getCtxReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/contexts", nil)
	getCtxRR := httptest.NewRecorder()
	mux.ServeHTTP(getCtxRR, getCtxReq)
	if getCtxRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for GET contexts, got %d", getCtxRR.Code)
	}

	lensReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/lenses/go", nil)
	lensRR := httptest.NewRecorder()
	mux.ServeHTTP(lensRR, lensReq)
	if lensRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for GET lenses, got %d", lensRR.Code)
	}
	var lensResult thinkgraph.LensResult
	if err := json.NewDecoder(lensRR.Body).Decode(&lensResult); err != nil {
		t.Fatalf("failed decoding lens result: %v", err)
	}
	if len(lensResult.SpaceContexts) != 1 || lensResult.SpaceContexts[0].Content != "Use Go 1.24" {
		t.Errorf("unexpected lens result: %+v", lensResult)
	}

	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID, SubGraph: thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName}}
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Original prompt")
	if err := manager.GraphRepository().AppendNode(ctx, chat, thinkgraph.Node{Event: ev}); err != nil {
		t.Fatalf("AppendNode failed: %v", err)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events/"+ev.ID.String(), nil)
	delRR := httptest.NewRecorder()
	mux.ServeHTTP(delRR, delReq)
	if delRR.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on tombstone, got %d", delRR.Code)
	}

	restReq := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events/"+ev.ID.String()+"/restore", nil)
	restRR := httptest.NewRecorder()
	mux.ServeHTTP(restRR, restReq)
	if restRR.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on restore, got %d", restRR.Code)
	}

	updReq := httptest.NewRequest(http.MethodPut, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events/"+ev.ID.String(), bytes.NewBufferString(`{"content":"Edited prompt"}`))
	updRR := httptest.NewRecorder()
	mux.ServeHTTP(updRR, updReq)
	if updRR.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on update, got %d", updRR.Code)
	}

	nodes, err := manager.GraphRepository().GetNodes(ctx, chat, []string{ev.ID.String()})
	if err != nil || len(nodes) != 1 || nodes[0].Content != "Edited prompt" {
		t.Errorf("expected updated node content 'Edited prompt', got %+v (err=%v)", nodes, err)
	}
}
