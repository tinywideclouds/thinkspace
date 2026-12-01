package bundle

import (
	"context"
	"log/slog"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ReadFileContexts delegates file reading to workbench.ReadFiles and maps snapshots
// into cognition.WorkbenchItem records with estimated token counts.
func ReadFileContexts(ctx context.Context, reader workbench.FileReader, targetFiles []string) ([]cognition.WorkbenchItem, error) {
	snapshots, err := workbench.ReadFiles(ctx, reader, targetFiles)
	if err != nil || len(snapshots) == 0 {
		return nil, err
	}

	items := make([]cognition.WorkbenchItem, 0, len(snapshots))
	for _, snap := range snapshots {
		items = append(items, cognition.WorkbenchItem{
			Path:       snap.Path,
			Content:    snap.Content,
			TokenCount: cognition.EstimateTextTokens(snap.Content),
		})
	}
	return items, nil
}

// ResolveExistingTargetFiles delegates path containment and extension recovery to
// workbench.ResolveExistingPaths and logs any skipped planned files.
func ResolveExistingTargetFiles(
	ctx context.Context,
	logger *slog.Logger,
	reader workbench.FileReader,
	requested []string,
) ([]string, error) {
	resolved, skipped, err := workbench.ResolveExistingPaths(ctx, reader, requested)
	if err != nil {
		return nil, err
	}
	if logger != nil {
		for _, path := range skipped {
			logger.WarnContext(ctx, "skipping non-existent target_file during bundle preparation", "path", path)
		}
	}
	return resolved, nil
}
