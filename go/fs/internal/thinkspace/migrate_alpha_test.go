package thinkspace_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestMigrateAlphaSpaceState_ConvertsLegacySingleAndMultiRepoFields(t *testing.T) {
	st := thinkspace.SpaceState{
		ThinkState:    "typescript",
		Runtime:       thinkstate.RuntimeLocal,
		SafeLocal:     true,
		RepoURL:       "https://github.com/org/monorepo.git",
		DefaultBranch: "develop",
	}

	if !thinkspace.MigrateAlphaSpaceState(&st) {
		t.Fatalf("expected MigrateAlphaSpaceState to report migration occurred")
	}
	if st.Runtime != "" || st.SafeLocal || st.RepoURL != "" || st.DefaultBranch != "" {
		t.Errorf("expected deprecated top-level fields cleared after migration, got %+v", st)
	}

	mainRoot, ok := st.Root("main")
	if !ok {
		t.Fatalf("expected 'main' SourceRoot to exist after migration")
	}
	if mainRoot.Runtime != thinkstate.RuntimeLocal ||
		mainRoot.RepoURL != "https://github.com/org/monorepo.git" ||
		mainRoot.DefaultBranch != "develop" ||
		!slices.Equal(mainRoot.ThinkStates, []string{"typescript"}) {
		t.Errorf("unexpected migrated main SourceRoot: %+v", mainRoot)
	}

	tsSafe, persisted := st.ThinkStateSafeLocal("typescript", false)
	if !persisted || !tsSafe {
		t.Errorf("expected SafeLocal migrated onto ThinkStates['typescript'], got safe=%v persisted=%v", tsSafe, persisted)
	}

	// Idempotent second call returns false
	if thinkspace.MigrateAlphaSpaceState(&st) {
		t.Errorf("expected second MigrateAlphaSpaceState call to be a no-op")
	}

	// Legacy multi-repo SpaceState.Repos promotes mounted repos into peer SourceRoots alongside main
	poly := thinkspace.SpaceState{
		ThinkState: "golang",
		Runtime:    thinkstate.RuntimeContainer,
		Repos: []workbench.RepoMount{
			{Name: "go-server", RepoURL: "https://github.com/org/go-server.git", ThinkState: "golang"},
			{Name: "ng-view", RepoURL: "https://github.com/org/ng-view.git", DefaultBranch: "main", ThinkState: "angular"},
		},
	}
	if !thinkspace.MigrateAlphaSpaceState(&poly) {
		t.Fatalf("expected multi-repo MigrateAlphaSpaceState to migrate")
	}
	if len(poly.Repos) != 0 {
		t.Errorf("expected legacy Repos slice cleared, got %+v", poly.Repos)
	}
	goRoot, hasGo := poly.Root("go-server")
	ngRoot, hasNg := poly.Root("ng-view")
	if !hasGo || !hasNg || goRoot.Runtime != thinkstate.RuntimeContainer || !slices.Equal(ngRoot.ThinkStates, []string{"angular"}) {
		t.Errorf("unexpected migrated peer roots: go=%+v ng=%+v", goRoot, ngRoot)
	}
}

func TestMigrateAlphaWorkbenchDir_MovesFlatRootIntoMainAndPreservesPeerRepos(t *testing.T) {
	t.Run("FlatSingleRootWorkbenchMovesIntoWorkbenchMain", func(t *testing.T) {
		spaceRoot := t.TempDir()
		wbDir := filepath.Join(spaceRoot, "workbench")
		if err := os.MkdirAll(filepath.Join(wbDir, ".git", "objects"), 0755); err != nil {
			t.Fatalf("MkdirAll(.git) failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(wbDir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0644); err != nil {
			t.Fatalf("WriteFile(.git/HEAD) failed: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
			t.Fatalf("MkdirAll(src) failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(wbDir, "src", "main.go"), []byte("package main\n"), 0644); err != nil {
			t.Fatalf("WriteFile(main.go) failed: %v", err)
		}

		moved, err := thinkspace.MigrateAlphaWorkbenchDir(spaceRoot, thinkspace.SpaceState{})
		if err != nil || !moved {
			t.Fatalf("expected flat workbench migration to succeed, moved=%v err=%v", moved, err)
		}

		if _, err := os.Stat(filepath.Join(wbDir, "main", ".git", "HEAD")); err != nil {
			t.Errorf("expected .git/HEAD moved into workbench/main/.git/HEAD: %v", err)
		}
		rawCode, err := os.ReadFile(filepath.Join(wbDir, "main", "src", "main.go"))
		if err != nil || string(rawCode) != "package main\n" {
			t.Errorf("expected src/main.go moved into workbench/main/src/main.go, got %q (err=%v)", string(rawCode), err)
		}

		// Second call is an immediate no-op once workbench/main exists
		movedAgain, err := thinkspace.MigrateAlphaWorkbenchDir(spaceRoot, thinkspace.SpaceState{})
		if err != nil || movedAgain {
			t.Errorf("expected idempotent no-op after workbench/main exists, moved=%v err=%v", movedAgain, err)
		}
	})

	t.Run("ExistingPeerGitReposStaySiblingsWithoutMovingIntoMain", func(t *testing.T) {
		spaceRoot := t.TempDir()
		wbDir := filepath.Join(spaceRoot, "workbench")
		for _, peer := range []string{"go-server", "angular-view"} {
			if err := os.MkdirAll(filepath.Join(wbDir, peer, ".git"), 0755); err != nil {
				t.Fatalf("MkdirAll(%s) failed: %v", peer, err)
			}
		}

		state := thinkspace.SpaceState{
			Roots: []thinkspace.SourceRoot{
				{ID: "main"},
				{ID: "go-server"},
				{ID: "angular-view"},
			},
		}
		moved, err := thinkspace.MigrateAlphaWorkbenchDir(spaceRoot, state)
		if err != nil || moved {
			t.Fatalf("expected peer-only workbench not to move peer repos into main, moved=%v err=%v", moved, err)
		}
		for _, peer := range []string{"go-server", "angular-view"} {
			if _, err := os.Stat(filepath.Join(wbDir, peer, ".git")); err != nil {
				t.Errorf("expected peer repo %s to remain at workbench/%s/.git: %v", peer, peer, err)
			}
		}
	})
}
