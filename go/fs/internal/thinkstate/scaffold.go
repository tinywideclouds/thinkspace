package thinkstate

import (
	"fmt"
	"os"
	"path/filepath"
)

// ScaffoldDirectories creates the baseline folder structure defined in the domain configuration,
// ensuring shared initialization logic is not duplicated across ThinkState implementations.
func ScaffoldDirectories(workspaceRoot string, dirs []string) error {
	for _, dir := range dirs {
		targetPath := filepath.Join(workspaceRoot, filepath.FromSlash(dir))
		if err := os.MkdirAll(targetPath, 0755); err != nil {
			return fmt.Errorf("scaffolding directory %s: %w", dir, err)
		}
	}
	return nil
}
