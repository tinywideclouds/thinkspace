package workbench_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/gitfs"
	"github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	wb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWorkbenchEngines_FastForwardGuardSnapshotBranchRestoreUndeliveredCleanupAndStdoutErrors(t *testing.T) {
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
			ctx, mainDir, engine, baseBranch, _ := setupTestEnvironment(t, factory, true)
			insp := workbench.NewGoGitInspector(mainDir)

			// 1. Undelivered sandbox TearDown must NOT leave an orphan candidate/* branch in ActiveCandidates
			undeliveredSB, err := engine.SpawnCandidateSandbox(ctx, baseBranch, "cand-undelivered")
			if err != nil {
				t.Fatalf("SpawnCandidateSandbox(undelivered) failed: %v", err)
			}
			_ = undeliveredSB.WriteFile(ctx, "src/temp.go", []byte("package main\n"))
			_ = undeliveredSB.ApplyDraft(ctx, "draft before cancel")
			if err := undeliveredSB.TearDown(ctx); err != nil {
				t.Fatalf("TearDown(undelivered) failed: %v", err)
			}
			st, err := insp.InspectWorkbench(ctx, baseBranch)
			if err != nil {
				t.Fatalf("InspectWorkbench failed: %v", err)
			}
			for _, active := range st.ActiveCandidates {
				if active == "cand-undelivered" {
					t.Errorf("%s leaked undelivered candidate branch into ActiveCandidates: %v", name, st.ActiveCandidates)
				}
			}

			// 2. Failing command that writes diagnostics to stdout (like `go test`) must return stdout alongside error
			cmdSB, err := engine.SpawnCandidateSandbox(ctx, baseBranch, "cand-stdout-err")
			if err != nil {
				t.Fatalf("SpawnCandidateSandbox(cmdSB) failed: %v", err)
			}
			out, cmdErr := cmdSB.ExecuteCommand(ctx, "go", "env", "-invalid-flag-xyz")
			_ = cmdSB.TearDown(ctx)
			if cmdErr == nil || out == "" {
				t.Errorf("%s expected non-empty combined output on failing command, out=%q err=%v", name, out, cmdErr)
			}

			// 3. Snapshot while previewing a candidate must switch back to baseBranch rather than committing onto candidate/*
			previewSB, err := engine.SpawnCandidateSandbox(ctx, baseBranch, "cand-preview")
			if err != nil {
				t.Fatalf("SpawnCandidateSandbox(cand-preview) failed: %v", err)
			}
			_ = previewSB.WriteFile(ctx, "src/preview.go", []byte("package preview\n"))
			_ = previewSB.ApplyDraft(ctx, "feat: preview")
			_ = previewSB.DeliverForReview(ctx)
			_ = previewSB.TearDown(ctx)

			if err := engine.PreviewCandidate(ctx, baseBranch, "cand-preview"); err != nil {
				t.Fatalf("PreviewCandidate failed: %v", err)
			}

			// Advance main via Snapshot while workbench was on candidate/cand-preview
			if err := os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("# Base commit\n"), 0644); err != nil {
				t.Fatalf("WriteFile(README) failed: %v", err)
			}
			if _, err := engine.Snapshot(ctx, baseBranch, "chore: advance main"); err != nil {
				t.Fatalf("Snapshot on baseBranch failed: %v", err)
			}
			if gotBranch := getGitBranch(t, mainDir); gotBranch != baseBranch {
				t.Fatalf("expected Snapshot to restore active branch %q, got %q", baseBranch, gotBranch)
			}

			// 4. Now that main has diverged ahead of cand-preview's fork point, Accept MUST reject non-fast-forward merge
			// instead of silently clobbering README.md on main!
			if err := engine.Accept(ctx, baseBranch, "cand-preview", "should fail non-ff"); err == nil {
				t.Fatalf("%s silently overwrote diverged baseBranch on non-fast-forward Accept!", name)
			}
			if _, statErr := os.Stat(filepath.Join(mainDir, "README.md")); statErr != nil {
				t.Errorf("%s lost baseBranch commit README.md after rejected non-ff Accept: %v", name, statErr)
			}
		})
	}
}

func TestCompositeSandbox_BlocksMountedRepoGitMetadataAndValidateRefSegmentRules(t *testing.T) {
	ctx := context.Background()
	goOrigin := seedExternalGitRepo(t, map[string]string{"src/main.go": "package main\n"})
	wbRoot := t.TempDir()
	_ = gitfs.CloneRepository(ctx, goOrigin, "main", filepath.Join(wbRoot, "go-server"))

	comp := workbench.NewCompositeVersioner(wbRoot, func(repoRoot string) wb.Versioner {
		return workbench.NewGoGitEngine(repoRoot, true)
	})
	if err := comp.MountRepo(ctx, wb.RepoMount{Name: "go-server", RepoURL: goOrigin}); err != nil {
		t.Fatalf("MountRepo failed: %v", err)
	}
	_ = comp.InitWorkbench(ctx, "main")

	sb, err := comp.SpawnCandidateSandbox(ctx, "main", "cand-sec")
	if err != nil {
		t.Fatalf("SpawnCandidateSandbox failed: %v", err)
	}
	defer func() { _ = sb.TearDown(ctx) }()

	if err := sb.WriteFile(ctx, "go-server/.git/config", []byte("evil")); err == nil {
		t.Errorf("expected compositeSandbox to block writes to mounted repo .git metadata")
	}
	if _, err := sb.ReadFile(ctx, "go-server/.git/HEAD"); err == nil {
		t.Errorf("expected compositeSandbox to block reads from mounted repo .git metadata")
	}

	for _, invalidRef := range []string{"branch.lock", ".hidden", "a//b", "ref@{0}", "trailing/", "trailing."} {
		if err := gitfs.ValidateRefSegment(invalidRef); err == nil {
			t.Errorf("expected ValidateRefSegment(%q) to fail", invalidRef)
		}
	}
	if err := gitfs.CloneRepository(ctx, "-u./evil", "main", filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Errorf("expected CloneRepository to reject flag-prefixed URL")
	}
}
