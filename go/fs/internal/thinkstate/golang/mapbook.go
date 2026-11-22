package golang

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type Mapbook struct{}

func NewMapbook() *Mapbook {
	return &Mapbook{}
}

func (g *Mapbook) GenerateLayers(ctx context.Context, workspaceRoot string) (map[thinkstate.MapbookLayer]string, error) {
	layers := make(map[thinkstate.MapbookLayer]string)

	var treeBuilder strings.Builder
	treeBuilder.WriteString("Directory Tree:\n")

	moduleRoots, err := thinkstate.DiscoverMarkerRoots(workspaceRoot, "go.mod")
	if err != nil {
		return nil, fmt.Errorf("discovering Go module roots: %w", err)
	}

	// Fallback to standard greenfield src/ directory if no go.mod exists yet
	if len(moduleRoots) == 0 {
		if info, statErr := os.Stat(filepath.Join(workspaceRoot, "src")); statErr == nil && info.IsDir() {
			moduleRoots = []string{"src"}
		}
	}

	walked := make(map[string]bool)
	for _, relRoot := range moduleRoots {
		scanRoot := filepath.Join(workspaceRoot, filepath.FromSlash(relRoot))
		walkErr := filepath.WalkDir(scanRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == scanRoot && errors.Is(err, os.ErrNotExist) {
					return filepath.SkipAll
				}
				return err
			}

			if d.IsDir() && path != scanRoot {
				name := d.Name()
				if name == "chats" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}

			rel, relErr := filepath.Rel(workspaceRoot, path)
			if relErr != nil {
				return fmt.Errorf("computing relative path for %s: %w", path, relErr)
			}
			slashRel := filepath.ToSlash(rel)
			if slashRel == "." || walked[slashRel] {
				return nil
			}
			walked[slashRel] = true

			if d.IsDir() {
				treeBuilder.WriteString(fmt.Sprintf("- %s/\n", slashRel))
			} else {
				treeBuilder.WriteString(fmt.Sprintf("  - %s\n", slashRel))
			}
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("walking Go module tree %s: %w", relRoot, walkErr)
		}
	}

	layers[thinkstate.LayerStructural] = treeBuilder.String()
	if len(moduleRoots) > 1 || (len(moduleRoots) == 1 && moduleRoots[0] != "src") {
		layers[thinkstate.LayerConceptual] = fmt.Sprintf("Architecture Rules: Go module roots discovered at [%s]. Keep new files scoped to their owning module root.", strings.Join(moduleRoots, ", "))
	} else {
		layers[thinkstate.LayerConceptual] = "Architecture Rules: Standard Go project layout. All Go code must reside in the src/ directory."
	}

	return layers, nil
}
