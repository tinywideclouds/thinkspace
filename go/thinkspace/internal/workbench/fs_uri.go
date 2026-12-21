package workbench

import (
	"fmt"
	"strings"
)

const SchemeFS = "fs"

// FormatFSURI formats a canonical workbench bang transport URI: fs://<rootID>/<relPath>.
func FormatFSURI(rootID string, relPath string) (string, error) {
	cleanRoot := strings.TrimSpace(rootID)
	if cleanRoot == "" || strings.ContainsAny(cleanRoot, `/\:`) || cleanRoot == "." || cleanRoot == ".." || strings.HasPrefix(cleanRoot, ".") {
		return "", fmt.Errorf("invalid workbench source root %q", rootID)
	}
	cleanPath, err := SanitizeRelativePath(relPath)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s://%s/%s", SchemeFS, cleanRoot, cleanPath), nil
}

// ParseFSURI unpacks an fs://<rootID>/<relPath> transport URI into (rootID, relPath),
// validating both rootID and relPath containment.
func ParseFSURI(rawURI string) (rootID string, relPath string, ok bool) {
	trimmed := strings.TrimSpace(rawURI)
	prefix := SchemeFS + "://"
	if !strings.HasPrefix(strings.ToLower(trimmed), prefix) {
		return "", "", false
	}
	rest := trimmed[len(prefix):]
	if hashIdx := strings.IndexByte(rest, '#'); hashIdx >= 0 {
		rest = rest[:hashIdx]
	}
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx]
	}

	rawRoot, rawRel, hasSlash := strings.Cut(rest, "/")
	cleanRoot := strings.TrimSpace(rawRoot)
	if !hasSlash ||
		cleanRoot == "" ||
		cleanRoot == "." ||
		cleanRoot == ".." ||
		cleanRoot == "chats" ||
		strings.HasPrefix(cleanRoot, ".") ||
		strings.ContainsAny(cleanRoot, `\:`) {
		return "", "", false
	}

	cleanRel, err := SanitizeRelativePath(rawRel)
	if err != nil || cleanRel == "" {
		return "", "", false
	}
	return cleanRoot, cleanRel, true
}
