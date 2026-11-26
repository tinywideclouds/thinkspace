package workbench_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
)

func testSignature() *object.Signature {
	return &object.Signature{
		Name:  "Test Author",
		Email: "test@local.thinkspace",
		When:  time.Now().UTC(),
	}
}

func seedRepoOnMain(t *testing.T, dir string, files map[string]string) *git.Repository {
	t.Helper()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("PlainInit(%s) failed: %v", dir, err)
	}
	mainRef := plumbing.NewBranchReferenceName("main")
	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, mainRef)); err != nil {
		t.Fatalf("SetReference(HEAD) failed: %v", err)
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
	if _, err := wt.Commit("chore: initial main commit", &git.CommitOptions{
		Author:            testSignature(),
		AllowEmptyCommits: true,
	}); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	return repo
}

func seedBranchCommit(t *testing.T, dir string, repo *git.Repository, branchName string, files map[string]string, msg string) plumbing.Hash {
	t.Helper()
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatalf("Worktree failed: %v", err)
	}
	mainRef, err := repo.Reference(plumbing.NewBranchReferenceName("main"), true)
	if err != nil {
		t.Fatalf("Reference(main) failed: %v", err)
	}

	branchRef := plumbing.NewBranchReferenceName(branchName)
	if err := wt.Checkout(&git.CheckoutOptions{
		Hash:   mainRef.Hash(),
		Branch: branchRef,
		Create: true,
		Force:  true,
	}); err != nil {
		t.Fatalf("Checkout(%s) failed: %v", branchName, err)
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
	hash, err := wt.Commit(msg, &git.CommitOptions{Author: testSignature()})
	if err != nil {
		t.Fatalf("Commit(%s) failed: %v", branchName, err)
	}

	if err := wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName("main"),
		Force:  true,
	}); err != nil {
		t.Fatalf("Checkout(main) failed: %v", err)
	}
	return hash
}

func seedAnnotatedProposalTag(t *testing.T, repo *git.Repository, candidateID string, targetHash plumbing.Hash, message string, deleteBranch bool) {
	t.Helper()
	tagName := "proposal-" + candidateID
	tagObj := &object.Tag{
		Name:       tagName,
		Message:    message,
		TargetType: plumbing.CommitObject,
		Target:     targetHash,
		Tagger:     *testSignature(),
	}
	obj := repo.Storer.NewEncodedObject()
	if err := tagObj.Encode(obj); err != nil {
		t.Fatalf("Tag.Encode failed: %v", err)
	}
	tagHash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		t.Fatalf("SetEncodedObject failed: %v", err)
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName("refs/tags/"+tagName), tagHash)); err != nil {
		t.Fatalf("SetReference(tag) failed: %v", err)
	}
	if deleteBranch {
		_ = repo.Storer.RemoveReference(plumbing.NewBranchReferenceName("candidate/" + candidateID))
	}
}

