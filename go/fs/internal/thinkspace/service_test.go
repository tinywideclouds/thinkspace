package thinkspace_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mockSandbox struct {
	writeCalled    bool
	removeCalled   bool
	readCalled     bool
	execCalled     bool
	applyCalled    bool
	deliverCalled  bool
	tearDownCalled bool
	files          map[string][]byte
}

func newMockSandbox() *mockSandbox {
	return &mockSandbox{
		files: make(map[string][]byte),
	}
}

func (m *mockSandbox) ResolvePath(path string) string {
	return path
}

func (m *mockSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	m.writeCalled = true
	m.files[path] = data
	return nil
}

func (m *mockSandbox) RemoveFile(ctx context.Context, path string) error {
	m.removeCalled = true
	delete(m.files, path)
	return nil
}

func (m *mockSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	m.readCalled = true
	return m.files[path], nil
}

func (m *mockSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	m.execCalled = true
	return "mock output", nil
}

func (m *mockSandbox) ApplyDraft(ctx context.Context, message string) error {
	m.applyCalled = true
	return nil
}

func (m *mockSandbox) DeliverForReview(ctx context.Context) error {
	m.deliverCalled = true
	return nil
}

func (m *mockSandbox) TearDown(ctx context.Context) error {
	m.tearDownCalled = true
	return nil
}

type mockChatEngine struct {
	initCalled    bool
	lastInitRef   string
	spawnCalled   bool
	previewCalled bool
	acceptCalled  bool
	rejectCalled  bool
	headSHA       string
	diffOutput    string
	lastSandbox   *mockSandbox
}

func (m *mockChatEngine) Head(ctx context.Context) (string, error) {
	if m.headSHA != "" {
		return m.headSHA, nil
	}
	return "mock-wb-head-sha", nil
}

func (m *mockChatEngine) InitWorkbench(ctx context.Context, baseBranch string) error {
	m.initCalled = true
	m.lastInitRef = baseBranch
	return nil
}

func (m *mockChatEngine) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	return "mock-sha", nil
}

func (m *mockChatEngine) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	m.spawnCalled = true
	m.lastSandbox = newMockSandbox()
	return m.lastSandbox, nil
}

func (m *mockChatEngine) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	m.previewCalled = true
	return nil
}

func (m *mockChatEngine) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	m.acceptCalled = true
	return nil
}

func (m *mockChatEngine) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	m.rejectCalled = true
	return nil
}

func (m *mockChatEngine) ReadCandidateDiff(ctx context.Context, baseBranch, candidateID string) (string, error) {
	if m.diffOutput != "" {
		return m.diffOutput, nil
	}
	return "+ mock diff", nil
}

type mockLedgerArchiver struct {
	initCalled     bool
	lastMessage    string
	lastWorkbench  string
	returnedCommit string
}

func (m *mockLedgerArchiver) Init(ctx context.Context) error {
	m.initCalled = true
	return nil
}

func (m *mockLedgerArchiver) Commit(ctx context.Context, message string, workbenchHeadSHA string) (string, error) {
	m.lastMessage = message
	m.lastWorkbench = workbenchHeadSHA
	if m.returnedCommit != "" {
		return m.returnedCommit, nil
	}
	return "mock-ledger-sha", nil
}

type flakyGraphRepo struct {
	thinkgraph.GraphRepository
	failWrites bool
}

func (r *flakyGraphRepo) AppendNode(ctx context.Context, c *thinkgraph.ChatAddress, node thinkgraph.Node) error {
	if r.failWrites {
		return errors.New("simulated badger append failure")
	}
	return r.GraphRepository.AppendNode(ctx, c, node)
}

func (r *flakyGraphRepo) SaveDigest(ctx context.Context, c *thinkgraph.ChatAddress, digest thinkgraph.DigestMeta) error {
	if r.failWrites {
		return errors.New("simulated badger digest failure")
	}
	return r.GraphRepository.SaveDigest(ctx, c, digest)
}

func (r *flakyGraphRepo) SaveSpaceContext(ctx context.Context, c *thinkgraph.ChatAddress, sc thinkgraph.SpaceContext) error {
	if r.failWrites {
		return errors.New("simulated badger space context failure")
	}
	return r.GraphRepository.SaveSpaceContext(ctx, c, sc)
}

