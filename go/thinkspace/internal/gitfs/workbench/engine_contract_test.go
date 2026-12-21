package workbench_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	wb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type EngineFactory func(dir string, sharedCodebase bool) wb.Versioner

func getGitBranch(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("failed to get git branch: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func setupTestEnvironment(t *testing.T, factory EngineFactory, sharedCodebase bool) (context.Context, string, wb.Versioner, string, string) {
	t.Helper()
	ctx := context.Background()
	mainDir := t.TempDir()
	engine := factory(mainDir, sharedCodebase)

	baseBranch := "main"
	candidateID := "test-candidate"

	if err := engine.InitWorkbench(ctx, baseBranch); err != nil {
		t.Fatalf("InitWorkbench failed: %v", err)
	}
	if gotBranch := getGitBranch(t, mainDir); gotBranch != baseBranch {
		t.Fatalf("expected initial workbench branch %q, got %q", baseBranch, gotBranch)
	}

	return ctx, mainDir, engine, baseBranch, candidateID
}

func TestWorkbenchEngines(t *testing.T) {
	engines := map[string]EngineFactory{
		"GoGitEngine": func(dir string, shared bool) wb.Versioner {
			return workbench.NewGoGitEngine(dir, shared)
		},
		"GoExecEngine": func(dir string, shared bool) wb.Versioner {
			return workbench.NewGoExecEngine(dir, shared)
		},
	}

	for name, factory := range engines {
		t.Run(name, func(t *testing.T) {
			t.Run("ReadCandidateDiff", func(t *testing.T) { testReadCandidateDiff(t, factory, true) })
			t.Run("ReadCandidateDiff_AfterResolution", func(t *testing.T) { testReadCandidateDiffAfterResolution(t, factory, true) })
			t.Run("ReadCandidateDiff_MultiAttemptAfterResolution", func(t *testing.T) { testReadCandidateDiffMultiAttemptAfterResolution(t, factory, true) })
			t.Run("Lifecycle_Reject", func(t *testing.T) { testAgentSandboxLifecycleReject(t, factory, true) })
			t.Run("Lifecycle_Accept_SharedCodebase", func(t *testing.T) { testAgentSandboxLifecycleAccept(t, factory, true) })
			t.Run("Lifecycle_Accept_ScopedBranch", func(t *testing.T) { testAgentSandboxLifecycleAccept(t, factory, false) })
			t.Run("Sandbox_PathContainmentAndValidation", func(t *testing.T) { testSandboxPathContainmentAndValidation(t, factory) })
			t.Run("Sandbox_ConcurrentSpawnAndTearDown", func(t *testing.T) { testConcurrentSpawnAndTearDown(t, factory) })
		})
	}
}

func testReadCandidateDiff(t *testing.T, factory EngineFactory, sharedCodebase bool) {
	ctx, _, engine, baseBranch, candidateID := setupTestEnvironment(t, factory, sharedCodebase)

	sandbox, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	defer func() {
		if tdErr := sandbox.TearDown(ctx); tdErr != nil {
			t.Errorf("TearDown failed: %v", tdErr)
		}
	}()

	if err := sandbox.WriteFile(ctx, "docs/feature.go", []byte("package feature\n\nfunc Run() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	if err := sandbox.ApplyDraft(ctx, "feat: add feature"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}

	if err := sandbox.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}

	diffStr, err := engine.ReadCandidateDiff(ctx, baseBranch, candidateID)
	if err != nil {
		t.Fatalf("ReadCandidateDiff failed: %v", err)
	}

	if !strings.Contains(diffStr, "func Run() {}") {
		t.Errorf("Diff did not contain expected added text. Got:\n%s", diffStr)
	}

	if _, missingErr := engine.ReadCandidateDiff(ctx, baseBranch, "non-existent-candidate"); missingErr == nil {
		t.Errorf("expected error when reading diff for non-existent candidate")
	}
}

func testReadCandidateDiffAfterResolution(t *testing.T, factory EngineFactory, sharedCodebase bool) {
	ctx, _, engine, baseBranch, _ := setupTestEnvironment(t, factory, sharedCodebase)

	rejectedID := "cand-rejected-diff"
	sb1, err := engine.SpawnCandidateSandbox(ctx, baseBranch, rejectedID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	if err := sb1.WriteFile(ctx, "docs/rejected.go", []byte("package rejected\n\nfunc RejectedFn() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sb1.ApplyDraft(ctx, "feat: rejected"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb1.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sb1.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	if err := engine.Reject(ctx, baseBranch, rejectedID, "superseded"); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}

	rejectedDiff, err := engine.ReadCandidateDiff(ctx, baseBranch, rejectedID)
	if err != nil {
		t.Fatalf("ReadCandidateDiff after Reject failed: %v", err)
	}
	if !strings.Contains(rejectedDiff, "func RejectedFn() {}") {
		t.Errorf("Expected diff from proposal-%s tag to contain RejectedFn, got:\n%s", rejectedID, rejectedDiff)
	}

	acceptedID := "cand-accepted-diff"
	sb2, err := engine.SpawnCandidateSandbox(ctx, baseBranch, acceptedID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	if err := sb2.WriteFile(ctx, "docs/accepted.go", []byte("package accepted\n\nfunc AcceptedFn() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sb2.ApplyDraft(ctx, "feat: accepted"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb2.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sb2.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	if err := engine.Accept(ctx, baseBranch, acceptedID, "ship it"); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}

	acceptedDiff, err := engine.ReadCandidateDiff(ctx, baseBranch, acceptedID)
	if err != nil {
		t.Fatalf("ReadCandidateDiff after Accept failed: %v", err)
	}
	if !strings.Contains(acceptedDiff, "func AcceptedFn() {}") {
		t.Errorf("Expected diff from proposal-%s tag to contain AcceptedFn, got:\n%s", acceptedID, acceptedDiff)
	}
}

func testReadCandidateDiffMultiAttemptAfterResolution(t *testing.T, factory EngineFactory, sharedCodebase bool) {
	ctx, _, engine, baseBranch, _ := setupTestEnvironment(t, factory, sharedCodebase)

	candID := "cand-multi-attempt"
	sb, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}

	// Attempt 1 writes two files (one broken)
	if err := sb.WriteFile(ctx, "src/model.go", []byte("package app\n\ntype User struct{ ID string }\n")); err != nil {
		t.Fatalf("WriteFile(model.go) failed: %v", err)
	}
	if err := sb.WriteFile(ctx, "src/service.go", []byte("package app\n\nfunc Broken(\n")); err != nil {
		t.Fatalf("WriteFile(service.go attempt 1) failed: %v", err)
	}
	if err := sb.ApplyDraft(ctx, "attempt 1"); err != nil {
		t.Fatalf("ApplyDraft(attempt 1) failed: %v", err)
	}

	// Attempt 2 fixes service.go while leaving model.go untouched
	if err := sb.WriteFile(ctx, "src/service.go", []byte("package app\n\nfunc Fixed() User { return User{ID: \"1\"} }\n")); err != nil {
		t.Fatalf("WriteFile(service.go attempt 2) failed: %v", err)
	}
	if err := sb.ApplyDraft(ctx, "attempt 2"); err != nil {
		t.Fatalf("ApplyDraft(attempt 2) failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sb.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	// Archive via Reject -> proposal-cand-multi-attempt tag must still diff BOTH files against baseBranch
	if err := engine.Reject(ctx, baseBranch, candID, "superseded by synthesis"); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}

	archivedDiff, err := engine.ReadCandidateDiff(ctx, baseBranch, candID)
	if err != nil {
		t.Fatalf("ReadCandidateDiff after multi-attempt Reject failed: %v", err)
	}
	if !strings.Contains(archivedDiff, "type User struct") {
		t.Errorf("expected archived proposal diff to retain Attempt 1 file (src/model.go), got:\n%s", archivedDiff)
	}
	if !strings.Contains(archivedDiff, "func Fixed() User") {
		t.Errorf("expected archived proposal diff to include Attempt 2 fix (src/service.go), got:\n%s", archivedDiff)
	}
}

func testAgentSandboxLifecycleReject(t *testing.T, factory EngineFactory, sharedCodebase bool) {
	ctx, mainDir, engine, baseBranch, candidateID := setupTestEnvironment(t, factory, sharedCodebase)

	sandbox, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}

	if err := sandbox.WriteFile(ctx, "docs/auth.go", []byte("package auth\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.ApplyDraft(ctx, "feat: implement auth"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sandbox.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sandbox.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	if err := engine.PreviewCandidate(ctx, baseBranch, candidateID); err != nil {
		t.Fatalf("PreviewCandidate failed: %v", err)
	}

	reason := "CLI manual rejection due to security flaw"
	if err := engine.Reject(ctx, baseBranch, candidateID, reason); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if err := engine.Reject(ctx, baseBranch, candidateID, reason); err != nil {
		t.Fatalf("Duplicate Reject failed: %v", err)
	}

	if getGitBranch(t, mainDir) != baseBranch {
		t.Errorf("Expected branch %s, got %s", baseBranch, getGitBranch(t, mainDir))
	}

	repo, err := git.PlainOpen(mainDir)
	if err != nil {
		t.Fatalf("PlainOpen failed: %v", err)
	}
	tagRefName := plumbing.ReferenceName("refs/tags/proposal-" + candidateID)
	ref, err := repo.Reference(tagRefName, true)
	if err != nil {
		t.Fatalf("Proposal tag was destroyed: %v", err)
	}

	tagObj, err := repo.TagObject(ref.Hash())
	if err != nil {
		t.Fatalf("TagObject failed: %v", err)
	}
	if strings.TrimSpace(tagObj.Message) != "REJECTED: "+reason {
		t.Errorf("Tag reason mismatch. Got: %s", tagObj.Message)
	}
}

func testAgentSandboxLifecycleAccept(t *testing.T, factory EngineFactory, sharedCodebase bool) {
	ctx, mainDir, engine, baseBranch, candidateID := setupTestEnvironment(t, factory, sharedCodebase)

	sandbox, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}

	if err := sandbox.WriteFile(ctx, "docs/api.go", []byte("package api\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.ApplyDraft(ctx, "feat: basic api"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sandbox.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	if err := sandbox.TearDown(ctx); err != nil {
		t.Fatalf("TearDown failed: %v", err)
	}

	if err := engine.PreviewCandidate(ctx, baseBranch, candidateID); err != nil {
		t.Fatalf("PreviewCandidate failed: %v", err)
	}

	reason := "Looks perfect"
	if err := engine.Accept(ctx, baseBranch, candidateID, reason); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}

	repo, err := git.PlainOpen(mainDir)
	if err != nil {
		t.Fatalf("PlainOpen failed: %v", err)
	}
	tagRefName := plumbing.ReferenceName("refs/tags/proposal-" + candidateID)
	ref, err := repo.Reference(tagRefName, true)
	if err != nil {
		t.Fatalf("Reference failed: %v", err)
	}
	tagObj, err := repo.TagObject(ref.Hash())
	if err != nil {
		t.Fatalf("TagObject failed: %v", err)
	}

	if strings.TrimSpace(tagObj.Message) != "ACCEPTED: "+reason {
		t.Errorf("Tag reason mismatch. Got: %s", tagObj.Message)
	}

	var apiCheck string
	if sharedCodebase {
		apiCheck = filepath.Join(mainDir, "docs", "api.go")
	} else {
		apiCheck = filepath.Join(mainDir, baseBranch, "docs", "api.go")
	}

	if _, err := os.Stat(apiCheck); os.IsNotExist(err) {
		t.Errorf("Proposed file %s was missing after acceptance", apiCheck)
	}
}

func testSandboxPathContainmentAndValidation(t *testing.T, factory EngineFactory) {
	ctx, _, engine, baseBranch, candidateID := setupTestEnvironment(t, factory, true)

	sandbox, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candidateID)
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	defer func() { _ = sandbox.TearDown(ctx) }()

	if err := sandbox.WriteFile(ctx, "../../outside.txt", []byte("evil")); err == nil {
		t.Errorf("expected WriteFile to reject path traversal")
	}
	if _, err := sandbox.ReadFile(ctx, "../../outside.txt"); err == nil {
		t.Errorf("expected ReadFile to reject path traversal")
	}
	if got := sandbox.ResolvePath("../../outside.txt"); got != "" {
		t.Errorf("expected ResolvePath to return empty string for escaping path, got %q", got)
	}
	if err := sandbox.WriteFile(ctx, "src/dir/", []byte("data")); err == nil {
		t.Errorf("expected WriteFile to reject directory path with trailing slash")
	}
}

func testConcurrentSpawnAndTearDown(t *testing.T, factory EngineFactory) {
	ctx, _, engine, baseBranch, _ := setupTestEnvironment(t, factory, true)

	const numAgents = 4
	var wg sync.WaitGroup
	errs := make(chan error, numAgents)

	for i := 0; i < numAgents; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			candID := fmt.Sprintf("concurrent-cand-%d", idx)
			sb, err := engine.SpawnCandidateSandbox(ctx, baseBranch, candID)
			if err != nil {
				errs <- fmt.Errorf("spawn %s: %w", candID, err)
				return
			}
			if err := sb.WriteFile(ctx, fmt.Sprintf("src/agent_%d.go", idx), []byte("package main\n")); err != nil {
				_ = sb.TearDown(ctx)
				errs <- fmt.Errorf("write %s: %w", candID, err)
				return
			}
			if err := sb.ApplyDraft(ctx, "feat: concurrent"); err != nil {
				_ = sb.TearDown(ctx)
				errs <- fmt.Errorf("draft %s: %w", candID, err)
				return
			}
			if err := sb.DeliverForReview(ctx); err != nil {
				_ = sb.TearDown(ctx)
				errs <- fmt.Errorf("deliver %s: %w", candID, err)
				return
			}
			if err := sb.TearDown(ctx); err != nil {
				errs <- fmt.Errorf("teardown %s: %w", candID, err)
			}
		}(i)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent sandbox operation failed: %v", err)
	}
}