func TestGoGitInspector_SingleRepoAndFirstParentResolution(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	inspector := gitwb.NewGoGitInspector(dir)

	emptyStatus, err := inspector.InspectWorkbench(ctx, "main")
	if err != nil {
		t.Fatalf("InspectWorkbench on empty dir failed: %v", err)
	}
	if emptyStatus.BaseBranch != "main" || emptyStatus.CurrentRef != "main" || emptyStatus.IsPreview {
		t.Errorf("unexpected empty status: %+v", emptyStatus)
	}

	repo := seedRepoOnMain(t, dir, map[string]string{
		"README.md":  "# Project v1\n",
		"src/app.go": "package main\nfunc Old() {}\n",
	})
	seedBranchCommit(t, dir, repo, "candidate/cand-live", map[string]string{
		"src/live.go": "package main\nfunc Live() {}\n",
	}, "feat: live candidate")

	acceptedHash := seedBranchCommit(t, dir, repo, "candidate/cand-accepted", map[string]string{
		"src/app.go": "package main\nfunc NewMerged() {}\n",
	}, "feat: accepted candidate")
	// Fast-forward main to acceptedHash so main now holds NewMerged(), while proposal-cand-accepted~1 holds Old()
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), acceptedHash)); err != nil {
		t.Fatalf("SetReference(main ff) failed: %v", err)
	}
	seedAnnotatedProposalTag(t, repo, "cand-accepted", acceptedHash, "ACCEPTED: Shipped", true)

	rejectedHash := seedBranchCommit(t, dir, repo, "candidate/cand-rejected", map[string]string{
		"src/rejected.go": "package main\nfunc Rejected() {}\n",
	}, "feat: rejected candidate")
	seedAnnotatedProposalTag(t, repo, "cand-rejected", rejectedHash, "REJECTED: Superseded", true)

	// Verify proposal-cand-accepted returns post-change file AND proposal-cand-accepted~1 returns pre-merge Old()!
	mergedApp, err := inspector.ReadFileAtRef(ctx, "main", "proposal-cand-accepted", "src/app.go")
	if err != nil || string(mergedApp) != "package main\nfunc NewMerged() {}\n" {
		t.Fatalf("expected post-merge NewMerged(), got %q (err=%v)", string(mergedApp), err)
	}

	parentApp, err := inspector.ReadFileAtRef(ctx, "main", "proposal-cand-accepted~1", "src/app.go")
	if err != nil || string(parentApp) != "package main\nfunc Old() {}\n" {
		t.Fatalf("expected pre-merge parent Old() from proposal-cand-accepted~1, got %q (err=%v)", string(parentApp), err)
	}

	parentViaCandidatePrefix, err := inspector.ReadFileAtRef(ctx, "main", "candidate/cand-accepted~1", "src/app.go")
	if err != nil || string(parentViaCandidatePrefix) != "package main\nfunc Old() {}\n" {
		t.Fatalf("expected pre-merge parent Old() from candidate/cand-accepted~1, got %q (err=%v)", string(parentViaCandidatePrefix), err)
	}

	status, err := inspector.InspectWorkbench(ctx, "main")
	if err != nil {
		t.Fatalf("InspectWorkbench failed: %v", err)
	}
	if len(status.ActiveCandidates) != 1 || status.ActiveCandidates[0] != "cand-live" {
		t.Errorf("expected active candidates [cand-live], got %+v", status.ActiveCandidates)
	}
	if len(status.Proposals) != 3 {
		t.Fatalf("expected 3 proposal records, got %+v", status.Proposals)
	}

	rejectedFile, err := inspector.ReadFileAtRef(ctx, "main", "candidate/cand-rejected", "src/rejected.go")
	if err != nil || string(rejectedFile) != "package main\nfunc Rejected() {}\n" {
		t.Errorf("ReadFileAtRef(pruned cand-rejected) mismatch: got %q (err=%v)", string(rejectedFile), err)
	}

	wt, _ := repo.Worktree()
	if err := wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName("candidate/cand-live"),
		Force:  true,
	}); err != nil {
		t.Fatalf("Checkout(candidate/cand-live) failed: %v", err)
	}

	previewStatus, err := inspector.InspectWorkbench(ctx, "main")
	if err != nil || !previewStatus.IsPreview || previewStatus.PreviewCandidateID != "cand-live" {
		t.Errorf("expected IsPreview=true for cand-live, got %+v (err=%v)", previewStatus, err)
	}

	if _, err := inspector.ReadFileAtRef(ctx, "main", "main", "../outside.txt"); err == nil {
		t.Errorf("expected path traversal to fail")
	}
	if _, err := inspector.ReadFileAtRef(ctx, "main", "main", ".git/HEAD"); err == nil {
		t.Errorf("expected .git access to fail")
	}
}

func TestGoGitInspector_MultiRepo(t *testing.T) {
	ctx := context.Background()
	workbenchRoot := t.TempDir()

	goDir := filepath.Join(workbenchRoot, "go-server")
	ngDir := filepath.Join(workbenchRoot, "angular-view")

	goRepo := seedRepoOnMain(t, goDir, map[string]string{
		"src/main.go": "package main\n",
	})
	seedRepoOnMain(t, ngDir, map[string]string{
		"package.json": `{"name":"ui"}`,
	})

	seedBranchCommit(t, goDir, goRepo, "candidate/cand-poly", map[string]string{
		"src/handler.go": "package main\nfunc Handler() {}\n",
	}, "feat: add handler")

	inspector := gitwb.NewGoGitInspector(workbenchRoot)

	tree, err := inspector.ListTreeAtRef(ctx, "main", "candidate/cand-poly")
	if err != nil {
		t.Fatalf("ListTreeAtRef(multi-repo) failed: %v", err)
	}

	foundGoHandler, foundAngularPkg := false, false
	for _, entry := range tree {
		if entry.Path == "go-server/src/handler.go" {
			foundGoHandler = true
		}
		if entry.Path == "angular-view/package.json" {
			foundAngularPkg = true
		}
	}
	if !foundGoHandler || !foundAngularPkg {
		t.Errorf("expected multi-repo tree to include both go-server candidate file and angular-view baseline file, got %+v", tree)
	}

	uiData, err := inspector.ReadFileAtRef(ctx, "main", "candidate/cand-poly", "angular-view/package.json")
	if err != nil || string(uiData) != `{"name":"ui"}` {
		t.Errorf("expected fallback read for untouched mounted repo, got %q (err=%v)", string(uiData), err)
	}
}
