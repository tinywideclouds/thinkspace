package bundle_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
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
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})
	return graphDB
}

type noopVersioner struct{}

func (noopVersioner) InitWorkbench(context.Context, string) error { return nil }
func (noopVersioner) Snapshot(context.Context, string, string) (string, error) {
	return "mock-sha", nil
}
func (noopVersioner) SpawnCandidateSandbox(context.Context, string, string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (noopVersioner) PreviewCandidate(context.Context, string, string) error { return nil }
func (noopVersioner) Accept(context.Context, string, string, string) error   { return nil }
func (noopVersioner) Reject(context.Context, string, string, string) error   { return nil }
func (noopVersioner) ReadCandidateDiff(context.Context, string, string) (string, error) {
	return "+ mock diff", nil
}
