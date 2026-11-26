package workbench

import (
	"bytes"
	"unicode/utf8"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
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

// SanitizeRelativePath delegates relative path containment validation to fileutils.SanitizeRelativePath.
func SanitizeRelativePath(targetPath string) (string, error) {
	return fileutils.SanitizeRelativePath(targetPath)
}

// LanguageFromPath delegates file-extension language detection to fileutils.LanguageFromPath.
func LanguageFromPath(slashPath string) string {
	return fileutils.LanguageFromPath(slashPath)
}

func BuildFilePreview(slashPath string, ref string, raw []byte) FilePreview {
	size := int64(len(raw))
	lang := fileutils.LanguageFromPath(slashPath)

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
