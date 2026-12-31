package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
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
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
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

	var pbCfg pb.AppConfig
	if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &pbCfg); err != nil {
		t.Fatalf("strict protojson decode failed: %v", err)
	}
	if len(pbCfg.SupportedThinkStates) != 1 || pbCfg.SupportedThinkStates[0] != "golang" {
		t.Errorf("expected supported domains ['golang'], got '%v'", pbCfg.SupportedThinkStates)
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

	var pbInitial pb.SpaceSettings
	if err := strictProtoUnmarshaler.Unmarshal(getSettingsRR.Body.Bytes(), &pbInitial); err != nil {
		t.Fatalf("strict protojson settings decode failed: %v", err)
	}
	initialSettings, err := facade.UnmarshalRESTSpaceSettings(getSettingsRR.Body.Bytes())
	if err != nil {
		t.Fatalf("facade decode settings failed: %v", err)
	}
	if !initialSettings.AllowGuidedEpic || initialSettings.AllowAgenticEpic || initialSettings.GuidedAutoContinueSeconds != 300 {
		t.Errorf("unexpected default settings: %+v", initialSettings)
	}

	initialSettings.GuidedAutoContinueSeconds = 180
	initialSettings.AllowAgenticEpic = true
	bodyBytes, err := facade.MarshalRESTSpaceSettings(initialSettings)
	if err != nil {
		t.Fatalf("marshal settings failed: %v", err)
	}

	putSettingsReq := httptest.NewRequest(http.MethodPut, "/api/spaces/"+spaceID+"/settings", bytes.NewReader(bodyBytes))
	putSettingsRR := httptest.NewRecorder()
	mux.ServeHTTP(putSettingsRR, putSettingsReq)
	if putSettingsRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for PUT settings, got %d (%s)", putSettingsRR.Code, putSettingsRR.Body.String())
	}

	updatedSettings, err := facade.UnmarshalRESTSpaceSettings(putSettingsRR.Body.Bytes())
	if err != nil {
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

	var pbCatalog pb.SpaceShortcutsCatalog
	if err := strictProtoUnmarshaler.Unmarshal(shortcutsRR.Body.Bytes(), &pbCatalog); err != nil {
		t.Fatalf("strict protojson shortcuts decode failed: %v", err)
	}
	shortcutsResp, err := facade.UnmarshalRESTSpaceShortcuts(shortcutsRR.Body.Bytes())
	if err != nil {
		t.Fatalf("decode shortcuts failed: %v", err)
	}
	if shortcutsResp.SourceRoot != "main" || shortcutsResp.ThinkState != "golang" || !shortcutsResp.HasChatRole || len(shortcutsResp.Shortcuts) < 3 {
		t.Errorf("expected golang shortcuts on main root with HasChatRole=true, got %+v", shortcutsResp)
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
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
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

func TestManagementAPI_CreateSpaceAndConfiguredChatOptions(t *testing.T) {
	mux, manager := setupManagementAPI(t)

	// 1. POST /api/spaces creates slugified space directory + workbench/main + persisted display Name
	createSpaceBody, _ := facade.MarshalRESTCreateSpaceRequest(facade.CreateSpaceInput{
		Name:       "Early Mediterranean Societies",
		ThinkState: "concept",
	})
	createSpaceReq := httptest.NewRequest(http.MethodPost, "/api/spaces", bytes.NewReader(createSpaceBody))
	createSpaceRR := httptest.NewRecorder()
	mux.ServeHTTP(createSpaceRR, createSpaceReq)
	if createSpaceRR.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for POST /api/spaces, got %d (%s)", createSpaceRR.Code, createSpaceRR.Body.String())
	}

	createdSpace, err := facade.UnmarshalRESTSpaceInfo(createSpaceRR.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTSpaceInfo failed: %v", err)
	}
	if createdSpace.ID != "early-mediterranean-societies" || createdSpace.Name != "Early Mediterranean Societies" || !createdSpace.IsConfigured {
		t.Fatalf("unexpected created space info: %+v", createdSpace)
	}
	if _, err := os.Stat(manager.SourceRootDirectory(createdSpace.ID, "main")); err != nil {
		t.Errorf("expected default workbench/main root materialized on CreateSpace: %v", err)
	}

	// Duplicate POST /api/spaces returns 409 Conflict
	dupReq := httptest.NewRequest(http.MethodPost, "/api/spaces", bytes.NewReader(createSpaceBody))
	dupRR := httptest.NewRecorder()
	mux.ServeHTTP(dupRR, dupReq)
	if dupRR.Code != http.StatusConflict {
		t.Errorf("expected 409 Conflict on duplicate space creation, got %d", dupRR.Code)
	}

	// GET /api/spaces returns human-friendly display Name
	listSpacesReq := httptest.NewRequest(http.MethodGet, "/api/spaces", nil)
	listSpacesRR := httptest.NewRecorder()
	mux.ServeHTTP(listSpacesRR, listSpacesReq)
	listedSpaces, err := facade.UnmarshalRESTSpaces(listSpacesRR.Body.Bytes())
	if err != nil || len(listedSpaces) != 1 || listedSpaces[0].Name != "Early Mediterranean Societies" {
		t.Errorf("expected GET /api/spaces to surface persisted display Name, got %+v (err=%v)", listedSpaces, err)
	}

	// 2. POST /api/spaces/{space_id}/chats with SourceRoot, ActiveThinkState, and FocusPrompt
	chatPayload := `{"name":"Ugarit Trade","sourceRoot":"ugarit-texts","activeThinkState":"concept","focusPrompt":"Focus on Late Bronze Age commercial letters in docs/ugarit/."}`
	chatReq := httptest.NewRequest(http.MethodPost, "/api/spaces/"+createdSpace.ID+"/chats", bytes.NewBufferString(chatPayload))
	chatRR := httptest.NewRecorder()
	mux.ServeHTTP(chatRR, chatReq)
	if chatRR.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for configured chat, got %d (%s)", chatRR.Code, chatRR.Body.String())
	}

	createdChat, err := facade.UnmarshalRESTChatMeta(chatRR.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRESTChatMeta failed: %v", err)
	}
	if createdChat.SourceRoot != "ugarit-texts" || createdChat.ActiveThinkState != "concept" {
		t.Errorf("expected SourceRoot='ugarit-texts' and ActiveThinkState='concept', got %+v", createdChat)
	}

	// FocusPrompt is persisted as an initial SpaceContext on the new chat
	getCtxReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+createdSpace.ID+"/chats/"+createdChat.ID+"/contexts", nil)
	getCtxRR := httptest.NewRecorder()
	mux.ServeHTTP(getCtxRR, getCtxReq)
	if getCtxRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for GET contexts, got %d", getCtxRR.Code)
	}
	var ctxList pb.SpaceContextList
	if err := strictProtoUnmarshaler.Unmarshal(getCtxRR.Body.Bytes(), &ctxList); err != nil {
		t.Fatalf("strict SpaceContextList decode failed: %v", err)
	}
	if len(ctxList.Contexts) != 1 || ctxList.Contexts[0].Content != "Focus on Late Bronze Age commercial letters in docs/ugarit/." {
		t.Errorf("expected initial focusPrompt saved as SpaceContext, got %+v", ctxList.Contexts)
	}
}

