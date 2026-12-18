package thinkspace_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mockFactoryEngine struct {
	repoRoot     string
	mountedRepos []workbench.RepoMount
	headSHA      string
	headsByRepo  map[string]string
}

func (m *mockFactoryEngine) InitWorkbench(context.Context, string) error              { return nil }
func (m *mockFactoryEngine) Snapshot(context.Context, string, string) (string, error) { return "", nil }
func (m *mockFactoryEngine) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (m *mockFactoryEngine) PreviewCandidate(context.Context, string, string) error { return nil }
func (m *mockFactoryEngine) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "", nil
}
func (m *mockFactoryEngine) Accept(context.Context, string, string, string) error { return nil }
func (m *mockFactoryEngine) Reject(context.Context, string, string, string) error { return nil }
func (m *mockFactoryEngine) MountRepo(_ context.Context, mount workbench.RepoMount) error {
	m.mountedRepos = append(m.mountedRepos, mount)
	return nil
}
func (m *mockFactoryEngine) Head(context.Context) (string, error) {
	return m.headSHA, nil
}
func (m *mockFactoryEngine) Heads(context.Context) (map[string]string, error) {
	return m.headsByRepo, nil
}

func TestServiceManager_LazyLoading(t *testing.T) {
	baseRoot := t.TempDir()

	var capturedRoots []string
	factory := func(repoRoot string) workbench.Versioner {
		capturedRoots = append(capturedRoots, repoRoot)
		return &mockFactoryEngine{repoRoot: repoRoot}
	}

	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, factory, nil)

	golangService := manager.GetService("golang")
	if golangService == nil {
		t.Fatal("expected a valid service for 'golang'")
	}
	if golangService.SourceRoot() != thinkspace.DefaultSourceRootID {
		t.Errorf("expected default SourceRoot %q, got %q", thinkspace.DefaultSourceRootID, golangService.SourceRoot())
	}

	expectedRoot := filepath.Join(baseRoot, "golang", thinkspace.WorkbenchLocation, thinkspace.DefaultSourceRootID)
	if len(capturedRoots) != 1 || capturedRoots[0] != expectedRoot {
		t.Errorf("factory did not receive correct repo root. Expected %s, got %v", expectedRoot, capturedRoots)
	}

	cachedService := manager.GetService("golang")
	if cachedService != golangService {
		t.Error("manager did not return the cached service pointer")
	}

	explicitMainService := manager.GetServiceForRoot("golang", "main")
	if explicitMainService != golangService {
		t.Error("GetServiceForRoot('golang', 'main') did not return the same cached pointer as GetService('golang')")
	}

	pythonService := manager.GetService("python")
	if pythonService == golangService {
		t.Error("manager returned the same service pointer for different spaces")
	}
}

