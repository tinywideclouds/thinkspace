package fileutils

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	ch := s[0]
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

// SanitizeRelativePath validates and normalizes a slash-separated relative workspace path,
// rejecting empty strings, null bytes, Windows volume prefixes, current/parent directory
// traversal ("." / ".."), absolute paths, and any ".git" metadata segment consistently across OSes.
func SanitizeRelativePath(targetPath string) (string, error) {
	trimmed := strings.TrimSpace(targetPath)
	if trimmed == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}
	if strings.IndexByte(trimmed, 0) != -1 {
		return "", fmt.Errorf("invalid null byte in path %q", targetPath)
	}

	// Normalize backslashes on all platforms so Windows-style traversal ("..\secret", ".git\HEAD")
	// is rejected identically on Linux/macOS containers as on Windows hosts.
	slashInput := strings.ReplaceAll(trimmed, "\\", "/")
	if hasWindowsDrivePrefix(slashInput) || strings.HasPrefix(slashInput, "/") || filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("invalid relative path %q", targetPath)
	}

	slash := path.Clean(slashInput)
	if slash == "." || slash == ".." || strings.HasPrefix(slash, "../") || strings.HasPrefix(slash, "/") {
		return "", fmt.Errorf("invalid relative path %q", targetPath)
	}

	for _, seg := range strings.Split(slash, "/") {
		if seg == ".git" {
			return "", fmt.Errorf("access to .git metadata is forbidden")
		}
	}

	return slash, nil
}
