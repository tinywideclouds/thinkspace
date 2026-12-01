package bundle_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestReadFileContexts_WithWorkbench(t *testing.T) {
	ctx := context.Background()
	wb := workbench.New(t.TempDir())

	if err := wb.WriteFile(ctx, "src/main.go", []byte("package main")); err != nil {
		t.Fatalf("WriteFile(src/main.go) failed: %v", err)
	}
	if err := wb.WriteFile(ctx, "src/tiny.txt", []byte("hi")); err != nil {
		t.Fatalf("WriteFile(src/tiny.txt) failed: %v", err)
	}
	if err := wb.WriteFile(ctx, "src/empty.go", []byte("")); err != nil {
		t.Fatalf("WriteFile(src/empty.go) failed: %v", err)
	}

	t.Run("EmptyTargetFiles", func(t *testing.T) {
		res, err := bundle.ReadFileContexts(ctx, wb, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res) != 0 {
			t.Errorf("expected empty items slice, got %d items", len(res))
		}
	})

	t.Run("NilReaderWithTargetsFails", func(t *testing.T) {
		if _, err := bundle.ReadFileContexts(ctx, nil, []string{"src/main.go"}); err == nil {
			t.Errorf("expected error when workbench reader is nil")
		}
	})

	t.Run("ReadsFilesAndEstimatesTokens", func(t *testing.T) {
		res, err := bundle.ReadFileContexts(ctx, wb, []string{"src/main.go", "src/tiny.txt", "src/empty.go"})
		if err != nil {
			t.Fatalf("ReadFileContexts failed: %v", err)
		}
		if len(res) != 3 {
			t.Fatalf("expected 3 items, got %d", len(res))
		}
		if res[0].Path != "src/main.go" || res[0].Content != "package main" || res[0].TokenCount != 3 {
			t.Errorf("unexpected item[0]: %+v", res[0])
		}
		if res[1].Path != "src/tiny.txt" || res[1].TokenCount != 1 {
			t.Errorf("expected minimum TokenCount=1 for non-empty 2-byte file, got %+v", res[1])
		}
		if res[2].Path != "src/empty.go" || res[2].Content != "" || res[2].TokenCount != 0 {
			t.Errorf("expected TokenCount=0 for empty file, got %+v", res[2])
		}
	})

	t.Run("FailFastOnMissingFile", func(t *testing.T) {
		_, err := bundle.ReadFileContexts(ctx, wb, []string{"src/main.go", "src/missing.go"})
		if err == nil {
			t.Fatalf("expected fail-fast error on missing file")
		}
		if !strings.Contains(err.Error(), "fail-fast") {
			t.Errorf("expected fail-fast error message, got %v", err)
		}
	})

	t.Run("RejectsTraversalAndGitMetadataViaWorkbench", func(t *testing.T) {
		if _, err := bundle.ReadFileContexts(ctx, wb, []string{"../outside.txt"}); err == nil {
			t.Errorf("expected path traversal to be rejected")
		}
		if _, err := bundle.ReadFileContexts(ctx, wb, []string{".git/HEAD"}); err == nil {
			t.Errorf("expected .git metadata access to be rejected")
		}
	})

	t.Run("RespectsContextCancellation", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		if _, err := bundle.ReadFileContexts(canceledCtx, wb, []string{"src/main.go"}); err == nil {
			t.Errorf("expected canceled context error")
		}
	})
}

func TestResolveExistingTargetFiles_ExtensionFallbackAndMissingSkip(t *testing.T) {
	ctx := context.Background()
	wb := workbench.New(t.TempDir())

	if err := wb.WriteFile(ctx, "src/internal/handler/handler.go", []byte("package handler\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := wb.WriteFile(ctx, "src/internal/handler/handler_test.go", []byte("package handler\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	got, err := bundle.ResolveExistingTargetFiles(ctx, nil, wb, []string{
		"src/internal/handler/handler.go",
		"src/internal/handler/handler_test", // Missing .go extension from LLM tool call
		"src/internal/math/math.go",         // Brand-new file not created yet
	})
	if err != nil {
		t.Fatalf("ResolveExistingTargetFiles failed: %v", err)
	}

	want := []string{
		"src/internal/handler/handler.go",
		"src/internal/handler/handler_test.go",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected resolved files %v, got %v", want, got)
	}

	if _, err := bundle.ResolveExistingTargetFiles(ctx, nil, wb, []string{"../escape.go"}); err == nil {
		t.Errorf("expected escaping path to return an error")
	}
}

func TestReadFileContexts_WithThinkSpaceWorkbenchReader(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	svc := thinkspace.NewService(logger, nil, workspaceRoot, nil)
	chat := &thinkgraph.ChatAddress{
		ChatID:    "turn-chat-1",
		ProjectID: "space-alpha",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	wbDir := svc.WorkbenchDirectory(chat.ProjectID)
	sharedWB := workbench.New(wbDir)
	if err := sharedWB.WriteFile(ctx, "cmd/app/main.go", []byte("package main\nfunc main() {}\n")); err != nil {
		t.Fatalf("WriteFile(shared) failed: %v", err)
	}

	jailedWB := workbench.New(filepath.Join(wbDir, "chats", chat.ChatID))
	if err := jailedWB.WriteFile(ctx, "notes/plan.md", []byte("# Turn Plan\n")); err != nil {
		t.Fatalf("WriteFile(jailed) failed: %v", err)
	}

	items, err := bundle.ReadFileContexts(ctx, svc.WorkbenchReader(chat), []string{"cmd/app/main.go", "notes/plan.md"})
	if err != nil {
		t.Fatalf("ReadFileContexts via WorkbenchReader failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 WorkbenchItems, got %d", len(items))
	}
	if items[0].Path != "cmd/app/main.go" || items[1].Path != "notes/plan.md" {
		t.Errorf("unexpected paths: %+v", items)
	}
}