func TestServiceManager_MountRepoAndMultiHeadTrailers(t *testing.T) {
	baseRoot := t.TempDir()
	ctx := context.Background()

	enginesByDir := make(map[string]*mockFactoryEngine)
	var mu sync.Mutex
	factory := func(repoRoot string) workbench.Versioner {
		base := filepath.Base(repoRoot)
		sha := "0000000000000000000000000000000000000000"
		switch base {
		case "go-server":
			sha = "1111111111111111111111111111111111111111"
		case "angular-view":
			sha = "2222222222222222222222222222222222222222"
		}
		eng := &mockFactoryEngine{
			repoRoot: repoRoot,
			headSHA:  sha,
		}
		mu.Lock()
		enginesByDir[repoRoot] = eng
		mu.Unlock()
		return eng
	}

	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, factory, nil)
	manager.SetRepoCloner(func(_ context.Context, _ string, _ string, destDir string) error {
		return os.MkdirAll(filepath.Join(destDir, ".git"), 0755)
	})

	spaceID := "polyglot-space"
	mainSvc := manager.GetService(spaceID)
	if mainSvc == nil {
		t.Fatal("expected valid default service")
	}

	if err := manager.MountRepo(ctx, spaceID, workbench.RepoMount{
		Name:       "go-server",
		RepoURL:    "https://github.com/myorg/go-server.git",
		ThinkState: "golang",
	}); err != nil {
		t.Fatalf("MountRepo(go-server) failed: %v", err)
	}

	if err := manager.MountRepo(ctx, spaceID, workbench.RepoMount{
		Name:          "angular-view",
		RepoURL:       "https://github.com/myorg/angular-view.git",
		DefaultBranch: "develop",
		ThinkState:    "angular",
	}); err != nil {
		t.Fatalf("MountRepo(angular-view) failed: %v", err)
	}

	if err := manager.MountRepo(ctx, spaceID, workbench.RepoMount{
		Name:    "go-server",
		RepoURL: "https://github.com/myorg/go-server.git",
	}); err == nil {
		t.Errorf("expected duplicate MountRepo to fail")
	}

	if err := manager.MountRepo(ctx, spaceID, workbench.RepoMount{
		Name:    "../escape",
		RepoURL: "https://github.com/myorg/evil.git",
	}); err == nil {
		t.Errorf("expected path traversal MountRepo name to fail")
	}

	repos, err := manager.ListRepos(spaceID)
	if err != nil || len(repos) != 2 {
		t.Fatalf("expected 2 mounted repos, got %+v (err=%v)", repos, err)
	}

	roots, err := manager.ListRoots(spaceID)
	if err != nil || len(roots) != 3 {
		t.Fatalf("expected 3 SourceRoots [main, go-server, angular-view], got %+v (err=%v)", roots, err)
	}

	state, err := manager.GetSpaceState(spaceID)
	if err != nil || state.ThinkState != "golang" {
		t.Errorf("expected SpaceState.ThinkState to default to 'golang', got %+v (err=%v)", state, err)
	}

	goSvc := manager.GetServiceForRoot(spaceID, "go-server")
	ngSvc := manager.GetServiceForRoot(spaceID, "angular-view")
	if goSvc == nil || ngSvc == nil || goSvc == mainSvc || goSvc == ngSvc {
		t.Fatalf("expected distinct per-root Service instances for main, go-server, and angular-view")
	}
	if ngSvc.DefaultBranch() != "develop" {
		t.Errorf("expected angular-view DefaultBranch 'develop', got %q", ngSvc.DefaultBranch())
	}
	if gotGoHead := goSvc.WorkbenchHead(ctx); gotGoHead != "go-server=1111111111111111111111111111111111111111" {
		t.Errorf("unexpected go-server WorkbenchHead: %q", gotGoHead)
	}
	if gotNgHead := ngSvc.WorkbenchHead(ctx); gotNgHead != "angular-view=2222222222222222222222222222222222222222" {
		t.Errorf("unexpected angular-view WorkbenchHead: %q", gotNgHead)
	}
}

