package golang_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mockSandbox struct {
	files       map[string][]byte
	shouldDelay bool
}

func newMockSandbox() *mockSandbox {
	return &mockSandbox{
		files: make(map[string][]byte),
	}
}

func (m *mockSandbox) ResolvePath(path string) string {
	if path == "." {
		return ""
	}
	return path
}

func (m *mockSandbox) WriteFile(ctx context.Context, path string, data []byte) error {
	m.files[path] = data
	return nil
}

func (m *mockSandbox) RemoveFile(ctx context.Context, path string) error {
	delete(m.files, path)
	return nil
}

func (m *mockSandbox) ReadFile(ctx context.Context, path string) ([]byte, error) {
	data, ok := m.files[path]
	if !ok {
		return nil, fmt.Errorf("file not found")
	}
	return data, nil
}

func (m *mockSandbox) ExecuteCommand(ctx context.Context, command string, args ...string) (string, error) {
	cmdStr := command + " " + strings.Join(args, " ")

	if m.shouldDelay && strings.Contains(cmdStr, "go test") {
		select {
		case <-time.After(5 * time.Second):
			return "", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	if strings.Contains(cmdStr, "go build") {
		if mainCode, ok := m.files["src/main.go"]; ok {
			if strings.Contains(string(mainCode), "invalid") {
				return "syntax error", fmt.Errorf("exit status 1")
			}
		}
		if _, ok := m.files["src/go.mod"]; !ok {
			return "go.mod file not found", fmt.Errorf("exit status 1")
		}
		return "", nil
	}

	if strings.Contains(cmdStr, "go test") {
		if testCode, ok := m.files["src/main_test.go"]; ok {
			if strings.Contains(string(testCode), "fail") {
				return "test failed", fmt.Errorf("exit status 1")
			}
		}
		return "ok", nil
	}

	if strings.Contains(cmdStr, "go clean") {
		return "", nil
	}

	return "", fmt.Errorf("unknown command: %s", cmdStr)
}

type failingExecWorkspace struct {
	workbench.WorkspaceFS
	execCalls int
}

func (w *failingExecWorkspace) ExecuteCommand(ctx context.Context, cmd string, args ...string) (string, error) {
	return w.ExecuteCommandInDir(ctx, ".", cmd, args...)
}

func (w *failingExecWorkspace) ExecuteCommandInDir(_ context.Context, _ string, _ string, _ ...string) (string, error) {
	w.execCalls++
	return "", errors.New("exec: \"go\": executable file not found in PATH")
}

func setupGoThinkState(t *testing.T, verifyTimeout int) *golang.ThinkState {
	t.Helper()
	config := thinkstate.Config{
		Name: "golang",
		Options: map[string]any{
			"format_imports": true,
		},
		Toolchain: thinkstate.ToolchainConfig{
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "go build -C src ./...", SafeLocal: true},
				{Cmd: "go test -C src ./..."},
			},
		},
		Timeouts: thinkstate.TimeoutsConfig{
			VerifySeconds: verifyTimeout,
		},
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeChange: thinkstate.ToolProposeChangeConfig{
						Description:              "mock tool desc",
						AgentCountDescription:    "mock count desc",
						ContextDigestDescription: "mock digest desc",
						InstructionDescription:   "mock instruction desc",
						TargetFilesDescription:   "mock files desc",
					},
					QueryLens: thinkstate.ToolQueryLensConfig{
						Description:          "mock query lens desc",
						TagDescription:       "mock lens tag",
						ReasoningDescription: "mock lens reasoning",
					},
				},
			},
		},
	}
	config.ApplyDefaults()
	return golang.New(config)
}

