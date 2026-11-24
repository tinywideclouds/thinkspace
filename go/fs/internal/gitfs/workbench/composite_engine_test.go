package workbench_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	wb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func seedExternalGitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()

	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("PlainInit failed: %v", err)
	}
	headRef := plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))
	if err := repo.Storer.SetReference(headRef); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}

	wt, err := repo.Worktree()
	if err != nil {
		t.Fatalf("Worktree failed: %v", err)
	}

	for relPath, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		t.Fatalf("AddWithOptions failed: %v", err)
	}
	if _, err := wt.Commit("feat: initial external repo commit", &git.CommitOptions{
		Author: &object.Signature{
			Name:  "Upstream Author",
			Email: "author@myorg.com",
			When:  time.Now().UTC(),
		},
	}); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	return dir
}

func TestCompositeVersioner_MultiRepoLifecycleAndSelectiveBranching(t *testing.T) {
	ctx := context.Background()

	goOrigin := seedExternalGitRepo(t, map[string]string{
		"src/go.mod":  "module myorg.com/go-server\n\ngo 1.27\n",
		"src/main.go": "package main\n\nfunc main() {}\n",
	})
	ngOrigin := seedExternalGitRepo(t, map[string]string{
		"package.json": `{"name": "angular-view"}`,
	})

	workbenchRoot := filepath.Join(t.TempDir(), "workbench")
	if err := os.MkdirAll(workbenchRoot, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	goDest := filepath.Join(workbenchRoot, "go-server")
	if err := gitfs.CloneRepository(ctx, goOrigin, "main", goDest); err != nil {
		t.Fatalf("CloneRepository(go-server) failed: %v", err)
	}
	ngDest := filepath.Join(workbenchRoot, "angular-view")
	if err := gitfs.CloneRepository(ctx, ngOrigin, "main", ngDest); err != nil {
		t.Fatalf("CloneRepository(angular-view) failed: %v", err)
	}

	composite := workbench.NewCompositeVersioner(workbenchRoot, func(repoRoot string) wb.Versioner {
		return workbench.NewGoGitEngine(repoRoot, true)
	})

	if err := composite.MountRepo(ctx, wb.RepoMount{Name: "go-server", RepoURL: goOrigin, ThinkState: "golang"}); err != nil {
		t.Fatalf("MountRepo(go-server) failed: %v", err)
	}
	if err := composite.MountRepo(ctx, wb.RepoMount{Name: "angular-view", RepoURL: ngOrigin, ThinkState: "angular"}); err != nil {
		t.Fatalf("MountRepo(angular-view) failed: %v", err)
	}

	baseBranch := "main"
	if err := composite.InitWorkbench(ctx, baseBranch); err != nil {
		t.Fatalf("InitWorkbench failed: %v", err)
	}

	heads, err := composite.Heads(ctx)
	if err != nil || len(heads) != 2 || heads["go-server"] == "" || heads["angular-view"] == "" {
		t.Fatalf("expected HEAD SHAs for both mounted repos, got %+v (err=%v)", heads, err)
	}

	// Candidate 1 modifies ONLY go-server; angular-view must remain untouched without candidate branches
	candID := "cand-backend-only"
	sb, err := composite.SpawnCandidateSandbox(ctx, baseBranch, candID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}

	// Reading from untouched angular-view before any write succeeds transparently
	pkgData, err := sb.ReadFile(ctx, "angular-view/package.json")
	if err != nil || !strings.Contains(string(pkgData), "angular-view") {
		t.Fatalf("expected ReadFile on untouched mounted repo to succeed, got %q (err=%v)", string(pkgData), err)
	}

	// Escaping or unmounted paths must be rejected
	if err := sb.WriteFile(ctx, "unmounted-repo/foo.go", []byte("pkg")); err == nil {
		t.Errorf("expected WriteFile to unmounted repo prefix to fail")
	}
	if got := sb.ResolvePath("go-server/../../outside.go"); got != "" {
		t.Errorf("expected ResolvePath traversal to return empty string, got %q", got)
	}

	// Modify go-server/src/main.go inside sandbox
	if err := sb.WriteFile(ctx, "go-server/src/main.go", []byte("package main\n\nfunc main() { println(\"v2\") }\n")); err != nil {
		t.Fatalf("WriteFile(go-server/src/main.go) failed: %v", err)
	}
	if err := sb.ApplyDraft(ctx, "feat(go-server): print v2"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sb.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	diff, err := composite.ReadCandidateDiff(ctx, baseBranch, candID)
	if err != nil {
		t.Fatalf("ReadCandidateDiff failed: %v", err)
	}
	if !strings.Contains(diff, "=== Repository: go-server ===") || !strings.Contains(diff, `println("v2")`) {
		t.Errorf("expected go-server diff header and change, got:\n%s", diff)
	}
	if strings.Contains(diff, "angular-view") {
		t.Errorf("expected untouched angular-view repo to be omitted from candidate diff, got:\n%s", diff)
	}

	if err := composite.Accept(ctx, baseBranch, candID, "ship backend update"); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}

	updatedMain, err := os.ReadFile(filepath.Join(goDest, "src", "main.go"))
	if err != nil || !strings.Contains(string(updatedMain), `println("v2")`) {
		t.Errorf("expected go-server/src/main.go on disk to be updated after Accept, got %q (err=%v)", string(updatedMain), err)
	}
}