func (r *flakyGraphRepo) SaveMutation(ctx context.Context, c *thinkgraph.ChatAddress, mut thinkgraph.Mutator) error {
	if r.failWrites {
		return errors.New("simulated badger mutation failure")
	}
	return r.GraphRepository.SaveMutation(ctx, c, mut)
}

func setupServiceTest(t *testing.T) (*thinkspace.Service, *mockChatEngine, string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	mockEngine := &mockChatEngine{}
	workspaceRoot := t.TempDir()

	ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, nil, ledger)

	svc := thinkspace.NewService(logger, mockEngine, workspaceRoot, dispatcher)
	return svc, mockEngine, workspaceRoot
}

func setupServiceTestWithGraph(t *testing.T) (*thinkspace.Service, *mockChatEngine, *db.BadgerGraph, string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	mockEngine := &mockChatEngine{}
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)

	svc := thinkspace.NewService(logger, mockEngine, workspaceRoot, dispatcher)
	return svc, mockEngine, graphDB, workspaceRoot
}

func TestService_StartChatAndArchiveLedger(t *testing.T) {
	svc, mockEngine, _ := setupServiceTest(t)
	archiver := &mockLedgerArchiver{}
	svc.SetLedgerArchiver(archiver)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	err := svc.InitializeChat(ctx, chat)
	if err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if !mockEngine.initCalled || mockEngine.lastInitRef != "main" {
		t.Errorf("Expected workbench.Versioner.InitWorkbench('main') to be called, got called=%v ref=%q", mockEngine.initCalled, mockEngine.lastInitRef)
	}
	if !archiver.initCalled {
		t.Errorf("Expected LedgerArchiver.Init to be called")
	}

	sha, err := svc.ArchiveLedger(ctx, chat, "digest(auth): Added login")
	if err != nil {
		t.Fatalf("ArchiveLedger failed: %v", err)
	}
	if sha != "mock-ledger-sha" {
		t.Errorf("expected 'mock-ledger-sha', got %q", sha)
	}
	if archiver.lastMessage != "digest(auth): Added login" {
		t.Errorf("unexpected commit message: %q", archiver.lastMessage)
	}
	if archiver.lastWorkbench != "mock-wb-head-sha" {
		t.Errorf("expected workbench HEAD SHA 'mock-wb-head-sha', got %q", archiver.lastWorkbench)
	}
}

func TestService_ExplorerAndBranchSwitching(t *testing.T) {
	svc, mockEngine, _ := setupServiceTest(t)
	ctx := context.Background()

	if err := svc.SwitchWorkbenchBranch(ctx, "feature/new-api"); err != nil {
		t.Fatalf("SwitchWorkbenchBranch failed: %v", err)
	}
	if svc.DefaultBranch() != "feature/new-api" || mockEngine.lastInitRef != "feature/new-api" {
		t.Errorf("expected DefaultBranch='feature/new-api', got %q (initRef=%q)", svc.DefaultBranch(), mockEngine.lastInitRef)
	}

	mockEngine.initCalled = false
	if err := svc.ExitWorkbenchPreview(ctx); err != nil {
		t.Fatalf("ExitWorkbenchPreview failed: %v", err)
	}
	if !mockEngine.initCalled || mockEngine.lastInitRef != "feature/new-api" {
		t.Errorf("expected ExitWorkbenchPreview to restore 'feature/new-api', got called=%v ref=%q", mockEngine.initCalled, mockEngine.lastInitRef)
	}

	explorer := svc.Explorer("test-space")
	st, err := explorer.Status(ctx, svc.DefaultBranch())
	if err != nil {
		t.Fatalf("Explorer.Status failed: %v", err)
	}
	if st.BaseBranch != "feature/new-api" || st.Heads["workbench"] != "mock-wb-head-sha" {
		t.Errorf("unexpected Explorer.Status: %+v", st)
	}
}