func TestGolangInitialize_DraftModeSkipsSubprocessAndFallsBackWhenGoBinaryMissing(t *testing.T) {
	ts := setupGoThinkState(t, 15)

	// 1. Draft mode (VerifyLevelNone) writes src/go.mod directly without invoking ExecuteCommandInDir.
	draftWS := &failingExecWorkspace{WorkspaceFS: workbench.New(t.TempDir())}
	draftCtx := thinkstate.WithVerifyLevel(context.Background(), thinkstate.VerifyLevelNone)
	if err := ts.Initialize(draftCtx, draftWS); err != nil {
		t.Fatalf("Initialize(VerifyLevelNone) failed: %v", err)
	}
	if draftWS.execCalls != 0 {
		t.Errorf("expected 0 subprocess calls in VerifyLevelNone, got %d", draftWS.execCalls)
	}
	if raw, err := draftWS.ReadFile(context.Background(), "src/go.mod"); err != nil || !strings.Contains(string(raw), "module thinkspace/app") {
		t.Errorf("expected fallback src/go.mod written in Draft mode, got %q (err=%v)", string(raw), err)
	}

	// 2. Even in Safe/Full mode, if `go` is missing on the host during Initialize, it falls back cleanly to WriteFile.
	noGoHostWS := &failingExecWorkspace{WorkspaceFS: workbench.New(t.TempDir())}
	if err := ts.Initialize(context.Background(), noGoHostWS); err != nil {
		t.Fatalf("expected Initialize to fall back to WriteFile when `go` binary is missing, got: %v", err)
	}
	if noGoHostWS.execCalls != 1 {
		t.Errorf("expected 1 attempted go mod init call before fallback, got %d", noGoHostWS.execCalls)
	}
	if raw, err := noGoHostWS.ReadFile(context.Background(), "src/go.mod"); err != nil || !strings.Contains(string(raw), "module thinkspace/app") {
		t.Errorf("expected fallback src/go.mod written when `go` binary fails, got %q (err=%v)", string(raw), err)
	}
}

