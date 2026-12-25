package golang_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

func TestGoASTPatcher_InvalidJSON(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace("")
	patcher := golang.NewGoASTPatcher("mock instructions", true)

	err := patcher.Apply(ctx, ws, `{"patches": [{"file": "main.go", `)
	if err == nil {
		t.Fatalf("expected patcher to fail on fatally invalid json")
	}
	if !strings.Contains(err.Error(), "invalid patch JSON") {
		t.Errorf("expected JSON parse error, got: %v", err)
	}
}

func TestGoASTPatcher_HealsBackslashSpaceAndMarkdownFences(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	patcher := golang.NewGoASTPatcher("mock instructions", false)

	rawOutput := "```json\n{\"thought\":\"Applying fix\",\"patches\":[{\"file\":\"src/main.go\",\"action\":\"full_replace\",\"code\":\"package main\\n// hello\\ world\"}]}\n```"
	if err := patcher.Apply(ctx, ws, rawOutput); err != nil {
		t.Fatalf("expected patcher to heal backslash-space escape and markdown fences, got: %v", err)
	}

	got := string(ws.files["src/main.go"])
	if !strings.Contains(got, "// hello world") {
		t.Errorf("expected healed Go source content, got:\n%s", got)
	}
}

func TestGoASTPatcher_FormatImports_AddsMissingImportsAndFormats(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())

	if err := ws.WriteFile(ctx, "src/go.mod", []byte("module testapp\n\ngo 1.24\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	patcher := golang.NewGoASTPatcher("mock instructions", true)
	payloadBytes, err := json.Marshal(map[string]any{
		"thought": "Write unformatted main without imports",
		"patches": []map[string]string{{
			"file":   "src/main.go",
			"action": "full_replace",
			"code":   "package main\nfunc main(){\nfmt.Println(\"hello\")\n}",
		}},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	if err := patcher.Apply(ctx, ws, string(payloadBytes)); err != nil {
		t.Fatalf("unexpected patcher error: %v", err)
	}

	result := string(ws.files["src/main.go"])
	if !strings.Contains(result, `import "fmt"`) {
		t.Errorf("expected goimports to inject missing \"fmt\" import, got:\n%s", result)
	}
	if !strings.Contains(result, "func main() {\n\tfmt.Println(\"hello\")\n}") {
		t.Errorf("expected goimports to format function block, got:\n%s", result)
	}
}

func TestGoASTPatcher_FormatImports_DisabledLeavesSourceUntouched(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	patcher := golang.NewGoASTPatcher("mock instructions", false)

	rawCode := "package main\nfunc main(){fmt.Println(\"hello\")}"
	payloadBytes, err := json.Marshal(map[string]any{
		"thought": "Write raw code",
		"patches": []map[string]string{{
			"file":   "src/main.go",
			"action": "full_replace",
			"code":   rawCode,
		}},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	if err := patcher.Apply(ctx, ws, string(payloadBytes)); err != nil {
		t.Fatalf("unexpected patcher error: %v", err)
	}
	if string(ws.files["src/main.go"]) != rawCode {
		t.Errorf("expected raw code to remain untouched when formatImports is false, got:\n%s", string(ws.files["src/main.go"]))
	}
}

func TestGoASTPatcher_FormatImports_SyntaxErrorFallsBackToRaw(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	patcher := golang.NewGoASTPatcher("mock instructions", true)

	brokenCode := "package main\nfunc broken( {\n"
	payloadBytes, err := json.Marshal(map[string]any{
		"thought": "Broken syntax",
		"patches": []map[string]string{{
			"file":   "src/main.go",
			"action": "full_replace",
			"code":   brokenCode,
		}},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	if err := patcher.Apply(ctx, ws, string(payloadBytes)); err != nil {
		t.Fatalf("expected patcher to fall back gracefully on syntax error, got: %v", err)
	}
	if string(ws.files["src/main.go"]) != brokenCode {
		t.Errorf("expected broken code to be written raw for compiler verification, got:\n%s", string(ws.files["src/main.go"]))
	}
}

func TestGoASTPatcher_ReplaceFunction_UpdatesImportsAndDisambiguatesMethodReceivers(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	if err := ws.WriteFile(ctx, "src/go.mod", []byte("module testapp\n\ngo 1.24\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := ws.WriteFile(ctx, "src/main.go", []byte("package main\n\nimport \"strings\"\n\ntype A struct{}\ntype B struct{}\n\nfunc (a *A) Close() string { return \"a\" }\nfunc (b *B) Close() string { return \"b\" }\n\nfunc greet() string {\n\treturn strings.ToUpper(\"hi\")\n}\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	patcher := golang.NewGoASTPatcher("mock instructions", true)
	payloadBytes, err := json.Marshal(map[string]any{
		"thought": "Switch strings to fmt and update (*B).Close via receiver disambiguation",
		"patches": []map[string]string{
			{
				"file":   "src/main.go",
				"action": "replace_function",
				"name":   "greet",
				"code":   "func greet() string {\n\treturn fmt.Sprintf(\"hi %d\", 1)\n}",
			},
			{
				"file":   "src/main.go",
				"action": "replace_function",
				"name":   "Close",
				"code":   "func (b *B) Close() string { return \"b-updated\" }",
			},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	if err := patcher.Apply(ctx, ws, string(payloadBytes)); err != nil {
		t.Fatalf("unexpected patcher error: %v", err)
	}

	result := string(ws.files["src/main.go"])
	if !strings.Contains(result, `import "fmt"`) || strings.Contains(result, `"strings"`) {
		t.Errorf("expected imports updated to fmt only, got:\n%s", result)
	}
	if !strings.Contains(result, `"b-updated"`) || !strings.Contains(result, `return "a"`) {
		t.Errorf("expected (*B).Close updated while (*A).Close preserved, got:\n%s", result)
	}
}

func TestGoASTPatcher_ReplaceSymbolDeleteSymbolAndDeleteFile(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	if err := ws.WriteFile(ctx, "src/go.mod", []byte("module testapp\n\ngo 1.27\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := ws.WriteFile(ctx, "src/obsolete.go", []byte("package main\n")); err != nil {
		t.Fatalf("WriteFile(obsolete.go) failed: %v", err)
	}
	initialService := `package main

import "strings"

const DefaultLimit = 10

const (
	GroupedA = 1
	GroupedB = 2
)

// Store abstracts persistence.
type Store interface {
	Get(key string) string
}

type Config struct {
	Host string
}

// LegacyTrim should be removed along with its unused strings import.
func LegacyTrim(s string) string {
	return strings.TrimSpace(s)
}
`
	if err := ws.WriteFile(ctx, "src/service.go", []byte(initialService)); err != nil {
		t.Fatalf("WriteFile(service.go) failed: %v", err)
	}

	patcher := golang.NewGoASTPatcher("mock instructions", true)
	payloadBytes, err := json.Marshal(map[string]any{
		"thought": "Update Store, Config, and DefaultLimit via replace_symbol, delete LegacyTrim, and delete obsolete.go",
		"patches": []map[string]string{
			{
				"file":   "src/service.go",
				"action": "replace_symbol",
				"name":   "DefaultLimit",
				"code":   "const DefaultLimit = 50",
			},
			{
				"file":   "src/service.go",
				"action": "replace_symbol",
				"name":   "Store",
				"code":   "// Store abstracts key-value persistence.\ntype Store interface {\n\tGet(ctx context.Context, key string) (string, error)\n}",
			},
			{
				"file":   "src/service.go",
				"action": "replace_type",
				"name":   "Config",
				"code":   "type Config struct {\n\tHost    string\n\tTimeout time.Duration\n}",
			},
			{
				"file":   "src/service.go",
				"action": "delete_symbol",
				"name":   "LegacyTrim",
			},
			{
				"file":   "src/obsolete.go",
				"action": "delete_file",
			},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	if err := patcher.Apply(ctx, ws, string(payloadBytes)); err != nil {
		t.Fatalf("Apply(replace_symbol/delete_symbol/delete_file) failed: %v", err)
	}

	if _, exists := ws.files["src/obsolete.go"]; exists {
		t.Errorf("expected delete_file to remove src/obsolete.go")
	}

	got := string(ws.files["src/service.go"])
	for _, want := range []string{
		`"context"`,
		`"time"`,
		"const DefaultLimit = 50",
		"Get(ctx context.Context, key string) (string, error)",
		"Timeout time.Duration",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected patched src/service.go to contain %q, got:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{
		`"strings"`,
		"LegacyTrim",
		"Store abstracts persistence.",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("expected %q to be removed or replaced cleanly, got:\n%s", forbidden, got)
		}
	}

	// Attempting to replace a single constant inside a multi-spec `const (...)` group fails fast safely.
	groupedAttempt, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/service.go",
			"action": "replace_symbol",
			"name":   "GroupedA",
			"code":   "const GroupedA = 99",
		}},
	})
	if err := patcher.Apply(ctx, ws, string(groupedAttempt)); err == nil || !strings.Contains(err.Error(), "multi-declaration group") {
		t.Errorf("expected multi-declaration group safeguard error, got: %v", err)
	}
}

func TestGoASTPatcher_AddCodeAndValidationErrors(t *testing.T) {
	ctx := context.Background()
	ws := newMockPatcherWorkspace(t.TempDir())
	if err := ws.WriteFile(ctx, "src/main.go", []byte("package main\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	patcher := golang.NewGoASTPatcher("mock instructions", false)

	addPayload, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/main.go", "action": "add_code", "code": "func helper() {}"},
		},
	})
	if err := patcher.Apply(ctx, ws, string(addPayload)); err != nil {
		t.Fatalf("add_code failed: %v", err)
	}
	if !strings.Contains(string(ws.files["src/main.go"]), "func helper() {}") {
		t.Errorf("expected helper() to be appended, got:\n%s", string(ws.files["src/main.go"]))
	}

	unknownActionPayload, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{
			{"file": "src/main.go", "action": "delete_everything", "code": ""},
		},
	})
	if err := patcher.Apply(ctx, ws, string(unknownActionPayload)); err == nil {
		t.Errorf("expected error for unsupported patch action")
	}

	traversalPayload, _ := json.Marshal(map[string]string{
		"file": "../escape.go", "action": "full_replace", "code": "package main",
	})
	if err := patcher.Apply(ctx, ws, `{"patches":[`+string(traversalPayload)+`]}`); err == nil {
		t.Errorf("expected error for path traversal in patch file")
	}
}