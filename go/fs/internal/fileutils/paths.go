package fileutils

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SanitizeRelativePath validates and normalizes a slash-separated relative workspace path,
// rejecting empty strings, current/parent directory traversal ("." / ".."), absolute paths
// (both OS-native and leading "/"), and any ".git" metadata segment.
func SanitizeRelativePath(targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}

	cleaned := filepath.Clean(targetPath)
	slash := filepath.ToSlash(cleaned)

	if filepath.IsAbs(cleaned) || strings.HasPrefix(slash, "/") || slash == "." || slash == ".." || strings.HasPrefix(slash, "../") {
		return "", fmt.Errorf("invalid relative path %q", targetPath)
	}

	for _, seg := range strings.Split(slash, "/") {
		if seg == ".git" {
			return "", fmt.Errorf("access to .git metadata is forbidden")
		}
	}

	return slash, nil
}