func TestCIVerifier_ASTError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	space := setupGoThinkState(t, 5)
	sandbox := newMockSandbox()

	if err := sandbox.WriteFile(ctx, "src/go.mod", []byte("module test")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.WriteFile(ctx, "src/main.go", []byte("package main\nfunc invalid() {\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	err := space.Verifier().Verify(ctx, sandbox)
	if err == nil {
		t.Fatalf("Expected AST verification to fail on invalid code")
	}
	if !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("Expected error to contain output log, got: %v", err)
	}
}

func TestCIVerifier_MissingGoMod(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	space := setupGoThinkState(t, 5)
	sandbox := newMockSandbox()

	if err := sandbox.WriteFile(ctx, "src/main.go", []byte("package main\nfunc main() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	err := space.Verifier().Verify(ctx, sandbox)
	if err == nil {
		t.Fatalf("Expected verification to fail due to missing go.mod")
	}
	if !strings.Contains(err.Error(), "go.mod file not found") {
		t.Errorf("Expected missing go.mod error, got: %v", err)
	}
}

func TestCIVerifier_Success(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	space := setupGoThinkState(t, 15)
	sandbox := newMockSandbox()

	if err := sandbox.WriteFile(ctx, "src/go.mod", []byte("module testmod\n\ngo 1.21\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.WriteFile(ctx, "src/main.go", []byte("package main\nfunc main() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.WriteFile(ctx, "src/main_test.go", []byte("package main\nimport \"testing\"\nfunc TestMain(t *testing.T) {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	err := space.Verifier().Verify(ctx, sandbox)
	if err != nil {
		t.Fatalf("Expected successful verification, got: %v", err)
	}
}

func TestCIVerifier_TimeoutLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	space := setupGoThinkState(t, 1)
	sandbox := newMockSandbox()
	sandbox.shouldDelay = true

	if err := sandbox.WriteFile(ctx, "src/go.mod", []byte("module testmod\n\ngo 1.21\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sandbox.WriteFile(ctx, "src/main.go", []byte("package main\nfunc main() {}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	err := space.Verifier().Verify(ctx, sandbox)
	if err == nil {
		t.Fatalf("Expected verification to fail due to timeout")
	}
	if !strings.Contains(err.Error(), "TIMEOUT") {
		t.Errorf("Expected timeout error, got: %v", err)
	}
}

func TestGolangMapbook_GenerateLayers(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	srcDir := filepath.Join(workspaceRoot, "src")
	pkgDir := filepath.Join(srcDir, "api")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatalf("failed to setup test directories: %v", err)
	}

	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte("package main"), 0644); err != nil {
		t.Fatalf("failed writing main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "handler.go"), []byte("package api"), 0644); err != nil {
		t.Fatalf("failed writing handler.go: %v", err)
	}

	book := golang.NewMapbook()
	layers, err := book.GenerateLayers(ctx, workbench.New(workspaceRoot))
	if err != nil {
		t.Fatalf("GenerateLayers failed: %v", err)
	}

	conceptual, ok := layers[thinkstate.LayerConceptual]
	if !ok || !strings.Contains(conceptual, "Standard Go project layout") {
		t.Errorf("missing or invalid conceptual layer")
	}

	structural, ok := layers[thinkstate.LayerStructural]
	if !ok {
		t.Fatalf("missing structural layer")
	}

	if !strings.Contains(structural, "src/main.go") {
		t.Errorf("structural tree missing src/main.go, got: \n%s", structural)
	}
	if !strings.Contains(structural, "src/api/handler.go") {
		t.Errorf("structural tree missing src/api/handler.go")
	}
}

func TestGolangMapbook_MultiRepoAndMonorepoDiscovery(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	for relPath, content := range map[string]string{
		"go-server/src/go.mod":        "module myorg.com/go-server\n",
		"go-server/src/cmd/main.go":   "package main\n",
		"services/billing/go.mod":     "module myorg.com/billing\n",
		"services/billing/invoice.go": "package billing\n",
	} {
		full := filepath.Join(workspaceRoot, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	wsFS := workbench.New(workspaceRoot)
	book := golang.NewMapbook()
	layers, err := book.GenerateLayers(ctx, wsFS)
	if err != nil {
		t.Fatalf("GenerateLayers failed: %v", err)
	}

	structural := layers[thinkstate.LayerStructural]
	if !strings.Contains(structural, "go-server/src/cmd/main.go") || !strings.Contains(structural, "services/billing/invoice.go") {
		t.Errorf("expected structural tree to discover all go.mod roots, got:\n%s", structural)
	}

	ts := setupGoThinkState(t, 15)
	if err := ts.Initialize(ctx, wsFS); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workspaceRoot, "src", "go.mod")); err == nil {
		t.Errorf("expected Initialize not to create extra root src/go.mod when modules already exist")
	}

	bundle := &cognition.ThinkBundle{}
	err = ts.EnrichBundle(ctx, bundle, thinkgraph.AttentionFocus{PrimaryFocus: []string{"dependencies"}}, wsFS)
	if err != nil {
		t.Fatalf("EnrichBundle failed: %v", err)
	}
	if len(bundle.Workbench) != 2 {
		t.Fatalf("expected both go.mod files to be loaded into bundle, got %+v", bundle.Workbench)
	}
}

func TestGolangMapbook_GenerateLayers_NoSrcDirectory(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	book := golang.NewMapbook()
	layers, err := book.GenerateLayers(ctx, workbench.New(workspaceRoot))
	if err != nil {
		t.Fatalf("GenerateLayers should gracefully handle missing src directory, but got: %v", err)
	}

	structural, ok := layers[thinkstate.LayerStructural]
	if !ok {
		t.Fatalf("missing structural layer")
	}

	if strings.Contains(structural, "- src/") {
		t.Errorf("expected empty structural tree, got: %s", structural)
	}
}

func TestGoThinkState_InterfaceContractsOptionsAndModelPatcher(t *testing.T) {
	space := setupGoThinkState(t, 15)

	if space.Config().Name != "golang" {
		t.Errorf("Config() failed to return injected config")
	}
	if space.Verifier() == nil {
		t.Errorf("Verifier() returned nil")
	}
	if space.Mapbook() == nil {
		t.Errorf("Mapbook() returned nil")
	}
	if !space.Options().FormatImports {
		t.Errorf("expected FormatImports to be true")
	}

	rawPatch := `{"thought":"Add greeting","patches":[{"file":"src/main.go","action":"full_replace","code":"package main\n\nfunc Greet(name string) string {\n\treturn name\n}\n"}]}`
	proj, err := space.ProjectCandidate(context.Background(), thinkstate.CandidateSnapshot{RawPayload: rawPatch})
	if err != nil {
		t.Fatalf("ProjectCandidate(RawPayload) failed: %v", err)
	}
	if !strings.Contains(proj, "Design Rationale: Add greeting") || !strings.Contains(proj, "func Greet(name string) string") {
		t.Errorf("unexpected raw candidate projection:\n%s", proj)
	}

	fileProj, err := space.ProjectCandidate(context.Background(), thinkstate.CandidateSnapshot{
		Files: map[string]string{
			"src/server.go": "package server\n\ntype Server struct{}\n\nfunc NewServer() *Server { return &Server{} }\n",
		},
	})
	if err != nil {
		t.Fatalf("ProjectCandidate(Files) failed: %v", err)
	}
	if !strings.Contains(fileProj, "`struct Server`") || !strings.Contains(fileProj, "`func NewServer() *Server`") {
		t.Errorf("unexpected materialized file candidate projection:\n%s", fileProj)
	}

	polyPatchSpace := golang.New(thinkstate.Config{
		Name: "golang",
		Options: map[string]any{
			"format_imports": true,
		},
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{
				Model:       "gemini-4-helium",
				PatchFormat: "ast_json",
				ModelPatchFormats: map[string]string{
					"search-replace-model": "search_replace",
				},
			},
		},
	})

	srPatcher := thinkstate.ResolvePatcher(polyPatchSpace, "search-replace-model")
	sandbox := newMockSandbox()
	srInput := "### src/main.go\n<<<< NEW FILE\npackage main\nfunc main(){fmt.Println(\"ok\")}\n>>>> END FILE"
	if err := srPatcher.Apply(context.Background(), sandbox, srInput); err != nil {
		t.Fatalf("model-overridden search_replace patcher failed: %v", err)
	}
	if !strings.Contains(string(sandbox.files["src/main.go"]), `import "fmt"`) {
		t.Errorf("expected goimports post-processor to run on search_replace output, got:\n%s", string(sandbox.files["src/main.go"]))
	}

	disabledSpace := golang.New(thinkstate.Config{
		Name: "golang",
		Options: map[string]any{
			"format_imports": false,
		},
	})
	if disabledSpace.Options().FormatImports {
		t.Errorf("expected FormatImports to be false when disabled in Options")
	}

	sandbox2 := newMockSandbox()
	rawCode := "package main\nfunc main(){fmt.Println(\"hello\")}"
	payload, err := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/main.go", "action": "full_replace", "code": rawCode},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if err := disabledSpace.Patcher().Apply(context.Background(), sandbox2, string(payload)); err != nil {
		t.Fatalf("patcher failed: %v", err)
	}
	if string(sandbox2.files["src/main.go"]) != rawCode {
		t.Errorf("expected raw code untouched when format_imports=false, got %q", string(sandbox2.files["src/main.go"]))
	}
}

func TestGoThinkState_EnrichBundle(t *testing.T) {
	ctx := context.Background()
	workspaceRoot := t.TempDir()

	srcDir := filepath.Join(workspaceRoot, "src")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatalf("failed to create src directory: %v", err)
	}

	expectedGoMod := "module thinkspace/app\n\ngo 1.27\n"
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte(expectedGoMod), 0644); err != nil {
		t.Fatalf("failed to write go.mod: %v", err)
	}

	wsFS := workbench.New(workspaceRoot)
	space := setupGoThinkState(t, 15)

	if err := space.EnrichBundle(ctx, nil, thinkgraph.AttentionFocus{PrimaryFocus: []string{"dependencies"}}, wsFS); err != nil {
		t.Fatalf("expected nil bundle to be ignored safely, got: %v", err)
	}

	t.Run("Proactively Loads Dependencies With Estimated TokenCount", func(t *testing.T) {
		bundle := &cognition.ThinkBundle{}
		focus := thinkgraph.AttentionFocus{
			PrimaryFocus: []string{"database", "#Dependencies"},
		}

		err := space.EnrichBundle(ctx, bundle, focus, wsFS)
		if err != nil {
			t.Fatalf("EnrichBundle failed: %v", err)
		}

		if len(bundle.Workbench) != 1 {
			t.Fatalf("expected 1 item proactively loaded into workbench, got %d", len(bundle.Workbench))
		}

		item := bundle.Workbench[0]
		if item.Path != "src/go.mod" {
			t.Errorf("expected path 'src/go.mod', got '%s'", item.Path)
		}
		if item.Content != expectedGoMod {
			t.Errorf("expected content '%s', got '%s'", expectedGoMod, item.Content)
		}
		if item.TokenCount <= 0 {
			t.Errorf("expected non-zero TokenCount on enriched go.mod WorkbenchItem, got %d", item.TokenCount)
		}
	})

	t.Run("Ignores Unrelated Tags", func(t *testing.T) {
		bundle := &cognition.ThinkBundle{}
		focus := thinkgraph.AttentionFocus{
			PrimaryFocus: []string{"ui", "css"},
		}

		err := space.EnrichBundle(ctx, bundle, focus, wsFS)
		if err != nil {
			t.Fatalf("EnrichBundle failed: %v", err)
		}

		if len(bundle.Workbench) != 0 {
			t.Errorf("expected 0 items in workbench, got %d", len(bundle.Workbench))
		}
	})
}
