package thinkstate_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type failingMkdirWorkspace struct {
	workbench.WorkspaceFS
	failOn string
}

func (f failingMkdirWorkspace) MkdirAll(_ context.Context, dir string) error {
	if dir == f.failOn {
		return errors.New("permission denied")
	}
	return nil
}

func TestScaffoldDirectories_CreatesFoldersAndPropagatesErrors(t *testing.T) {
	ctx := context.Background()

	if err := thinkstate.ScaffoldDirectories(ctx, nil, []string{"docs"}); err == nil {
		t.Fatalf("expected error when workspace filesystem is nil")
	}

	root := t.TempDir()
	ws := workbench.New(root)
	if err := thinkstate.ScaffoldDirectories(ctx, ws, []string{"src/cmd", "docs"}); err != nil {
		t.Fatalf("ScaffoldDirectories failed: %v", err)
	}
	for _, rel := range []string{"src/cmd", "docs"} {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || !info.IsDir() {
			t.Errorf("expected directory %q to exist: err=%v", rel, err)
		}
	}

	errWS := failingMkdirWorkspace{WorkspaceFS: ws, failOn: "restricted"}
	err := thinkstate.ScaffoldDirectories(ctx, errWS, []string{"docs", "restricted"})
	if err == nil || !strings.Contains(err.Error(), "restricted") {
		t.Errorf("expected wrapped MkdirAll error for 'restricted', got: %v", err)
	}
}
