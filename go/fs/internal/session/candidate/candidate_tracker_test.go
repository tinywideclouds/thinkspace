package candidate_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type ctMockVersioner struct {
	mu         sync.Mutex
	rejectErr  error
	respectCtx bool
	accepted   []string
	rejected   map[string]string
}

func (m *ctMockVersioner) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (m *ctMockVersioner) Snapshot(ctx context.Context, chatID, msg string) (string, error) {
	return "", nil
}
func (m *ctMockVersioner) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (m *ctMockVersioner) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (m *ctMockVersioner) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "", nil
}
func (m *ctMockVersioner) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accepted = append(m.accepted, candidateID)
	return nil
}
func (m *ctMockVersioner) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	if m.respectCtx {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejectErr != nil {
		return m.rejectErr
	}
	if m.rejected == nil {
		m.rejected = make(map[string]string)
	}
	m.rejected[candidateID] = reason
	return nil
}

func newTestWorkspaceService(t *testing.T, versioner workbench.Versioner, spaceID string) *thinkspace.Service {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return versioner }, graphDB)
	return svcManager.GetService(spaceID)
}

func TestCandidateTracker_ConcurrentRegisterResolveAndIdempotentFinalize(t *testing.T) {
	ctx := context.Background()
	versioner := &ctMockVersioner{}
	svc := newTestWorkspaceService(t, versioner, "golang")
	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-ct",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	tracker := candidate.NewCandidateTracker(svc, chatAddr)

	var wg sync.WaitGroup
	ids := []string{"cand-1", "candidate/cand-2", "cand-synthesis"}
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, candID string) {
			defer wg.Done()
			tracker.RegisterCandidate(flows.Candidate{
				ID:      candID,
				AgentID: fmt.Sprintf("agent-%d", idx+1),
				Passed:  true,
			})
		}(i, id)
	}
	wg.Wait()

	if len(tracker.Candidates()) != 3 {
		t.Fatalf("expected 3 registered candidates, got %d", len(tracker.Candidates()))
	}

	if err := tracker.ResolveCandidate(ctx, "cand-synthesis", true, "Merged winner"); err != nil {
		t.Fatalf("ResolveCandidate accept failed: %v", err)
	}
	if err := tracker.ResolveCandidate(ctx, "cand-2", false, "Explicitly rejected"); err != nil {
		t.Fatalf("ResolveCandidate reject failed: %v", err)
	}

	if err := tracker.Finalize(ctx, "Superseded by synthesis"); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if err := tracker.Finalize(ctx, "Duplicate finalize"); err != nil {
		t.Fatalf("Duplicate Finalize failed: %v", err)
	}

	if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-synthesis" {
		t.Errorf("expected only cand-synthesis to be accepted, got %v", versioner.accepted)
	}
	if len(versioner.rejected) != 2 {
		t.Fatalf("expected 2 rejected candidates, got %+v", versioner.rejected)
	}
	if versioner.rejected["cand-2"] != "Explicitly rejected" {
		t.Errorf("expected cand-2 reason 'Explicitly rejected', got %q", versioner.rejected["cand-2"])
	}
	if versioner.rejected["cand-1"] != "Superseded by synthesis" {
		t.Errorf("expected cand-1 reason 'Superseded by synthesis', got %q", versioner.rejected["cand-1"])
	}
}

func TestCandidateTracker_FinalizeCleansUpOnCanceledContext(t *testing.T) {
	versioner := &ctMockVersioner{respectCtx: true}
	svc := newTestWorkspaceService(t, versioner, "golang")
	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-ct-cancel",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(context.Background(), chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	tracker := candidate.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-canceled-1"})

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := tracker.Finalize(canceledCtx, "Turn cancelled"); err != nil {
		t.Fatalf("expected Finalize to succeed with detached cleanup context, got: %v", err)
	}
	if versioner.rejected["cand-canceled-1"] != "Turn cancelled" {
		t.Errorf("expected cand-canceled-1 to be cleaned up despite cancelled turn ctx, got %+v", versioner.rejected)
	}
}

func TestCandidateTracker_PropagatesFinalizeErrors(t *testing.T) {
	ctx := context.Background()
	versioner := &ctMockVersioner{rejectErr: errors.New("git lock error")}
	svc := newTestWorkspaceService(t, versioner, "golang")
	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-ct-err",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	tracker := candidate.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-fail"})

	if err := tracker.Finalize(ctx, "Cleanup"); err == nil {
		t.Errorf("expected Finalize to return joined error when Reject fails")
	}
}

func TestLeanAgentRecords_StripsHeavyPayloadsAndClonesFiles(t *testing.T) {
	if candidate.LeanAgentRecords(nil) != nil {
		t.Fatalf("expected nil input to return nil")
	}

	origFiles := []workbench.FileChangeRef{
		{Path: "src/server.go", Status: "modified", Additions: 5, Deletions: 1},
	}
	records := []flows.AgentRecord{
		{
			AgentID:           "agent-1",
			CandidateID:       "cand-1",
			Passed:            true,
			Instruction:       "Build server",
			RawPayload:        `{"thought":"huge raw output"}`,
			StateDelta:        "diff --git a/src/server.go b/src/server.go\n+huge diff",
			VerificationTrace: "ok",
			BaseRef:           "main",
			TargetRef:         "candidate/cand-1",
			Files:             origFiles,
		},
	}

	lean := candidate.LeanAgentRecords(records)
	if len(lean) != 1 || lean[0].RawPayload != "" || lean[0].StateDelta != "" {
		t.Fatalf("expected RawPayload and StateDelta stripped, got %+v", lean)
	}
	origFiles[0].Path = "mutated.go"
	if lean[0].Files[0].Path != "src/server.go" {
		t.Errorf("expected Files slice to be defensively cloned")
	}
}
