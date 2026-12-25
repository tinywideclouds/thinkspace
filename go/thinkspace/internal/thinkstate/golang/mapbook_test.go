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

func TestGolangMapbook_FullTierIncludesStructFieldsInterfaceMethodsAndInternalImports(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	files := map[string]string{
		"src/go.mod": "module fixtureapi\n\ngo 1.27\n",
		"src/cmd/server/main.go": `package main

import (
	"fixtureapi/internal/handler"
	"net/http"
	"os/signal"
)

func helperSetup() {}

func main() {
	_ = handler.RouterDeps{}
	_, _ = signal.NotifyContext(nil)
	_ = http.ListenAndServe(":8080", nil)
}
`,
		"src/internal/store/repo.go": `package store

type Store interface {
	Get(key string) (string, error)
}
`,
		"src/internal/handler/routes.go": `package handler

import (
	"fixtureapi/internal/store"
	"net/http"
)

type RouterDeps struct {
	Repo   store.Store
	Prefix string
	secret string
}

type MathEndpoints interface {
	Add(w http.ResponseWriter, r *http.Request)
	privateHook()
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

	ws := workbench.New(root)
	mb := golang.NewMapbook()

	fullLayers, err := thinkstate.GenerateMapbookLayers(ctx, mb, ws, thinkstate.MapbookTierFull)
	if err != nil {
		t.Fatalf("GenerateMapbookLayers(Full) failed: %v", err)
	}

	structural := fullLayers[thinkstate.LayerStructural]
	for _, want := range []string{
		"src/cmd/server/main.go [package main: `func main()` | imports: internal/handler, net/http, os/signal]",
		"src/internal/handler/routes.go [package handler:",
		"`struct RouterDeps { Repo store.Store; Prefix string }`",
		"`interface MathEndpoints { Add(w http.ResponseWriter, r *http.Request) }`",
		"`func NewRouterWithDeps(deps RouterDeps) http.Handler`",
		"`func (d *RouterDeps) Validate() error`",
		"| imports: internal/store]",
		"  - src/internal/handler/routes_test.go\n",
	} {
		if !strings.Contains(structural, want) {
			t.Errorf("expected full structural mapbook to contain %q, got:\n%s", want, structural)
		}
	}

	if !strings.Contains(fullLayers[thinkstate.LayerConceptual], "module fixtureapi") {
		t.Errorf("expected Conceptual layer to include module path 'module fixtureapi', got:\n%s", fullLayers[thinkstate.LayerConceptual])
	}

	for _, forbidden := range []string{
		"helperSetup",
		"secret",
		"privateHook",
		"privateCache",
		"internalParse",
		"flush",
		"TestRoutes",
	} {
		if strings.Contains(structural, forbidden) {
			t.Errorf("expected private/test detail %q excluded from full structural mapbook, got:\n%s", forbidden, structural)
		}
	}

	// Compact tier keeps file paths + package names while omitting exported symbol signatures
	compactLayers, err := thinkstate.GenerateMapbookLayers(ctx, mb, ws, thinkstate.MapbookTierCompact)
	if err != nil {
		t.Fatalf("GenerateMapbookLayers(Compact) failed: %v", err)
	}
	compactStructural := compactLayers[thinkstate.LayerStructural]
	for _, wantCompact := range []string{
		"src/cmd/server/main.go [package main]\n",
		"src/internal/handler/routes.go [package handler]\n",
		"src/internal/store/repo.go [package store]\n",
	} {
		if !strings.Contains(compactStructural, wantCompact) {
			t.Errorf("expected compact structural mapbook to contain %q, got:\n%s", wantCompact, compactStructural)
		}
	}
	if strings.Contains(compactStructural, "NewRouterWithDeps") || strings.Contains(compactStructural, "MathEndpoints") {
		t.Errorf("expected compact structural mapbook to omit AST symbol signatures, got:\n%s", compactStructural)
	}

	// None tier skips traversal and returns empty layers
	noneLayers, err := thinkstate.GenerateMapbookLayers(ctx, mb, ws, thinkstate.MapbookTierNone)
	if err != nil || len(noneLayers) != 0 {
		t.Errorf("expected MapbookTierNone to return empty layers, got %+v (err=%v)", noneLayers, err)
	}
}