func TestService_SelfHealsPartialDualWriteFailuresOnSync(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	ctx := context.Background()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	baseGraphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = baseGraphDB.Close() })

	flakyRepo := &flakyGraphRepo{GraphRepository: baseGraphDB}
	graphStore := thinkgraph.NewGraphStore(flakyRepo, nil)
	ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &mockChatEngine{}, workspaceRoot, dispatcher)

	chat := &thinkgraph.ChatAddress{
		ChatID:    "self-heal-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	flakyRepo.failWrites = true
	if err := svc.AppendUserPrompt(ctx, chat, "Prompt written only to disk"); err == nil {
		t.Fatalf("expected AppendUserPrompt to surface GraphStore write failure")
	}
	if err := svc.AppendDigest(ctx, chat, "Arch Title", "Digest written only to disk", []string{"arch"}, true, nil); err == nil {
		t.Fatalf("expected AppendDigest to surface GraphStore write failure")
	}

	flakyRepo.failWrites = false
	if err := svc.SyncGraphContext(ctx, chat); err != nil {
		t.Fatalf("SyncGraphContext failed during self-heal: %v", err)
	}

	timeline, err := baseGraphDB.GetSubGraphTimeline(ctx, chat, chat.GraphID)
	if err != nil || len(timeline) != 1 || timeline[0].Content != "Prompt written only to disk" {
		t.Fatalf("expected SyncGraphContext to recover missing event, got %+v (err=%v)", timeline, err)
	}
	digests, err := baseGraphDB.GetDigests(ctx, chat)
	if err != nil || len(digests) != 1 || digests[0].Title != "Arch Title" || digests[0].Summary != "Digest written only to disk" {
		t.Fatalf("expected SyncGraphContext to recover missing digest with Title, got %+v (err=%v)", digests, err)
	}
	if dispatcher.NeedsRebuild(chat) || dispatcher.NeedsSubGraphSync(chat) {
		t.Errorf("expected dirty flags to be cleared after successful SyncGraphContext")
	}
}

func TestService_ResolveCandidate_PersistsPointerManifestWithoutRawDiff(t *testing.T) {
	svc, mockEngine, graphDB, _ := setupServiceTestWithGraph(t)
	ctx := context.Background()

	mockEngine.diffOutput = strings.Join([]string{
		"diff --git a/src/auth.go b/src/auth.go",
		"new file mode 100644",
		"--- /dev/null",
		"+++ b/src/auth.go",
		"@@ -0,0 +1,2 @@",
		"+package auth",
		"+func SecretImplLine() {}",
	}, "\n")

	chat := &thinkgraph.ChatAddress{
		ChatID:    "test-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.ResolveCandidate(ctx, chat, "candidate/cand-123", true, "Looks good"); err != nil {
		t.Fatalf("ResolveCandidate(accept) failed: %v", err)
	}
	if !mockEngine.acceptCalled {
		t.Errorf("Expected workbench.Versioner.Accept to be called")
	}

	if err := svc.ResolveCandidate(ctx, chat, "cand-456", false, "Needs work"); err != nil {
		t.Fatalf("ResolveCandidate(reject) failed: %v", err)
	}
	if !mockEngine.rejectCalled {
		t.Errorf("Expected workbench.Versioner.Reject to be called")
	}

	nodes, err := graphDB.GetSubGraphTimeline(ctx, chat, chat.GraphID)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected 2 resolution nodes on timeline, got %d (err=%v)", len(nodes), err)
	}

	if strings.Contains(string(nodes[0].Data), "SecretImplLine") {
		t.Errorf("expected raw diff body to be excluded from persisted ledger Data, got %s", string(nodes[0].Data))
	}

	var acceptedRes thinkspace.CandidateResolution
	if err := json.Unmarshal(nodes[0].Data, &acceptedRes); err != nil {
		t.Fatalf("unmarshal accepted resolution failed: %v", err)
	}
	if acceptedRes.CandidateID != "cand-123" ||
		!acceptedRes.Accepted ||
		acceptedRes.ResolutionStatus != thinkspace.ResolutionAccepted ||
		acceptedRes.BaseRef != "main" ||
		acceptedRes.TargetRef != "proposal-cand-123" {
		t.Errorf("unexpected accepted resolution payload: %+v", acceptedRes)
	}
	if len(acceptedRes.Files) != 1 || acceptedRes.Files[0].Path != "src/auth.go" || acceptedRes.Files[0].Status != "added" || acceptedRes.Files[0].Additions != 2 {
		t.Errorf("expected summarized file pointer manifest on resolution, got %+v", acceptedRes.Files)
	}

	var rejectedRes thinkspace.CandidateResolution
	if err := json.Unmarshal(nodes[1].Data, &rejectedRes); err != nil {
		t.Fatalf("unmarshal rejected resolution failed: %v", err)
	}
	if rejectedRes.CandidateID != "cand-456" ||
		rejectedRes.Accepted ||
		rejectedRes.ResolutionStatus != thinkspace.ResolutionRejected ||
		rejectedRes.TargetRef != "proposal-cand-456" ||
		rejectedRes.Reason != "Needs work" {
		t.Errorf("unexpected rejected resolution payload: %+v", rejectedRes)
	}
}

