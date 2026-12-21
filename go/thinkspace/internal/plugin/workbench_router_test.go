package plugin_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"

	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/plugin"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWorkbenchRouter_TransitionsSeamlesslyFromLocalToContainerAndHydratesLocalFiles(t *testing.T) {
	ctx := context.Background()
	localDir := t.TempDir()
	remoteClient, volumeRoot := setupBufconnWorkbench(t)

	var containerActive atomic.Bool

	router := plugin.NewWorkbenchRouter(
		workbench.New(localDir),
		gitwb.NewGoGitEngine(localDir, true),
		gitwb.NewGoGitInspector(localDir),
		func(_ context.Context) (*plugin.WorkbenchClient, error) {
			if containerActive.Load() {
				return remoteClient, nil
			}
			return nil, nil
		},
	)

	// Phase 1: Space starts in local / Safe Local mode -> SpaceID() is empty and writes hit local host disk
	if got := router.SpaceID(); got != "" {
		t.Fatalf("expected empty SpaceID in local mode, got %q", got)
	}
	if err := router.InitWorkbench(ctx, "main"); err != nil {
		t.Fatalf("local InitWorkbench failed: %v", err)
	}
	if err := router.WriteFile(ctx, "notes.md", []byte("local intake note")); err != nil {
		t.Fatalf("local WriteFile failed: %v", err)
	}
	if _, err := router.Snapshot(ctx, "main", "chore: seed local notes"); err != nil {
		t.Fatalf("local Snapshot failed: %v", err)
	}

	// Phase 2: Root promotes to Container mode -> router switches to remote WorkbenchClient,
	// automatically hydrates notes.md from localDir into the fresh container volume, and routes
	// subsequent writes exclusively to the container volume!
	containerActive.Store(true)
	if got := router.SpaceID(); got != "golang-space" {
		t.Fatalf("expected SpaceID 'golang-space' in container mode, got %q", got)
	}

	hydratedNote, err := router.ReadFile(ctx, "notes.md")
	if err != nil || string(hydratedNote) != "local intake note" {
		t.Fatalf("expected local notes.md automatically hydrated into container volume on promotion, got %q (err=%v)", string(hydratedNote), err)
	}

	if err := router.WriteFile(ctx, "src/go.mod", []byte("module containerized\n\ngo 1.27\n")); err != nil {
		t.Fatalf("remote WriteFile failed: %v", err)
	}
	if _, err := router.Snapshot(ctx, "main", "chore: init container go.mod"); err != nil {
		t.Fatalf("remote Snapshot failed: %v", err)
	}

	data, err := router.ReadFile(ctx, "src/go.mod")
	if err != nil || string(data) != "module containerized\n\ngo 1.27\n" {
		t.Fatalf("expected remote go.mod content, got %q (err=%v)", string(data), err)
	}

	// Verify new container writes materialized on the container volume, NOT in localDir
	if _, err := workbench.New(filepath.Join(volumeRoot, "golang-space")).ReadFile(ctx, "src/go.mod"); err != nil {
		t.Errorf("expected src/go.mod inside container volume: %v", err)
	}
	if _, err := workbench.New(localDir).ReadFile(ctx, "src/go.mod"); err == nil {
		t.Errorf("expected localDir not to receive containerized writes")
	}
}
