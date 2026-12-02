package thinkstate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubFileWorkspace struct {
	files map[string][]byte
}

func (s *stubFileWorkspace) ResolvePath(path string) string { return path }
func (s *stubFileWorkspace) ReadFile(ctx context.Context, path string) ([]byte, error) {
	return s.files[path], nil
}
func (s *stubFileWorkspace) WriteFile(ctx context.Context, path string, data []byte) error {
	s.files[path] = data
	return nil
}
func (s *stubFileWorkspace) RemoveFile(ctx context.Context, path string) error {
	delete(s.files, path)
	return nil
}

type stubPatcher struct {
	instructions string
}

func (p *stubPatcher) SystemInstructions() string { return p.instructions }
func (p *stubPatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	return fs.WriteFile(ctx, "src/main.go", []byte(llmOutput))
}

func TestWorkerConfig_PatcherSpecForModel(t *testing.T) {
	workerCfg := thinkstate.WorkerConfig{
		PatchFormat:         "ast_json",
		PatcherInstructions: "default ast instructions",
		ModelPatchFormats: map[string]string{
			"claude-sonnet": "search_replace",
		},
		ModelPatcherInstructions: map[string]string{
			"claude-sonnet": "custom search_replace instructions",
		},
	}

	fmtDefault, instrDefault := workerCfg.PatcherSpecForModel("gemini-4-hydrogen", "search_replace")
	if fmtDefault != "ast_json" || instrDefault != "default ast instructions" {
		t.Errorf("unexpected default patcher spec: format=%q instr=%q", fmtDefault, instrDefault)
	}

	fmtOverride, instrOverride := workerCfg.PatcherSpecForModel("claude-sonnet", "ast_json")
	if fmtOverride != "search_replace" || instrOverride != "custom search_replace instructions" {
		t.Errorf("unexpected overridden patcher spec: format=%q instr=%q", fmtOverride, instrOverride)
	}
}

func TestPatcherRegistryAndPostProcessHook(t *testing.T) {
	reg := thinkstate.NewPatcherRegistry()
	reg.Register("stub_fmt", func(instructions string) workbench.Patcher {
		return &stubPatcher{instructions: instructions}
	})

	base, ok := reg.Build("stub_fmt", "use stub")
	if !ok || base.SystemInstructions() != "use stub" {
		t.Fatalf("expected PatcherRegistry to build registered format")
	}

	wrapped := thinkstate.WrapPatcherWithHook(base, func(ctx context.Context, fs workbench.FileWorkspace, cleanPath string, data []byte) []byte {
		if strings.HasSuffix(cleanPath, ".go") {
			return append([]byte("// formatted\n"), data...)
		}
		return data
	})

	ws := &stubFileWorkspace{files: make(map[string][]byte)}
	if err := wrapped.Apply(context.Background(), ws, "package main\n"); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if string(ws.files["src/main.go"]) != "// formatted\npackage main\n" {
		t.Errorf("expected post-process hook to transform written file, got %q", string(ws.files["src/main.go"]))
	}
}