func TestService_LedgerTags(t *testing.T) {
	svc, _, workspaceRoot := setupServiceTest(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "tag-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	tags := []string{"ui", "frontend"}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Test tags")
	ev.Tags = tags
	if err := svc.Dispatcher().AppendEvent(ctx, chat, ev); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	logsDir := filepath.Join(workspaceRoot, chat.ProjectID, "chats", chat.ChatID, "ledger", "logs", chat.Name)
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		t.Fatalf("failed to read logs dir: %v", err)
	}

	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	sort.Strings(shards)

	var recoveredEvents []thinkgraph.Event
	for _, shard := range shards {
		file, openErr := os.Open(filepath.Join(logsDir, shard))
		if openErr != nil {
			t.Fatalf("failed opening shard %s: %v", shard, openErr)
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			if len(scanner.Bytes()) > 0 {
				var event thinkgraph.Event
				if unmarshalErr := json.Unmarshal(scanner.Bytes(), &event); unmarshalErr != nil {
					file.Close()
					t.Fatalf("failed unmarshaling event: %v", unmarshalErr)
				}
				recoveredEvents = append(recoveredEvents, event)
			}
		}
		if scanErr := scanner.Err(); scanErr != nil {
			file.Close()
			t.Fatalf("scanner error: %v", scanErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			t.Fatalf("failed closing shard file: %v", closeErr)
		}
	}

	if len(recoveredEvents) != 1 {
		t.Fatalf("expected exactly 1 event in ledger, got %d", len(recoveredEvents))
	}

	if len(recoveredEvents[0].Tags) != 2 || recoveredEvents[0].Tags[0] != "ui" {
		t.Errorf("expected tags [ui, frontend] to be recovered from ledger, got %v", recoveredEvents[0].Tags)
	}
}

