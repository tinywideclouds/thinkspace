package workbench_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestResolveExistingPathsAndReadFiles(t *testing.T) {
	ctx := context.Background()
	wb := workbench.New(t.TempDir())

	if err := wb.WriteFile(ctx, "src/handler/handler.go", []byte("package handler\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := wb.WriteFile(ctx, "src/handler/handler_test.go", []byte("package handler\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	resolved, skipped, err := workbench.ResolveExistingPaths(ctx, wb, []string{
		"src/handler/handler.go",
		"src/handler/handler_test", // Extension omitted by LLM
		"src/math/add.go",          // Planned file not created yet
	})
	if err != nil {
		t.Fatalf("ResolveExistingPaths failed: %v", err)
	}

	wantResolved := []string{"src/handler/handler.go", "src/handler/handler_test.go"}
	if !reflect.DeepEqual(resolved, wantResolved) {
		t.Errorf("expected resolved %v, got %v", wantResolved, resolved)
	}
	if !reflect.DeepEqual(skipped, []string{"src/math/add.go"}) {
		t.Errorf("expected skipped [src/math/add.go], got %v", skipped)
	}

	snapshots, err := workbench.ReadFiles(ctx, wb, resolved)
	if err != nil || len(snapshots) != 2 {
		t.Fatalf("ReadFiles failed: %v (len=%d)", err, len(snapshots))
	}
	if snapshots[1].Path != "src/handler/handler_test.go" || snapshots[1].Content != "package handler\n" {
		t.Errorf("unexpected snapshot[1]: %+v", snapshots[1])
	}

	if _, _, err := workbench.ResolveExistingPaths(ctx, wb, []string{"../escape.go"}); err == nil {
		t.Errorf("expected escaping path to fail")
	}
}