func TestServiceManager_MultiRootServicesAlphaMigrationAndChatOptions(t *testing.T) {
	baseRoot := t.TempDir()
	ctx := context.Background()
	graphDB := newInMemoryBadger(t)

	spaceID := "evolved-space"
	legacyWB := filepath.Join(baseRoot, spaceID, "workbench")
	if err := os.MkdirAll(filepath.Join(legacyWB, ".git"), 0755); err != nil {
		t.Fatalf("MkdirAll(legacy .git) failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(legacyWB, "docs"), 0755); err != nil {
		t.Fatalf("MkdirAll(legacy docs) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyWB, "docs", "notes.md"), []byte("# Bronze Age\n"), 0644); err != nil {
		t.Fatalf("WriteFile(notes.md) failed: %v", err)
	}

	var scaffoldedStates []string
	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, func(repoRoot string) workbench.Versioner {
		return &mockFactoryEngine{repoRoot: repoRoot}
	}, graphDB)
	manager.SetThinkStateConfigScaffolder(func(_ string, ts string) (string, bool, error) {
		scaffoldedStates = append(scaffoldedStates, ts)
		return ts + ".yaml", true, nil
	})

	// 1. Opening default service automatically migrates legacy flat workbench/* into workbench/main/*
	mainSvc := manager.GetService(spaceID)
	if mainSvc == nil {
		t.Fatal("expected valid main service")
	}
	migratedNotes := filepath.Join(baseRoot, spaceID, "workbench", "main", "docs", "notes.md")
	if raw, err := os.ReadFile(migratedNotes); err != nil || string(raw) != "# Bronze Age\n" {
		t.Fatalf("expected legacy flat workbench file migrated to %s, got %q (err=%v)", migratedNotes, string(raw), err)
	}

	// 2. Add a secondary containerized SourceRoot and verify shared Dispatcher across roots
	createdRoot, err := manager.CreateOrCloneRoot(ctx, spaceID, thinkspace.SourceRoot{
		ID:          "ng-ui",
		Name:        "Angular Frontend",
		Runtime:     thinkstate.RuntimeContainer,
		ThinkStates: []string{"typescript"},
	})
	if err != nil {
		t.Fatalf("CreateOrCloneRoot(ng-ui) failed: %v", err)
	}
	if createdRoot.Runtime != thinkstate.RuntimeContainer || !slices.Contains(scaffoldedStates, "typescript") {
		t.Errorf("unexpected createdRoot=%+v scaffolded=%v", createdRoot, scaffoldedStates)
	}

	uiSvc := manager.GetServiceForRoot(spaceID, "ng-ui")
	if uiSvc == nil || uiSvc == mainSvc {
		t.Fatalf("expected distinct Service for ng-ui root")
	}
	if uiSvc.Dispatcher() == nil || uiSvc.Dispatcher() != mainSvc.Dispatcher() {
		t.Errorf("expected all root Services in the same ThinkSpace to share one Dispatcher")
	}

	// 3. UpdateRoot mutates root Runtime/ThinkStates and persists per-ThinkState SafeLocal policy in space.json
	updatedMain, err := manager.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeLocal
		r.ThinkStates = []string{"golang", "typescript"}
	})
	if err != nil || len(updatedMain.ThinkStates) != 2 {
		t.Fatalf("UpdateRoot(main) failed: %+v (err=%v)", updatedMain, err)
	}
	if err := manager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.SetThinkStateSafeLocal("typescript", true)
		s.SetThinkStateSafeLocal("golang", false)
	}); err != nil {
		t.Fatalf("UpdateSpaceState(SetThinkStateSafeLocal) failed: %v", err)
	}

	st, err := manager.GetSpaceState(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceState failed: %v", err)
	}
	tsCfg := thinkstate.Config{Name: "typescript", Runtime: thinkstate.RuntimeContainer}
	goCfg := thinkstate.Config{Name: "golang", Runtime: thinkstate.RuntimeLocal}

	// On 'main' (RuntimeLocal): typescript is SafeLocal=true, golang is SafeLocal=false!
	if !st.IsEffectiveRootSafeLocal("main", "typescript", tsCfg) {
		t.Errorf("expected typescript on local 'main' root to enforce SafeLocal=true")
	}
	if st.IsEffectiveRootSafeLocal("main", "golang", goCfg) {
		t.Errorf("expected golang on local 'main' root to have SafeLocal=false")
	}
	// On 'ng-ui' (RuntimeContainer): container isolation overrides SafeLocal to false so full tests run!
	if st.IsEffectiveRootSafeLocal("ng-ui", "typescript", tsCfg) {
		t.Errorf("expected typescript on containerized 'ng-ui' root to report IsEffectiveRootSafeLocal=false")
	}

	// 4. CreateChatWithOptions binds chat to 'ng-ui' and 'angular' ThinkState
	chatMeta, err := manager.CreateChatWithOptions(ctx, spaceID, thinkspace.CreateChatOptions{
		Name:             "Angular Scaffold UI",
		SourceRoot:       "ng-ui",
		ActiveThinkState: "angular",
	})
	if err != nil {
		t.Fatalf("CreateChatWithOptions failed: %v", err)
	}
	if chatMeta.SourceRoot != "ng-ui" || chatMeta.EffectiveSourceRoot() != "ng-ui" || chatMeta.ActiveThinkState != "angular" {
		t.Errorf("unexpected ChatMeta from CreateChatWithOptions: %+v", chatMeta)
	}
	if !slices.Contains(scaffoldedStates, "angular") {
		t.Errorf("expected CreateChatWithOptions to lazily scaffold initial ThinkState 'angular', got %v", scaffoldedStates)
	}
}

