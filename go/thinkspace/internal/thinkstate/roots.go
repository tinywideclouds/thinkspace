package thinkstate

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

var skippedDiscoveryDirs = map[string]bool{
	".git":         true,
	"chats":        true,
	"node_modules": true,
	"vendor":       true,
}

func hasIgnoredAncestor(slashPath string) bool {
	parts := strings.Split(slashPath, "/")
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		if skippedDiscoveryDirs[seg] || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// DiscoverMarkerRoots inspects lister and returns sorted slash-separated relative directory
// paths (such as ".", "src", "go-server/src", or "services/billing") containing any of the given
// marker filenames (e.g., "go.mod", "go.work", "package.json").
func DiscoverMarkerRoots(ctx context.Context, lister workbench.TreeLister, markers ...string) ([]string, error) {
	if lister == nil || len(markers) == 0 {
		return nil, nil
	}

	markerSet := make(map[string]bool, len(markers))
	for _, m := range markers {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			markerSet[trimmed] = true
		}
	}
	if len(markerSet) == 0 {
		return nil, nil
	}

	entries, err := lister.ListTree(ctx)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		slashPath := strings.TrimPrefix(entry.Path, "./")
		if hasIgnoredAncestor(slashPath) {
			continue
		}
		base := entry.Name
		if base == "" {
			base = path.Base(slashPath)
		}
		if markerSet[base] {
			relDir := path.Dir(slashPath)
			if relDir == "" {
				relDir = "."
			}
			seen[relDir] = true
		}
	}

	roots := make([]string, 0, len(seen))
	for root := range seen {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	return roots, nil
}
