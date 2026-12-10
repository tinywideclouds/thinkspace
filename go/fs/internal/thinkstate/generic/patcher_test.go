package generic_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type genericMockWorkspace struct {
	rootDir      string
	files        map[string][]byte
	executedCmds []string
	failCmds     map[string]error
}

func newGenericMockWorkspace() *genericMockWorkspace {
	return &genericMockWorkspace{
		files:    make(map[string][]byte),
		failCmds: make(map[string]error),
	}
}

func (m *genericMockWorkspace) ResolvePath(path string) string {
	if m.rootDir == "" {
		return path
	}
	if path == "." {
		return m.rootDir
	}
	return filepath.Join(m.rootDir, filepath.FromSlash(path))
}
func (m *genericMockWorkspace) WriteFile(ctx context.Context, path string, data []byte) error {
	m.files[path] = data
	return nil
}
func (m *genericMockWorkspace) RemoveFile(ctx context.Context, path string) error {
	delete(m.files, path)
	return nil
}
func (m *genericMockWorkspace) ReadFile(ctx context.Context, path string) ([]byte, error) {
	data, ok := m.files[path]
	if !ok {
		return nil, errors.New("not found")
	}
	return data, nil
}
func (m *genericMockWorkspace) ListTree(ctx context.Context) ([]workbench.TreeEntry, error) {
	if m.rootDir != "" {
		return workbench.New(m.rootDir).ListTree(ctx)
	}
	return nil, nil
}
func (m *genericMockWorkspace) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	full := strings.TrimSpace(command + " " + strings.Join(args, " "))
	m.executedCmds = append(m.executedCmds, full)
	if err, ok := m.failCmds[full]; ok {
		return "cmd failed", err
	}
	return "ok", nil
}
func (m *genericMockWorkspace) ExecuteCommandInDir(ctx context.Context, relDir string, command string, args ...string) (string, error) {
	if m.rootDir != "" {
		return workbench.New(m.rootDir).ExecuteCommandInDir(ctx, relDir, command, args...)
	}
	return m.ExecuteCommand(ctx, command, args...)
}

func TestSearchReplacePatcher_CreatePatchProseHeadingsCRLFAndContainment(t *testing.T) {
	ctx := context.Background()
	ws := newGenericMockWorkspace()
	// Seed CRLF file on disk to ensure CRLF -> LF normalization matches cleanly
	ws.files["docs/spec.md"] = []byte("# Title\r\nOld paragraph.\r\nFooter.")

	patcher := generic.NewSearchReplacePatcher("Use search/replace")
	if patcher.SystemInstructions() != "Use search/replace" {
		t.Errorf("unexpected SystemInstructions: %q", patcher.SystemInstructions())
	}

	// Include an introductory `### Summary of Changes` Markdown heading in prose before the real `### docs/...` patch header!
	patchInput := "### Summary of Changes\r\nUpdating the guide and spec.\r\n\r\n" +
		"### `docs/new-guide.md`\r\n" +
		"<<<< NEW FILE\r\n" +
		"---\r\ntitle: New Guide\r\noverview: Created via NEW FILE block\r\ntags: [docs]\r\n---\r\n# New Guide\r\n" +
		">>>> END FILE\r\n\r\n" +
		"### docs/spec.md\r\n" +
		"<<<< SEARCH\r\nOld paragraph.\r\n====\r\nNew updated paragraph.\r\n>>>> REPLACE\r\n"

	if err := patcher.Apply(ctx, ws, patchInput); err != nil {
		t.Fatalf("Apply failed when prose contained ### heading or CRLF: %v", err)
	}

	if !strings.Contains(string(ws.files["docs/new-guide.md"]), "title: New Guide") {
		t.Errorf("expected NEW FILE block to create docs/new-guide.md, got %q", string(ws.files["docs/new-guide.md"]))
	}

	got := string(ws.files["docs/spec.md"])
	if !strings.Contains(got, "New updated paragraph.") || strings.Contains(got, "Old paragraph.") {
		t.Errorf("unexpected patched content:\n%s", got)
	}

	// Path traversal and .git metadata writes must both be rejected
	for _, forbiddenPath := range []string{"../outside.md", ".git/hooks/pre-commit", "/etc/passwd"} {
		badPatch := "### " + forbiddenPath + "\n<<<< NEW FILE\npwn\n>>>> END FILE"
		if err := patcher.Apply(ctx, ws, badPatch); err == nil {
			t.Errorf("expected path %q to be rejected by SearchReplacePatcher", forbiddenPath)
		}
	}

	// Truncated / unclosed block must fail explicitly instead of silently succeeding on earlier blocks
	truncatedPatch := "### docs/spec.md\n<<<< NEW FILE\ntruncated stream without end marker"
	if err := patcher.Apply(ctx, ws, truncatedPatch); err == nil {
		t.Errorf("expected unclosed NEW FILE block to return an error")
	}

	emptySearchPatch := "### docs/spec.md\n<<<< SEARCH\n   \n====\ninjected\n>>>> REPLACE"
	if err := patcher.Apply(ctx, ws, emptySearchPatch); err == nil {
		t.Errorf("expected empty SEARCH block to fail")
	}
}

func TestCIVerifier_PreVerifyNonStrictStrictVerifyAndContextCancellation(t *testing.T) {
	ctx := context.Background()
	ws := newGenericMockWorkspace()
	ws.failCmds["fmt-tool"] = errors.New("formatter warning")

	verifier := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		PreVerify: []string{"fmt-tool"},
		Verify:    []string{"check-tool"},
	}, 5*time.Second)

	if err := verifier.Verify(ctx, ws); err != nil {
		t.Fatalf("expected non-strict PreVerify failure to be tolerated when Verify passes, got: %v", err)
	}
	if len(ws.executedCmds) != 2 {
		t.Errorf("expected both fmt-tool and check-tool to run, got %v", ws.executedCmds)
	}

	// Cancelled parent context must propagate context.Canceled directly (not masked as TIMEOUT string!)
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	cancelErr := verifier.Verify(cancelCtx, ws)
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected CIVerifier to propagate context.Canceled on cancelled turn, got: %v", cancelErr)
	}
}

func TestCIVerifier_MarkerFilesScopedExecution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	for _, mod := range []string{"go-server/src", "services/worker"} {
		dir := filepath.Join(root, filepath.FromSlash(mod))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test\n"), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	ws := newGenericMockWorkspace()
	ws.rootDir = root

	verifier := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		MarkerFiles: []string{"go.mod"},
		Verify:      []string{"go version"},
	}, 5*time.Second)

	if err := verifier.Verify(ctx, ws); err != nil {
		t.Fatalf("expected marker-scoped verification to succeed across discovered modules, got: %v", err)
	}
}
