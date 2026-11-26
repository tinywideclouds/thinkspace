package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

// FileSnapshot pairs a sanitized relative workbench path with its UTF-8 content.
type FileSnapshot struct {
	Path    string
	Content string
}

// ReadFiles reads each requested path from reader in order, failing fast if any path
// is unsafe, missing, or unreadable.
func ReadFiles(ctx context.Context, reader FileReader, targetFiles []string) ([]FileSnapshot, error) {
	if len(targetFiles) == 0 {
		return nil, nil
	}
	if reader == nil {
		return nil, fmt.Errorf("workbench file reader is nil")
	}

	snapshots := make([]FileSnapshot, 0, len(targetFiles))
	for _, filePath := range targetFiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		content, err := reader.ReadFile(ctx, filePath)
		if err != nil {
			return nil, fmt.Errorf("fail-fast: requested target file '%s' does not exist or cannot be read: %w", filePath, err)
		}
		snapshots = append(snapshots, FileSnapshot{
			Path:    filePath,
			Content: string(content),
		})
	}
	return snapshots, nil
}

// ResolveExistingPaths validates and normalizes requested target paths against reader:
//   - Rejects unsafe/escaping paths (../, absolute paths, .git) with an error.
//   - Keeps exact existing files (deduplicated, preserving order).
//   - Repairs unambiguous extensionless paths using fileutils.SourceExtensions()
//     (e.g. "src/internal/handler/handler_test" -> "src/internal/handler/handler_test.go").
//   - Returns missing paths in skipped rather than failing so planned new files do not abort turns.
func ResolveExistingPaths(
	ctx context.Context,
	reader FileReader,
	requested []string,
) (resolved []string, skipped []string, err error) {
	if len(requested) == 0 || reader == nil {
		return nil, nil, nil
	}

	seen := make(map[string]bool, len(requested))
	probeExts := fileutils.SourceExtensions()

	for _, raw := range requested {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		cleanSlash, sanitizeErr := fileutils.SanitizeRelativePath(trimmed)
		if sanitizeErr != nil {
			return nil, nil, sanitizeErr
		}
		if seen[cleanSlash] {
			continue
		}

		if _, readErr := reader.ReadFile(ctx, cleanSlash); readErr == nil {
			seen[cleanSlash] = true
			resolved = append(resolved, cleanSlash)
			continue
		}

		if filepath.Ext(filepath.Base(cleanSlash)) == "" {
			var matches []string
			for _, ext := range probeExts {
				candidate := cleanSlash + ext
				if _, extErr := reader.ReadFile(ctx, candidate); extErr == nil {
					matches = append(matches, candidate)
				}
			}
			if len(matches) == 1 {
				matched := matches[0]
				if !seen[matched] {
					seen[matched] = true
					resolved = append(resolved, matched)
				}
				continue
			}
		}

		skipped = append(skipped, cleanSlash)
	}

	return resolved, skipped, nil
}
