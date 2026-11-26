package fileutils

import (
	"path/filepath"
	"strings"
)

type extSpec struct {
	ext      string // without leading dot
	language string // canonical editor/viewer language ID
	fence    string // markdown code-fence tag
	probe    bool   // eligible when resolving extensionless LLM target_files
}

var knownExtensions = []extSpec{
	{ext: "go", language: "go", fence: "go", probe: true},
	{ext: "md", language: "markdown", fence: "md", probe: true},
	{ext: "markdown", language: "markdown", fence: "md", probe: false},
	{ext: "ts", language: "typescript", fence: "ts", probe: true},
	{ext: "tsx", language: "typescript", fence: "tsx", probe: true},
	{ext: "js", language: "javascript", fence: "js", probe: true},
	{ext: "jsx", language: "javascript", fence: "jsx", probe: false},
	{ext: "mjs", language: "javascript", fence: "js", probe: false},
	{ext: "cjs", language: "javascript", fence: "js", probe: false},
	{ext: "json", language: "json", fence: "json", probe: true},
	{ext: "yaml", language: "yaml", fence: "yaml", probe: true},
	{ext: "yml", language: "yaml", fence: "yml", probe: true},
	{ext: "html", language: "html", fence: "html", probe: true},
	{ext: "htm", language: "html", fence: "html", probe: false},
	{ext: "scss", language: "css", fence: "scss", probe: true},
	{ext: "css", language: "css", fence: "css", probe: true},
	{ext: "sh", language: "shell", fence: "sh", probe: false},
	{ext: "bash", language: "shell", fence: "bash", probe: false},
	{ext: "sql", language: "sql", fence: "sql", probe: true},
	{ext: "proto", language: "protobuf", fence: "proto", probe: true},
	{ext: "mod", language: "gomod", fence: "mod", probe: false},
	{ext: "sum", language: "gomod", fence: "sum", probe: false},
	{ext: "py", language: "python", fence: "py", probe: true},
	{ext: "rs", language: "rust", fence: "rs", probe: true},
}

var extBySuffix = func() map[string]extSpec {
	m := make(map[string]extSpec, len(knownExtensions))
	for _, spec := range knownExtensions {
		m[spec.ext] = spec
	}
	return m
}()

// LanguageFromPath maps a file path's extension to its canonical language identifier
// (falling back to the lowercase extension when unknown).
func LanguageFromPath(slashPath string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(slashPath)), ".")
	if spec, ok := extBySuffix[ext]; ok {
		return spec.language
	}
	return ext
}

// FenceLanguageForPath returns the Markdown fenced code-block language tag for a path,
// returning "" when no recognized syntax tag applies.
func FenceLanguageForPath(path string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	if spec, ok := extBySuffix[ext]; ok {
		return spec.fence
	}
	return ""
}

// SourceExtensions returns ordered dot-prefixed file extensions (e.g. ".go", ".md", ".ts")
// used when resolving extensionless file references from LLM tool arguments.
func SourceExtensions() []string {
	out := make([]string, 0, len(knownExtensions))
	for _, spec := range knownExtensions {
		if spec.probe {
			out = append(out, "."+spec.ext)
		}
	}
	return out
}
