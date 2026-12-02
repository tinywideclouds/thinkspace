package golang

import (
	"context"
	"fmt"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type Mapbook struct{}

func NewMapbook() *Mapbook {
	return &Mapbook{}
}

func shouldIncludeInGoTree(slashPath string, root string) bool {
	if root != "." {
		if slashPath != root && !strings.HasPrefix(slashPath, root+"/") {
			return false
		}
	}

	relWithinRoot := slashPath
	if root != "." {
		if slashPath == root {
			return true
		}
		relWithinRoot = strings.TrimPrefix(slashPath, root+"/")
	}

	parts := strings.Split(relWithinRoot, "/")
	for _, seg := range parts {
		if seg == "chats" || seg == "vendor" || seg == "node_modules" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

func (g *Mapbook) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	layers := make(map[thinkstate.MapbookLayer]string)

	var treeBuilder strings.Builder
	treeBuilder.WriteString("Directory Tree:\n")

	var moduleRoots []string
	var entries []workbench.TreeEntry
	if workspace != nil {
		var err error
		entries, err = workspace.ListTree(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing workspace tree: %w", err)
		}

		moduleRoots, err = thinkstate.DiscoverMarkerRoots(ctx, workspace, "go.mod")
		if err != nil {
			return nil, fmt.Errorf("discovering Go module roots: %w", err)
		}

		if len(moduleRoots) == 0 {
			for _, entry := range entries {
				if (entry.IsDir && entry.Path == "src") || strings.HasPrefix(entry.Path, "src/") {
					moduleRoots = []string{"src"}
					break
				}
			}
		}
	}

	walked := make(map[string]bool)
	for _, relRoot := range moduleRoots {
		for _, entry := range entries {
			slashRel := entry.Path
			if slashRel == "" || slashRel == "." || walked[slashRel] {
				continue
			}
			if !shouldIncludeInGoTree(slashRel, relRoot) {
				continue
			}
			walked[slashRel] = true

			if entry.IsDir {
				fmt.Fprintf(&treeBuilder, "- %s/\n", slashRel)
			} else {
				fmt.Fprintf(&treeBuilder, "  - %s\n", slashRel)
			}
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
