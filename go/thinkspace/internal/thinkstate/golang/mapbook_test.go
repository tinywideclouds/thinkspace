package golang_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestGolangMapbook_SymbolAnnotationsIncludeExportedContractsAndOmitPrivateDetails(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	files := map[string]string{
		"src/go.mod": "module fixtureapi\n\ngo 1.27\n",
		"src/cmd/server/main.go": `package main

import (
	"net/http"
	"os/signal"
)

func helperSetup() {}

func main() {
	_, _ = signal.NotifyContext(nil)
	_ = http.ListenAndServe(":8080", nil)
}
`,
		"src/internal/handler/routes.go": `package handler

import "net/http"

type RouterDeps struct {
	secret string
}

type MathEndpoints interface {
	Add(w http.ResponseWriter, r *http.Request)
}

type privateCache struct{}

func NewRouterWithDeps(deps RouterDeps) http.Handler { return nil }

func (d *RouterDeps) Validate() error { return nil }

func (c *privateCache) flush() {}

func internalParse() {}
`,
		"src/internal/handler/routes_test.go": `package handler_test

import "testing"

func TestRoutes(t *testing.T) {}
`,
	}

	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	layers, err := golang.NewMapbook().GenerateLayers(ctx, workbench.New(root))
	if err != nil {
		t.Fatalf("GenerateLayers failed: %v", err)
	}

	structural := layers[thinkstate.LayerStructural]
	for _, want := range []string{
		"src/cmd/server/main.go [package main: `func main()` | imports: net/http, os/signal]",
		"src/internal/handler/routes.go [package handler:",
		"`struct RouterDeps`",
		"`interface MathEndpoints`",
		"`func NewRouterWithDeps(deps RouterDeps) http.Handler`",
		"`func (d *RouterDeps) Validate() error`",
		"  - src/internal/handler/routes_test.go\n",
	} {
		if !strings.Contains(structural, want) {
			t.Errorf("expected structural mapbook to contain %q, got:\n%s", want, structural)
		}
	}

	for _, forbidden := range []string{
		"helperSetup",
		"privateCache",
		"internalParse",
		"flush",
		"TestRoutes",
	} {
		if strings.Contains(structural, forbidden) {
			t.Errorf("expected private/test symbol %q to be excluded from structural mapbook, got:\n%s", forbidden, structural)
		}
	}
}
