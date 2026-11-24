package workbench

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const MaxPreviewBytes = 1 << 20 // 1 MiB read-only preview cap

// TreeEntry represents a single file or directory inside a workbench.
type TreeEntry struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	IsDir     bool   `json:"is_dir"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// FilePreview is the read-only payload returned when inspecting a single file in a workbench.
type FilePreview struct {
	Path      string `json:"path"`
	Ref       string `json:"ref,omitempty"`
	Language  string `json:"language,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
	IsBinary  bool   `json:"is_binary"`
	Truncated bool   `json:"truncated,omitempty"`
	Content   string `json:"content"`
}

func SanitizeRelativePath(targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}
	cleaned := filepath.Clean(targetPath)
	slash := filepath.ToSlash(cleaned)
	if filepath.IsAbs(cleaned) || strings.HasPrefix(slash, "/") || slash == "." || slash == ".." || strings.HasPrefix(slash, "../") {
		return "", fmt.Errorf("invalid workbench path %q", targetPath)
	}
	if slash == ".git" || strings.HasPrefix(slash, ".git/") || strings.Contains(slash, "/.git/") || strings.HasSuffix(slash, "/.git") {
		return "", fmt.Errorf("access to .git metadata is forbidden")
	}
	return slash, nil
}

func BuildFilePreview(slashPath string, ref string, raw []byte) FilePreview {
	size := int64(len(raw))
	lang := LanguageFromPath(slashPath)

	if IsBinaryPayload(raw) {
		return FilePreview{
			Path:      slashPath,
			Ref:       ref,
			Language:  lang,
			SizeBytes: size,
			IsBinary:  true,
		}
	}

	truncated := false
	displayBytes := raw
	if len(displayBytes) > MaxPreviewBytes {
		displayBytes = displayBytes[:MaxPreviewBytes]
		truncated = true
	}

	return FilePreview{
		Path:      slashPath,
		Ref:       ref,
		Language:  lang,
		SizeBytes: size,
		IsBinary:  false,
		Truncated: truncated,
		Content:   string(displayBytes),
	}
}

func IsBinaryPayload(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) != -1 {
		return true
	}
	return !utf8.Valid(sample)
}

func LanguageFromPath(slashPath string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(slashPath)), ".")
	switch ext {
	case "go":
		return "go"
	case "ts", "tsx":
		return "typescript"
	case "js", "jsx", "mjs", "cjs":
		return "javascript"
	case "html", "htm":
		return "html"
	case "css", "scss":
		return "css"
	case "json":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "md", "markdown":
		return "markdown"
	case "sh", "bash":
		return "shell"
	case "sql":
		return "sql"
	case "proto":
		return "protobuf"
	case "mod", "sum":
		return "gomod"
	case "py":
		return "python"
	case "rs":
		return "rust"
	default:
		return ext
	}
}