func TestManagementAPI_MountAndListRepos(t *testing.T) {
	mux, _ := setupManagementAPI(t)
	spaceID := "polyglot"

	postBytes, _ := facade.MarshalRESTRepoMount(workbench.RepoMount{
		Name:          "go-server",
		RepoURL:       "https://github.com/myorg/go-server.git",
		DefaultBranch: "main",
		ThinkState:    "golang",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/spaces/"+spaceID+"/repos", bytes.NewReader(postBytes))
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

	repos, err := facade.UnmarshalRESTRepoMountList(listRR.Body.Bytes())
	if err != nil {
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

	created, err := facade.UnmarshalRESTChatMeta(rr.Body.Bytes())
	if err != nil || created.Name != "REST Chat" || created.CreatedAt.IsZero() || created.SourceRoot != "main" {
		t.Fatalf("expected valid protojson ChatMeta with non-zero createdAt and default sourceRoot 'main', got %+v (err=%v)", created, err)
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
	chats, err := facade.UnmarshalRESTChatMetaList(rrList.Body.Bytes())
	if err != nil || len(chats) != 2 {
		t.Fatalf("expected 2 chats in ChatMetaList, got %+v (err=%v)", chats, err)
	}
}

func TestManagementAPI_GetDigests_KindFilteringAndBackwardCursorHorizon(t *testing.T) {
	mux, manager := setupManagementAPI(t)
	ctx := context.Background()
	spaceID := "sandbox"
	chatID := "chat-digests"
	chat := &thinkgraph.ChatAddress{ChatID: chatID, ProjectID: spaceID}
	svc := manager.GetService(spaceID)

	id1 := uuid.MustParse("01950000-0000-7000-8000-000000000001")
	id2 := uuid.MustParse("01950000-0000-7000-8000-000000000002")
	id3 := uuid.MustParse("01950000-0000-7000-8000-000000000003")

	for _, d := range []thinkgraph.DigestMeta{
		{ID: id1, Kind: "", Title: "Legacy Implicit Main", Summary: "Defaults to main"},
		{ID: id2, Kind: thinkgraph.DigestKindAside, Title: "Aside Tangent", Summary: "Off-record tangent"},
		{ID: id3, Kind: thinkgraph.DigestKindMain, Title: "Latest Main Chapter", Summary: "Newest chapter"},
	} {
		if err := svc.Dispatcher().SaveDigest(ctx, chat, d); err != nil {
			t.Fatalf("SaveDigest(%s) failed: %v", d.Title, err)
		}
	}

	fetch := func(query string) *pb.DigestList {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/digests"+query, nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET digests%s returned %d: %s", query, rr.Code, rr.Body.String())
		}
		var list pb.DigestList
		if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &list); err != nil {
			t.Fatalf("strict DigestList decode failed: %v", err)
		}
		return &list
	}

	// 1. Unfiltered returns all 3 in chronological order with explicit pb.DigestKind enum values
	all := fetch("")
	if len(all.Digests) != 3 ||
		all.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_MAIN ||
		all.Digests[1].Kind != pb.DigestKind_DIGEST_KIND_ASIDE ||
		all.Digests[2].Kind != pb.DigestKind_DIGEST_KIND_MAIN {
		t.Fatalf("unexpected unfiltered digests: %+v", all.Digests)
	}

	// 2. ?kind=main excludes aside digests while keeping legacy empty-kind digests as DIGEST_KIND_MAIN
	mainOnly := fetch("?kind=main")
	if len(mainOnly.Digests) != 2 ||
		mainOnly.Digests[0].Id != id1.String() ||
		mainOnly.Digests[1].Id != id3.String() {
		t.Fatalf("expected 2 main digests [id1, id3], got %+v", mainOnly.Digests)
	}

	// 3. ?kind=aside returns only aside digests
	asideOnly := fetch("?kind=aside")
	if len(asideOnly.Digests) != 1 ||
		asideOnly.Digests[0].Id != id2.String() ||
		asideOnly.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_ASIDE {
		t.Fatalf("expected 1 aside digest [id2], got %+v", asideOnly.Digests)
	}

	// 4. Backward TOC pagination (?kind=main&cursor=id3&limit=1) returns older main digest before cursor
	olderPage := fetch("?kind=main&cursor=" + id3.String() + "&limit=1")
	if len(olderPage.Digests) != 1 || olderPage.Digests[0].Id != id1.String() {
		t.Fatalf("expected older page before id3 to return [id1], got %+v", olderPage.Digests)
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

	t.Run("Fetch By Explicit IDs Returns Projected GraphEventList", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events?ids="+event1.ID.String(), nil)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rr.Code)
		}

		var evList pb.GraphEventList
		if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &evList); err != nil {
			t.Fatalf("Failed strict protojson decode of GraphEventList: %v", err)
		}

		if len(evList.Events) != 1 || evList.Events[0].Id != event1.ID.String() {
			t.Errorf("Expected only event1 via ID fetch, got %+v", evList.Events)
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

		var evList pb.GraphEventList
		if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &evList); err != nil {
			t.Fatalf("strict protojson decode failed: %v", err)
		}

		if len(evList.Events) != 1 || evList.Events[0].Id != event2.ID.String() {
			t.Fatalf("expected exact gap slice [event2] strictly between event1 and event3, got %+v", evList.Events)
		}
	})

	t.Run("Pin Event And Patch Digest Sticky State", func(t *testing.T) {
		pinReq := httptest.NewRequest(
			http.MethodPatch,
			"/api/spaces/"+spaceID+"/chats/"+chatID+"/events/"+event1.ID.String()+"/pin",
			bytes.NewBufferString(`{"pinContext":true}`),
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
			bytes.NewBufferString(`{"isSticky":true,"title":"Pinned Chapter"}`),
		)
		patchDigestRR := httptest.NewRecorder()
		mux.ServeHTTP(patchDigestRR, patchDigestReq)
		if patchDigestRR.Code != http.StatusOK {
			t.Fatalf("expected 200 OK on patch digest, got %d (%s)", patchDigestRR.Code, patchDigestRR.Body.String())
		}

		var patchedProto pb.DigestMeta
		if err := strictProtoUnmarshaler.Unmarshal(patchDigestRR.Body.Bytes(), &patchedProto); err != nil {
			t.Fatalf("strict protojson DigestMeta decode failed: %v", err)
		}
		if !patchedProto.IsSticky ||
			patchedProto.Title != "Pinned Chapter" ||
			patchedProto.Kind != pb.DigestKind_DIGEST_KIND_MAIN {
			t.Errorf("unexpected patched digest proto: %+v", &patchedProto)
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
		var evList pb.GraphEventList
		if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &evList); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if len(evList.Events) != 1 || evList.Events[0].Id != ev.ID.String() {
			t.Errorf("expected event %s from BranchGraphIDs, got %+v", ev.ID, evList.Events)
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
	var ctxList pb.SpaceContextList
	if err := strictProtoUnmarshaler.Unmarshal(getCtxRR.Body.Bytes(), &ctxList); err != nil || len(ctxList.Contexts) != 1 {
		t.Fatalf("unexpected SpaceContextList: %+v (err=%v)", &ctxList, err)
	}

	lensReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/lenses/go", nil)
	lensRR := httptest.NewRecorder()
	mux.ServeHTTP(lensRR, lensReq)
	if lensRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for GET lenses, got %d", lensRR.Code)
	}
	var lensResult pb.LensResult
	if err := strictProtoUnmarshaler.Unmarshal(lensRR.Body.Bytes(), &lensResult); err != nil {
		t.Fatalf("failed decoding lens result: %v", err)
	}
	if len(lensResult.SpaceContexts) != 1 || lensResult.SpaceContexts[0].Content != "Use Go 1.24" {
		t.Errorf("unexpected lens result: %+v", &lensResult)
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

func TestManagementAPI_ColdBootJITLedgerSyncAndPathSegmentGuards(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()

	// Regression: Write an event ONLY to FileLedger on disk and boot with an empty BadgerDB
	diskLedger := thinkgraph.NewFileLedger(100, baseRoot)
	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	addr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "cold-chat",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: mainGID},
	}
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Cold boot disk-only prompt")
	ev.GraphID = mainGID
	if err := diskLedger.AppendEvent(ctx, addr, ev); err != nil {
		t.Fatalf("diskLedger.AppendEvent failed: %v", err)
	}

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	coldGraph, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer coldGraph.Close()

	mgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, coldGraph)
	_ = mgr.UpdateChatMeta("golang", "cold-chat", func(m *thinkspace.ChatMeta) {})
	_, _ = mgr.CreateChat(ctx, "golang", "temp")
	_ = os.WriteFile(
		filepath.Join(baseRoot, "golang", "chats", "cold-chat", "meta.json"),
		[]byte(`{"id":"cold-chat","name":"Cold","active_branch":"main","branch_graph_ids":{"main":"`+mainGID.String()+`"}}`),
		0644,
	)

	reg, _ := config.NewDefaultRegistry()
	mgmt := api.NewManagementAPI(reg, mgr, thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}})
	mux := http.NewServeMux()
	mgmt.RegisterHandlers(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/spaces/golang/chats/cold-chat/events", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", rr.Code, rr.Body.String())
	}
	var evList pb.GraphEventList
	if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &evList); err != nil {
		t.Fatalf("decode GraphEventList failed: %v", err)
	}
	if len(evList.Events) != 1 || evList.Events[0].Id != ev.ID.String() {
		t.Errorf("expected cold-boot REST GET /events to JIT-sync disk event %s, got %+v", ev.ID, evList.Events)
	}

	badReq := httptest.NewRequest(http.MethodGet, "/api/spaces/golang/chats/configs/events", nil)
	badRR := httptest.NewRecorder()
	mux.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for reserved chat_id 'configs', got %d", badRR.Code)
	}
}

