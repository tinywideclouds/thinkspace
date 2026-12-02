package workbench_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWorkbench_ReadWriteRemoveMkdirAndContainment(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	wb := workbench.New(root)

	if wb.Root() != root {
		t.Errorf("expected Root() %q, got %q", root, wb.Root())
	}

	if err := wb.MkdirAll(ctx, "docs/specs"); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "docs", "specs")); err != nil || !info.IsDir() {
		t.Fatalf("expected docs/specs directory to exist: %v", err)
	}

	if err := wb.WriteFile(ctx, "src/main.go", []byte("package main\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	expectedResolved := filepath.Join(root, "src", "main.go")
	if got := wb.ResolvePath("src/main.go"); got != expectedResolved {
		t.Errorf("expected ResolvePath %q, got %q", expectedResolved, got)
	}
	if got := wb.ResolvePath("."); got != root {
		t.Errorf("expected ResolvePath('.') %q, got %q", root, got)
	}

	data, err := wb.ReadFile(ctx, "src/main.go")
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(data) != "package main\n" {
		t.Errorf("expected 'package main\\n', got %q", string(data))
	}

	if err := wb.WriteFile(ctx, "src/temp.go", []byte("package main\n")); err != nil {
		t.Fatalf("WriteFile(temp.go) failed: %v", err)
	}
	if err := wb.RemoveFile(ctx, "src/temp.go"); err != nil {
		t.Fatalf("RemoveFile failed: %v", err)
	}
	if _, err := wb.ReadFile(ctx, "src/temp.go"); !os.IsNotExist(err) {
		t.Errorf("expected removed file not to exist, got err=%v", err)
	}
	// Removing an already-absent file is idempotent
	if err := wb.RemoveFile(ctx, "src/temp.go"); err != nil {
		t.Errorf("expected idempotent RemoveFile on non-existent file, got %v", err)
	}

	t.Run("Rejects Path Traversal", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "../outside.txt", []byte("evil")); err == nil {
			t.Errorf("expected WriteFile to reject path traversal")
		}
		if err := wb.RemoveFile(ctx, "../outside.txt"); err == nil {
			t.Errorf("expected RemoveFile to reject path traversal")
		}
		if err := wb.MkdirAll(ctx, "../outside-dir"); err == nil {
			t.Errorf("expected MkdirAll to reject path traversal")
		}
		if _, err := wb.ReadFile(ctx, "../outside.txt"); err == nil {
			t.Errorf("expected ReadFile to reject path traversal")
		}
		if got := wb.ResolvePath("../outside.txt"); got != "" {
			t.Errorf("expected ResolvePath to return empty string for trapped path, got %q", got)
		}
	})

	t.Run("Rejects Absolute Paths", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "/etc/passwd", []byte("evil")); err == nil {
			t.Errorf("expected WriteFile to reject absolute paths")
		}
		if _, err := wb.ReadFile(ctx, "/etc/passwd"); err == nil {
			t.Errorf("expected ReadFile to reject absolute paths")
		}
	})

	t.Run("Rejects Git Metadata Access", func(t *testing.T) {
		if err := wb.WriteFile(ctx, ".git/config", []byte("evil")); err == nil {
			t.Errorf("expected WriteFile to reject .git paths")
		}
		if err := wb.RemoveFile(ctx, ".git/HEAD"); err == nil {
			t.Errorf("expected RemoveFile to reject .git paths")
		}
		if _, err := wb.ReadFile(ctx, ".git/HEAD"); err == nil {
			t.Errorf("expected ReadFile to reject .git paths")
		}
		if got := wb.ResolvePath("sub/.git/hooks"); got != "" {
			t.Errorf("expected ResolvePath to reject nested .git paths, got %q", got)
		}
	})

	t.Run("Rejects Empty and Unconfigured Paths", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "", []byte("empty")); err == nil {
			t.Errorf("expected WriteFile to reject empty paths")
		}
		if _, err := wb.ReadFile(ctx, ""); err == nil {
			t.Errorf("expected ReadFile to reject empty paths")
		}
		unconfigured := workbench.New("")
		if _, err := unconfigured.ReadFile(ctx, "main.go"); err == nil {
			t.Errorf("expected unconfigured Workbench to fail ReadFile")
		}
	})

	t.Run("Rejects Directory Targets for File Writes and Removes", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "src/docs/", []byte("content")); err == nil {
			t.Errorf("expected WriteFile to reject paths with trailing slashes")
		}
		if err := wb.RemoveFile(ctx, "src/docs/"); err == nil {
			t.Errorf("expected RemoveFile to reject paths with trailing slashes")
		}
	})

	t.Run("Respects Context Cancellation", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		if _, err := wb.ReadFile(canceledCtx, "src/main.go"); err == nil {
			t.Errorf("expected ReadFile to fail on canceled context")
		}
		if err := wb.WriteFile(canceledCtx, "src/other.go", []byte("pkg")); err == nil {
			t.Errorf("expected WriteFile to fail on canceled context")
		}
	})
}

func TestWorkbench_ListTree(t *testing.T) {
	ctx := context.Background()

	t.Run("NilAndMissingRootReturnEmptySlice", func(t *testing.T) {
		var nilWB *workbench.Workbench
		if entries, err := nilWB.ListTree(ctx); err != nil || len(entries) != 0 {
			t.Errorf("expected empty entries from nil Workbench, got %+v (err=%v)", entries, err)
		}

		missingWB := workbench.New(filepath.Join(t.TempDir(), "does-not-exist"))
		if entries, err := missingWB.ListTree(ctx); err != nil || len(entries) != 0 {
			t.Errorf("expected empty entries for non-existent dir, got %+v (err=%v)", entries, err)
		}
	})

	t.Run("SkipsGitTempAndTopLevelChats", func(t *testing.T) {
		root := t.TempDir()
		wb := workbench.New(root)

		if err := wb.WriteFile(ctx, "src/app.go", []byte("package main\n")); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
		if err := wb.WriteFile(ctx, "README.md", []byte("# Docs\n")); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, ".git", "objects"), 0755); err != nil {
			t.Fatalf("MkdirAll .git failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0644); err != nil {
			t.Fatalf("WriteFile .git/HEAD failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, ".tmp-atomic-123"), []byte("temp"), 0644); err != nil {
			t.Fatalf("WriteFile .tmp failed: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, "chats", "chat-1"), 0755); err != nil {
			t.Fatalf("MkdirAll chats failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, "chats", "chat-1", "ignored.txt"), []byte("ignore"), 0644); err != nil {
			t.Fatalf("WriteFile chats file failed: %v", err)
		}

		entries, err := wb.ListTree(ctx)
		if err != nil {
			t.Fatalf("ListTree failed: %v", err)
		}

		if len(entries) != 3 {
			t.Fatalf("expected 3 filtered entries, got %+v", entries)
		}
		if entries[0].Path != "README.md" || entries[0].IsDir || entries[0].SizeBytes != 7 {
			t.Errorf("unexpected entry[0]: %+v", entries[0])
		}
		if entries[1].Path != "src" || !entries[1].IsDir {
			t.Errorf("unexpected entry[1]: %+v", entries[1])
		}
		if entries[2].Path != "src/app.go" || entries[2].IsDir || entries[2].SizeBytes != 13 {
			t.Errorf("unexpected entry[2]: %+v", entries[2])
		}
	})
}
