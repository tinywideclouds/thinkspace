package thinkstate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var skippedDiscoveryDirs = map[string]bool{
	".git":         true,
	"chats":        true,
	"node_modules": true,
	"vendor":       true,
}

// DiscoverMarkerRoots walks workspaceRoot and returns sorted slash-separated relative directory
// paths (such as ".", "src", "go-server/src", or "services/billing") containing any of the given
// marker filenames (e.g., "go.mod", "go.work", "package.json").
func DiscoverMarkerRoots(workspaceRoot string, markers ...string) ([]string, error) {
	if workspaceRoot == "" || len(markers) == 0 {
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

	seen := make(map[string]bool)
	err := filepath.WalkDir(workspaceRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == workspaceRoot && errors.Is(walkErr, os.ErrNotExist) {
				return filepath.SkipAll
			}
			return walkErr
		}

		if d.IsDir() {
			if path != workspaceRoot {
				name := d.Name()
				if skippedDiscoveryDirs[name] || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}

		if markerSet[d.Name()] {
			relDir, relErr := filepath.Rel(workspaceRoot, filepath.Dir(path))
			if relErr != nil {
				return relErr
			}
			seen[filepath.ToSlash(relDir)] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	roots := make([]string, 0, len(seen))
	for root := range seen {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	return roots, nil
}