func TestManagementAPI_BatchUpdateEventTagsAndPatchDigestTags(t *testing.T) {
	mux, manager := setupManagementAPI(t)
	ctx := context.Background()
	spaceID := "movies"
	chatID := "noir"

	chat := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName},
	}
	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Sinners prompt")
	ev1.Tags = []string{"noir", "humphrey-bogart"}
	ev2 := thinkgraph.NewEvent(thinkgraph.EventModel, "Sinners reply")
	ev2.Tags = []string{"noir", "humphrey-bogart"}
	_ = manager.GraphRepository().AppendNode(ctx, chat, thinkgraph.Node{Event: ev1})
	_ = manager.GraphRepository().AppendNode(ctx, chat, thinkgraph.Node{Event: ev2})

	batchBody := `{"eventIds":["` + ev1.ID.String() + `","` + ev2.ID.String() + `"],"addTags":["[Sinners]","#Blues"],"removeTags":["noir","humphrey-bogart"]}`
	batchReq := httptest.NewRequest(http.MethodPatch, "/api/spaces/"+spaceID+"/chats/"+chatID+"/events/tags", bytes.NewBufferString(batchBody))
	batchRR := httptest.NewRecorder()
	mux.ServeHTTP(batchRR, batchReq)
	if batchRR.Code != http.StatusOK {
		t.Fatalf("PATCH /events/tags returned %d: %s", batchRR.Code, batchRR.Body.String())
	}

	var batchResp pb.BatchUpdateEventTagsResponse
	if err := strictProtoUnmarshaler.Unmarshal(batchRR.Body.Bytes(), &batchResp); err != nil {
		t.Fatalf("strict BatchUpdateEventTagsResponse decode failed: %v", err)
	}
	if len(batchResp.Events) != 2 || len(batchResp.Events[0].Tags) != 2 || batchResp.Events[0].Tags[0] != "sinners" {
		t.Errorf("unexpected updated event tags: %+v", batchResp.Events)
	}

	// Verify lens index updated in BadgerDB
	sinnersLensReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/chats/"+chatID+"/lenses/sinners", nil)
	sinnersLensRR := httptest.NewRecorder()
	mux.ServeHTTP(sinnersLensRR, sinnersLensReq)
	var lens pb.LensResult
	_ = strictProtoUnmarshaler.Unmarshal(sinnersLensRR.Body.Bytes(), &lens)
	if len(lens.Events) != 2 {
		t.Errorf("expected 2 events re-indexed under 'sinners' lens, got %d", len(lens.Events))
	}

	// Patch digest tags with replaceTags=true
	digestID := uuid.NewV7()
	_ = manager.GetService(spaceID).Dispatcher().SaveDigest(ctx, chat, thinkgraph.DigestMeta{
		ID:      digestID,
		Title:   "Sinners Chapter",
		Summary: "Delta blues",
		Tags:    []string{"old-tag"},
	})
	patchDigReq := httptest.NewRequest(
		http.MethodPatch,
		"/api/spaces/"+spaceID+"/chats/"+chatID+"/digests/"+digestID.String(),
		bytes.NewBufferString(`{"tags":["[Film]","sinners"],"replaceTags":true}`),
	)
	patchDigRR := httptest.NewRecorder()
	mux.ServeHTTP(patchDigRR, patchDigReq)
	if patchDigRR.Code != http.StatusOK {
		t.Fatalf("PATCH digest tags returned %d: %s", patchDigRR.Code, patchDigRR.Body.String())
	}
	var patchedDig pb.DigestMeta
	_ = strictProtoUnmarshaler.Unmarshal(patchDigRR.Body.Bytes(), &patchedDig)
	if len(patchedDig.Tags) != 2 || patchedDig.Tags[0] != "film" || patchedDig.Tags[1] != "sinners" {
		t.Errorf("expected replaced digest tags [film sinners], got %v", patchedDig.Tags)
	}
}