func TestServiceManager_ChatManagement(t *testing.T) {
	baseRoot := t.TempDir()
	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, func(string) workbench.Versioner { return nil }, nil)
	ctx := context.Background()

	spaceID := "golang"

	explicitMeta, err := manager.CreateChat(ctx, spaceID, "Architecture Discussion")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	if explicitMeta.ID != "architecture-discussion" {
		t.Errorf("Expected slug ID 'architecture-discussion', got %q", explicitMeta.ID)
	}
	if explicitMeta.Name != "Architecture Discussion" {
		t.Errorf("Expected explicit name, got %s", explicitMeta.Name)
	}
	if explicitMeta.ActiveBranch != "main" {
		t.Errorf("Expected ActiveBranch 'main', got %s", explicitMeta.ActiveBranch)
	}
	if explicitMeta.EffectiveSourceRoot() != "main" {
		t.Errorf("Expected EffectiveSourceRoot 'main', got %s", explicitMeta.EffectiveSourceRoot())
	}

	dupMeta1, err := manager.CreateChat(ctx, spaceID, "Architecture Discussion")
	if err != nil {
		t.Fatalf("CreateChat(dup1) failed: %v", err)
	}
	if dupMeta1.ID != "architecture-discussion_01" {
		t.Errorf("Expected collision slug 'architecture-discussion_01', got %q", dupMeta1.ID)
	}

	dupMeta2, err := manager.CreateChat(ctx, spaceID, "Architecture Discussion")
	if err != nil {
		t.Fatalf("CreateChat(dup2) failed: %v", err)
	}
	if dupMeta2.ID != "architecture-discussion_02" {
		t.Errorf("Expected collision slug 'architecture-discussion_02', got %q", dupMeta2.ID)
	}

	reservedMeta, err := manager.CreateChat(ctx, spaceID, "configs")
	if err != nil {
		t.Fatalf("CreateChat(configs) failed: %v", err)
	}
	if reservedMeta.ID != "chat" {
		t.Errorf("Expected reserved name 'configs' to fall back to 'chat', got %q", reservedMeta.ID)
	}

	autoMeta1, err := manager.CreateChat(ctx, spaceID, "")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	if autoMeta1.Name != "New Conversation" || autoMeta1.ID != "new-conversation" {
		t.Errorf("Expected 'New Conversation' / 'new-conversation', got %q / %q", autoMeta1.Name, autoMeta1.ID)
	}

	autoMeta2, err := manager.CreateChat(ctx, spaceID, " ")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	if autoMeta2.Name != "New Conversation (1)" || autoMeta2.ID != "new-conversation-1" {
		t.Errorf("Expected 'New Conversation (1)' / 'new-conversation-1', got %q / %q", autoMeta2.Name, autoMeta2.ID)
	}

	chats, err := manager.ListChats(ctx, spaceID)
	if err != nil {
		t.Fatalf("ListChats failed: %v", err)
	}
	if len(chats) != 6 {
		t.Fatalf("Expected 6 chats, got %d", len(chats))
	}
	if chats[0].ID != autoMeta2.ID {
		t.Errorf("Expected newest chat first in list")
	}
	if chats[len(chats)-1].ID != explicitMeta.ID {
		t.Errorf("Expected oldest chat last in list")
	}
}

func TestServiceManager_SpaceSettingsManagement(t *testing.T) {
	baseRoot := t.TempDir()
	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, func(string) workbench.Versioner { return nil }, nil)
	spaceID := "golang"

	settings, err := manager.GetSpaceSettings(spaceID)
	if err != nil {
		t.Fatalf("Expected safe defaults for missing settings, got error: %v", err)
	}
	if !settings.ReviewPolicy.Active || settings.ReviewPolicy.MinTokens != 200 || settings.ReviewPolicy.IncludePersona {
		t.Errorf("Unexpected default ReviewPolicy: %+v", settings.ReviewPolicy)
	}
	if !settings.WorkerReviewPolicy.Active || settings.WorkerReviewPolicy.MinTokens != 200 {
		t.Errorf("Unexpected default WorkerReviewPolicy: %+v", settings.WorkerReviewPolicy)
	}
	if !settings.AllowGuidedEpic || settings.AllowAgenticEpic {
		t.Errorf("Unexpected default epic permissions: guided=%v agentic=%v", settings.AllowGuidedEpic, settings.AllowAgenticEpic)
	}
	if settings.GuidedAutoContinueSeconds != thinkspace.DefaultGuidedAutoContinueSeconds {
		t.Errorf("Expected default GuidedAutoContinueSeconds=%d, got %d",
			thinkspace.DefaultGuidedAutoContinueSeconds, settings.GuidedAutoContinueSeconds)
	}

	err = manager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ReviewPolicy.Active = false
		s.ReviewPolicy.MinTokens = 500
		s.ReviewPolicy.IncludePersona = true
		s.WorkerReviewPolicy.Active = true
		s.WorkerReviewPolicy.MinTokens = 50
		s.WorkerReviewPolicy.IncludePersona = true
		s.AllowAgenticEpic = true
		s.GuidedAutoContinueSeconds = 120
	})
	if err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}

	updated, err := manager.GetSpaceSettings(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceSettings failed after update: %v", err)
	}
	if updated.ReviewPolicy.Active || updated.ReviewPolicy.MinTokens != 500 || !updated.ReviewPolicy.IncludePersona {
		t.Errorf("Unexpected updated ReviewPolicy: %+v", updated.ReviewPolicy)
	}
	if !updated.WorkerReviewPolicy.Active || updated.WorkerReviewPolicy.MinTokens != 50 || !updated.WorkerReviewPolicy.IncludePersona {
		t.Errorf("Expected independent WorkerReviewPolicy update, got %+v", updated.WorkerReviewPolicy)
	}
	if !updated.AllowAgenticEpic || updated.GuidedAutoContinueSeconds != 120 {
		t.Errorf("Expected AllowAgenticEpic=true and GuidedAutoContinueSeconds=120, got %+v", updated)
	}
}

