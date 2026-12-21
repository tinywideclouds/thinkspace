package thinkspace_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
}

func newInMemoryBadger(t *testing.T) *db.BadgerGraph {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })
	return graphDB
}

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

func (m *mockSandbox) ResolvePath(path string) string { return path }

func (m *mockSandbox) WriteFile(_ context.Context, path string, data []byte) error {
	m.writeCalled = true
	m.files[path] = data
	return nil
}

func (m *mockSandbox) RemoveFile(_ context.Context, path string) error {
	m.removeCalled = true
	delete(m.files, path)
	return nil
}

func (m *mockSandbox) ReadFile(_ context.Context, path string) ([]byte, error) {
	m.readCalled = true
	return m.files[path], nil
}

func (m *mockSandbox) ExecuteCommand(_ context.Context, _ string, _ ...string) (string, error) {
	m.execCalled = true
	return "mock output", nil
}

func (m *mockSandbox) ApplyDraft(_ context.Context, _ string) error {
	m.applyCalled = true
	return nil
}

func (m *mockSandbox) DeliverForReview(_ context.Context) error {
	m.deliverCalled = true
	return nil
}

func (m *mockSandbox) TearDown(_ context.Context) error {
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

func (m *mockChatEngine) Head(_ context.Context) (string, error) {
	if m.headSHA != "" {
		return m.headSHA, nil
	}
	return "mock-wb-head-sha", nil
}

func (m *mockChatEngine) InitWorkbench(_ context.Context, baseBranch string) error {
	m.initCalled = true
	m.lastInitRef = baseBranch
	return nil
}

func (m *mockChatEngine) Snapshot(_ context.Context, _ string, _ string) (string, error) {
	return "mock-sha", nil
}

func (m *mockChatEngine) SpawnCandidateSandbox(_ context.Context, _ string, _ string) (workbench.CandidateSandbox, error) {
	m.spawnCalled = true
	m.lastSandbox = newMockSandbox()
	return m.lastSandbox, nil
}

func (m *mockChatEngine) PreviewCandidate(_ context.Context, _ string, _ string) error {
	m.previewCalled = true
	return nil
}

func (m *mockChatEngine) Accept(_ context.Context, _ string, _ string, _ string) error {
	m.acceptCalled = true
	return nil
}

func (m *mockChatEngine) Reject(_ context.Context, _ string, _ string, _ string) error {
	m.rejectCalled = true
	return nil
}

func (m *mockChatEngine) ReadCandidateDiff(_ context.Context, _, _ string) (string, error) {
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

func (m *mockLedgerArchiver) Init(_ context.Context) error {
	m.initCalled = true
	return nil
}

func (m *mockLedgerArchiver) Commit(_ context.Context, message string, workbenchHeadSHA string) (string, error) {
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
	logger := testLogger()
	mockEngine := &mockChatEngine{}
	workspaceRoot := t.TempDir()

	ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, nil, ledger)

	svc := thinkspace.NewService(logger, mockEngine, workspaceRoot, dispatcher)
	return svc, mockEngine, workspaceRoot
}

func setupServiceTestWithGraph(t *testing.T) (*thinkspace.Service, *mockChatEngine, *db.BadgerGraph, string) {
	t.Helper()
	logger := testLogger()
	mockEngine := &mockChatEngine{}
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(10, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)

	svc := thinkspace.NewService(logger, mockEngine, workspaceRoot, dispatcher)
	return svc, mockEngine, graphDB, workspaceRoot
}