func TestService_AppendDigest(t *testing.T) {
	svc, _, graphDB, _ := setupServiceTestWithGraph(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "digest-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chat); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	id := uuid.NewV7()
	summarized := []uuid.UUID{id}
	if err := svc.AppendDigest(ctx, chat, "HTTP Architecture", "HTTP server architecture", []string{"golang", "http"}, true, summarized); err != nil {
		t.Fatalf("AppendDigest failed: %v", err)
	}

	digests, err := graphDB.GetDigests(ctx, chat)
	if err != nil {
		t.Fatalf("GetDigests failed: %v", err)
	}
	if len(digests) != 1 {
		t.Fatalf("expected 1 digest, got %d", len(digests))
	}
	if digests[0].Title != "HTTP Architecture" || digests[0].Summary != "HTTP server architecture" || !digests[0].IsSticky {
		t.Errorf("unexpected digest metadata: %+v", digests[0])
	}
}

func TestService_SyncGraphContext_FastForwardAndBranchedAncestry(t *testing.T) {
	svc, _, graphDB, _ := setupServiceTestWithGraph(t)
	ctx := context.Background()

	mainAddr := &thinkgraph.ChatAddress{
		ChatID:    "sync-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, mainAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.AppendUserPrompt(ctx, mainAddr, "Initial prompt on main"); err != nil {
		t.Fatalf("AppendUserPrompt failed: %v", err)
	}

	branchAddr := &thinkgraph.ChatAddress{
		ChatID:    "sync-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    "feature-branch",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	id := uuid.NewV7()
	if err := svc.AppendBranchAnchor(ctx, branchAddr, thinkgraph.MainSubGraphName, id); err != nil {
		t.Fatalf("AppendBranchAnchor failed: %v", err)
	}
	if err := svc.AppendUserPrompt(ctx, branchAddr, "Prompt on feature-branch"); err != nil {
		t.Fatalf("AppendUserPrompt(branch) failed: %v", err)
	}

	if err := graphDB.ClearChatGraph(ctx, branchAddr); err != nil {
		t.Fatalf("ClearChatGraph failed: %v", err)
	}

	if err := svc.SyncGraphContext(ctx, branchAddr); err != nil {
		t.Fatalf("SyncGraphContext failed: %v", err)
	}

	mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline(main) failed: %v", err)
	}
	if len(mainTimeline) != 1 {
		t.Errorf("expected 1 event restored on main via ancestry walk, got %d", len(mainTimeline))
	}

	branchTimeline, err := graphDB.GetSubGraphTimeline(ctx, branchAddr, branchAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline(branch) failed: %v", err)
	}
	if len(branchTimeline) != 2 {
		t.Errorf("expected 2 events restored on feature-branch, got %d", len(branchTimeline))
	}
}

func TestService_ContextPreviewSaveGetAndPrune(t *testing.T) {
	svc, _, _ := setupServiceTest(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "preview-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	var ids []string
	for i := 0; i < 17; i++ {
		id, err := svc.SaveContextPreview(ctx, chat, fmt.Sprintf("preview-%d", i))
		if err != nil {
			t.Fatalf("SaveContextPreview %d failed: %v", i, err)
		}
		ids = append(ids, id)
	}

	latestContent, err := svc.GetContextPreview(ctx, chat, ids[len(ids)-1])
	if err != nil {
		t.Fatalf("GetContextPreview failed: %v", err)
	}
	if string(latestContent) != "preview-16" {
		t.Errorf("expected 'preview-16', got %q", string(latestContent))
	}

	if _, err := svc.GetContextPreview(ctx, chat, ids[0]); err == nil {
		t.Errorf("expected oldest preview %s to be pruned", ids[0])
	}

	if _, err := svc.GetContextPreview(ctx, chat, "../meta.json"); err == nil {
		t.Errorf("expected path traversal preview ID to be rejected")
	}
}

func TestService_NilDependencyGuards(t *testing.T) {
	svc := thinkspace.NewService(nil, nil, t.TempDir(), nil)
	ctx := context.Background()
	chat := &thinkgraph.ChatAddress{ChatID: "c", ProjectID: "p"}

	if err := svc.InitializeChat(ctx, chat); err == nil {
		t.Errorf("expected error when engine is nil")
	}
	if err := svc.AppendUserPrompt(ctx, chat, "hi"); err == nil {
		t.Errorf("expected error when dispatcher is nil")
	}
	if err := svc.AppendDigest(ctx, chat, "title", "sum", nil, false, nil); err == nil {
		t.Errorf("expected error when dispatcher is nil")
	}
}

func TestService_WorkbenchReader(t *testing.T) {
	svc, _, workspaceRoot := setupServiceTest(t)
	ctx := context.Background()

	chat := &thinkgraph.ChatAddress{
		ChatID:    "reader-chat",
		ProjectID: "test-space",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	sharedFile := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", "src", "main.go")
	if err := os.MkdirAll(filepath.Dir(sharedFile), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(sharedFile, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	jailedFile := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", "chats", chat.ChatID, "docs", "spec.md")
	if err := os.MkdirAll(filepath.Dir(jailedFile), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(jailedFile, []byte("# Spec\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	gitHead := filepath.Join(workspaceRoot, chat.ProjectID, "workbench", ".git", "HEAD")
	if err := os.MkdirAll(filepath.Dir(gitHead), 0755); err != nil {
		t.Fatalf("MkdirAll(.git) failed: %v", err)
	}
	if err := os.WriteFile(gitHead, []byte("ref: refs/heads/main\n"), 0644); err != nil {
		t.Fatalf("WriteFile(.git/HEAD) failed: %v", err)
	}

	reader := svc.WorkbenchReader(chat)

	mainBytes, err := reader.ReadFile(ctx, "src/main.go")
	if err != nil || string(mainBytes) != "package main\n" {
		t.Fatalf("expected shared workbench file content, got %q (err=%v)", string(mainBytes), err)
	}

	specBytes, err := reader.ReadFile(ctx, "docs/spec.md")
	if err != nil || string(specBytes) != "# Spec\n" {
		t.Fatalf("expected jailed chat workbench file content, got %q (err=%v)", string(specBytes), err)
	}

	explicitJailedBytes, err := reader.ReadFile(ctx, fmt.Sprintf("chats/%s/docs/spec.md", chat.ChatID))
	if err != nil || string(explicitJailedBytes) != "# Spec\n" {
		t.Fatalf("expected explicit chats/<chatID>/ jailed file content, got %q (err=%v)", string(explicitJailedBytes), err)
	}

	if _, err := reader.ReadFile(ctx, "../meta.json"); err == nil {
		t.Errorf("expected path traversal to be rejected")
	}

	if _, err := reader.ReadFile(ctx, ".git/HEAD"); err == nil {
		t.Errorf("expected .git metadata access to be rejected")
	}
}
