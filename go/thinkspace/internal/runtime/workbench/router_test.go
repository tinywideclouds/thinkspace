package workbench_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"

	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	rtworkbench "github.com/tinywideclouds.com/thinkspace/internal/runtime/workbench"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestRouter_TransitionsFromLocalToContainerHydratesLocalFilesAndExposesHeads(t *testing.T) {
	ctx := context.Background()
	localDir := t.TempDir()
	remoteClient, volumeRoot := setupBufconnWorkbench(t)

	var containerActive atomic.Bool

	router := rtworkbench.NewRouter(
		domainwb.New(localDir),
		gitwb.NewGoGitEngine(localDir, true),
		gitwb.NewGoGitInspector(localDir),
		func(_ context.Context) (*rtworkbench.Client, error) {
			if containerActive.Load() {
				return remoteClient, nil
			}
			return nil, nil
		},
	)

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

	containerActive.Store(true)
	if got := router.SpaceID(); got != "golang-space" {
		t.Fatalf("expected SpaceID 'golang-space' in container mode, got %q", got)
	}

	hydratedNote, err := router.ReadFile(ctx, "notes.md")
	if err != nil || string(hydratedNote) != "local intake note" {
		t.Fatalf("expected local notes.md hydrated into container volume on promotion, got %q (err=%v)", string(hydratedNote), err)
	}

	if err := router.WriteFile(ctx, "src/go.mod", []byte("module containerized\n\ngo 1.27\n")); err != nil {
		t.Fatalf("remote WriteFile failed: %v", err)
	}
	if _, err := router.Snapshot(ctx, "main", "chore: init container go.mod"); err != nil {
		t.Fatalf("remote Snapshot failed: %v", err)
	}

	var multiInsp domainwb.MultiHeadInspector = router
	if heads, hErr := multiInsp.Heads(ctx); hErr != nil || heads["workbench"] == "" {
		t.Errorf("expected Router.Heads to delegate to remote MultiHeadInspector, got %+v (err=%v)", heads, hErr)
	}

	if _, err := domainwb.New(filepath.Join(volumeRoot, "golang-space")).ReadFile(ctx, "src/go.mod"); err != nil {
		t.Errorf("expected src/go.mod inside container volume: %v", err)
	}
	if _, err := domainwb.New(localDir).ReadFile(ctx, "src/go.mod"); err == nil {
		t.Errorf("expected localDir not to receive containerized writes")
	}
}