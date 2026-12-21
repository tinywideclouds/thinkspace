package thinkstate

import (
	"context"
	"fmt"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ScaffoldDirectories creates the baseline folder structure defined in the domain configuration
// through WorkspaceFS, ensuring shared initialization works across local and containerized workbenches.
func ScaffoldDirectories(ctx context.Context, workspace workbench.WorkspaceFS, dirs []string) error {
	if workspace == nil {
		return fmt.Errorf("workspace filesystem is nil")
	}
	for _, dir := range dirs {
		if err := workspace.MkdirAll(ctx, dir); err != nil {
			return fmt.Errorf("scaffolding directory %s: %w", dir, err)
		}
	}
	return nil
}