func TestServiceManager_SpaceStateAndErrorPropagation(t *testing.T) {
	baseRoot := t.TempDir()
	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, func(string) workbench.Versioner { return nil }, nil)
	spaceID := "golang"

	if err := manager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "golang"
	}); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	state, err := manager.GetSpaceState(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceState failed: %v", err)
	}
	if state.ThinkState != "golang" {
		t.Errorf("expected ThinkState 'golang', got %q", state.ThinkState)
	}

	spaceJSONPath := filepath.Join(baseRoot, spaceID, "space.json")
	if err := os.WriteFile(spaceJSONPath, []byte("{corrupt json"), 0644); err != nil {
		t.Fatalf("failed writing corrupt space.json: %v", err)
	}
	if err := manager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) {
		s.ThinkState = "concept"
	}); err == nil {
		t.Errorf("expected UpdateSpaceState to fail on corrupt space.json rather than silently overwriting")
	}

	settingsJSONPath := filepath.Join(baseRoot, spaceID, "settings.json")
	if err := os.WriteFile(settingsJSONPath, []byte("{corrupt settings"), 0644); err != nil {
		t.Fatalf("failed writing corrupt settings.json: %v", err)
	}
	if err := manager.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ReviewPolicy.Active = false
	}); err == nil {
		t.Errorf("expected UpdateSpaceSettings to fail on corrupt settings.json rather than silently overwriting")
	}
}

func TestServiceManager_ChatMetaUpdateListSpacesAndConcurrentCreate(t *testing.T) {
	baseRoot := t.TempDir()
	ctx := context.Background()

	manager := thinkspace.NewServiceManager(testLogger(), baseRoot, func(string) workbench.Versioner { return nil }, nil)

	const numConcurrent = 5
	var wg sync.WaitGroup
	errs := make(chan error, numConcurrent)
	for i := 0; i < numConcurrent; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := manager.CreateChat(ctx, "golang", ""); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent CreateChat failed: %v", err)
	}

	chats, err := manager.ListChats(ctx, "golang")
	if err != nil {
		t.Fatalf("ListChats failed: %v", err)
	}
	if len(chats) != numConcurrent {
		t.Fatalf("expected %d chats, got %d", numConcurrent, len(chats))
	}
	seenNames := make(map[string]bool)
	seenIDs := make(map[string]bool)
	for _, c := range chats {
		if seenNames[c.Name] {
			t.Errorf("duplicate auto-generated chat name %q created under concurrency", c.Name)
		}
		if seenIDs[c.ID] {
			t.Errorf("duplicate chat slug ID %q created under concurrency", c.ID)
		}
		seenNames[c.Name] = true
		seenIDs[c.ID] = true
	}

	targetChat := chats[0]
	if err := manager.UpdateChatMeta("golang", targetChat.ID, func(m *thinkspace.ChatMeta) {
		m.Name = "Renamed Chat"
		m.ActiveThinkState = "concept"
	}); err != nil {
		t.Fatalf("UpdateChatMeta failed: %v", err)
	}

	loaded, err := manager.GetChatMeta("golang", targetChat.ID)
	if err != nil {
		t.Fatalf("GetChatMeta failed: %v", err)
	}
	if loaded.Name != "Renamed Chat" || loaded.ActiveThinkState != "concept" {
		t.Errorf("unexpected updated ChatMeta: %+v", loaded)
	}

	if err := os.MkdirAll(filepath.Join(baseRoot, ".graphdb"), 0755); err != nil {
		t.Fatalf("failed creating .graphdb: %v", err)
	}
	spaces, err := manager.ListSpaces(ctx)
	if err != nil {
		t.Fatalf("ListSpaces failed: %v", err)
	}
	if len(spaces) != 1 || spaces[0] != "golang" {
		t.Errorf("expected spaces [golang], got %v", spaces)
	}
}
