package workbench_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWorkbench_ReadWriteAndContainment(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	wb := workbench.New(root)

	if wb.Root() != root {
		t.Errorf("expected Root() %q, got %q", root, wb.Root())
	}

	if err := wb.WriteFile(ctx, "src/main.go", []byte("package main\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	expectedResolved := filepath.Join(root, "src", "main.go")
	if got := wb.ResolvePath("src/main.go"); got != expectedResolved {
		t.Errorf("expected ResolvePath %q, got %q", expectedResolved, got)
	}

	data, err := wb.ReadFile(ctx, "src/main.go")
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(data) != "package main\n" {
		t.Errorf("expected 'package main\\n', got %q", string(data))
	}

	// --- Edge Cases and Security Containment ---

	t.Run("Rejects Path Traversal", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "../outside.txt", []byte("evil")); err == nil {
			t.Errorf("expected WriteFile to reject path traversal")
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

	t.Run("Rejects Empty Paths", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "", []byte("empty")); err == nil {
			t.Errorf("expected WriteFile to reject empty paths")
		}
		if _, err := wb.ReadFile(ctx, ""); err == nil {
			t.Errorf("expected ReadFile to reject empty paths")
		}
	})

	t.Run("Rejects Directory Targets for File Writes", func(t *testing.T) {
		if err := wb.WriteFile(ctx, "src/docs/", []byte("content")); err == nil {
			t.Errorf("expected WriteFile to reject paths with trailing slashes")
		}
	})
}
