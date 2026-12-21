package golang_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
)

func TestProjectCandidate_MaterializedFilesAndSymbolExtraction(t *testing.T) {
	ctx := context.Background()
	space := golang.New(thinkstate.Config{Name: "golang"})

	got, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		Files: map[string]string{
			"src/internal/math/calc.go": `package math

const DefaultPrecision = 6

type Operation interface {
	Eval(a, b float64) float64
}

type Calculator struct {
	Precision int
}

type OpName string

func NewCalculator(
	precision int,
) *Calculator {
	return &Calculator{Precision: precision}
}

func (c *Calculator) Add(a, b float64) float64 {
	return a + b
}
`,
			"docs/design.md": "# Math Service\nClean separation.\n",
			"src/go.mod":     "module example.com/app\n\ngo 1.27\n",
		},
	})
	if err != nil {
		t.Fatalf("ProjectCandidate(Files) failed: %v", err)
	}

	// Verify deterministic lexicographical path ordering (docs/design.md -> src/go.mod -> src/internal/math/calc.go)
	docIdx := strings.Index(got, "#### File `docs/design.md`\n```md\n")
	modIdx := strings.Index(got, "#### File `src/go.mod`\n```mod\n")
	goIdx := strings.Index(got, "#### File `src/internal/math/calc.go` (`package math`)")
	if docIdx == -1 || modIdx == -1 || goIdx == -1 {
		t.Fatalf("missing expected file headers or fences in projection:\n%s", got)
	}
	if !(docIdx < modIdx && modIdx < goIdx) {
		t.Errorf("expected sorted file order docs/design.md < src/go.mod < src/internal/math/calc.go")
	}

	for _, sym := range []string{
		"`interface Operation`",
		"`struct Calculator`",
		"`type OpName`",
		"`func NewCalculator( precision int, ) *Calculator`",
		"`func (c *Calculator) Add(a, b float64) float64`",
	} {
		if !strings.Contains(got, sym) {
			t.Errorf("expected declared symbol %s in projection, got:\n%s", sym, got)
		}
	}
}

func TestProjectCandidate_SyntaxErrorGoFileGracefulFallback(t *testing.T) {
	ctx := context.Background()
	space := golang.New(thinkstate.Config{Name: "golang"})

	brokenSrc := "package broken\n\nfunc Incomplete(\n"
	got, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		Files: map[string]string{
			"src/broken.go": brokenSrc,
		},
	})
	if err != nil {
		t.Fatalf("expected broken Go syntax to degrade gracefully without error, got: %v", err)
	}
	if !strings.Contains(got, "#### File `src/broken.go`\n```go\npackage broken") {
		t.Errorf("expected raw fenced Go block fallback on parse error, got:\n%s", got)
	}
	if strings.Contains(got, "Declared symbols:") {
		t.Errorf("expected no Declared symbols line when AST parse fails")
	}
}

func TestProjectCandidate_HealedRawPayloadAndSnippetSignatures(t *testing.T) {
	ctx := context.Background()
	space := golang.New(thinkstate.Config{Name: "golang"})

	// Wrapped in markdown fences + includes a package-less replace_function snippet,
	// a full Go file with const/var/type/func, an unparseable Go snippet, and a non-Go file.
	rawFencedPayload := "```json\n" + `{
  "thought": "Split math handlers from route registration.",
  "patches": [
    {
      "file": "src/internal/math/ops.go",
      "action": "full_replace",
      "code": "package math\n\nconst Version = \"v1\"\nvar DefaultScale = 2\ntype Adder struct{}\n\nfunc Multiply(a, b int) int {\n\treturn a * b\n}\n"
    },
    {
      "file": "src/internal/server/routes.go",
      "action": "replace_function",
      "name": "registerRoutes",
      "code": "func (s *Server) registerRoutes(mux *http.ServeMux) {\n\tmux.HandleFunc(\"GET /math/add\", handleAdd)\n}"
    },
    {
      "file": "src/internal/broken/bad.go",
      "action": "add_code",
      "code": "func InvalidSyntax( {"
    },
    {
      "file": "docs/routes.md",
      "action": "full_replace",
      "code": "## Endpoints\n- /math/add"
    }
  ]
}` + "\n```"

	got, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		RawPayload: rawFencedPayload,
	})
	if err != nil {
		t.Fatalf("ProjectCandidate(RawPayload) failed: %v", err)
	}

	for _, want := range []string{
		"Design Rationale: Split math handlers from route registration.",
		"### src/internal/math/ops.go (full_replace)",
		"package math",
		`const Version = "v1"`,
		"var DefaultScale = 2",
		"type Adder struct{}",
		"func Multiply(a, b int) int",
		"### src/internal/server/routes.go (replace_function)",
		"func (s *Server) registerRoutes(mux *http.ServeMux)",
		"### src/internal/broken/bad.go (add_code)",
		"func InvalidSyntax( {",
		"### docs/routes.md (full_replace)",
		"## Endpoints",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected RawPayload projection to contain %q, got:\n%s", want, got)
		}
	}

	// Function bodies inside valid Go patches should be stripped down to signatures
	if strings.Contains(got, "return a * b") || strings.Contains(got, "mux.HandleFunc") {
		t.Errorf("expected summarizeGoSignatures to omit function bodies in RawPayload projection, got:\n%s", got)
	}

	// Non-JSON RawPayload falls back to trimmed raw text
	plainText, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		RawPayload: "  Plain non-JSON worker notes  ",
	})
	if err != nil || plainText != "Plain non-JSON worker notes" {
		t.Errorf("expected non-JSON RawPayload fallback, got %q (err=%v)", plainText, err)
	}
}

func TestProjectCandidate_DiffFallbackAndEmptySnapshot(t *testing.T) {
	ctx := context.Background()
	space := golang.New(thinkstate.Config{Name: "golang"})

	diffProj, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{
		Diff: "diff --git a/src/a.go b/src/a.go\n+func A() {}\n",
	})
	if err != nil {
		t.Fatalf("ProjectCandidate(Diff) failed: %v", err)
	}
	if diffProj != "```diff\ndiff --git a/src/a.go b/src/a.go\n+func A() {}\n```" {
		t.Errorf("unexpected diff fallback output:\n%s", diffProj)
	}

	emptyProj, err := space.ProjectCandidate(ctx, thinkstate.CandidateSnapshot{})
	if err != nil || emptyProj != "" {
		t.Errorf("expected empty projection for blank snapshot, got %q (err=%v)", emptyProj, err)
	}
}
