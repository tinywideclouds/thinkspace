package workbench_test

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSanitizeRelativePath(t *testing.T) {
	valid := map[string]string{
		"src/main.go":       "src/main.go",
		"src/./nested/a.ts": "src/nested/a.ts",
	}
	for input, want := range valid {
		got, err := workbench.SanitizeRelativePath(input)
		if err != nil || got != want {
			t.Errorf("SanitizeRelativePath(%q) = (%q, %v), want (%q, nil)", input, got, err, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"../secret.txt",
		"/etc/passwd",
		".git",
		".git/config",
		"sub/.git/HEAD",
	}
	for _, input := range invalid {
		if got, err := workbench.SanitizeRelativePath(input); err == nil {
			t.Errorf("expected SanitizeRelativePath(%q) to fail, got %q", input, got)
		}
	}
}

func TestBuildFilePreview(t *testing.T) {
	t.Run("TextFile", func(t *testing.T) {
		p := workbench.BuildFilePreview("cmd/server/main.go", "main", []byte("package main\n"))
		if p.Path != "cmd/server/main.go" || p.Ref != "main" || p.Language != "go" {
			t.Errorf("unexpected metadata: %+v", p)
		}
		if p.IsBinary || p.Truncated || p.SizeBytes != 13 || p.Content != "package main\n" {
			t.Errorf("unexpected text payload: %+v", p)
		}
	})

	t.Run("BinaryFileOmitsContent", func(t *testing.T) {
		raw := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x0d, 0x0a}
		p := workbench.BuildFilePreview("assets/logo.png", "candidate/c1", raw)
		if !p.IsBinary || p.Content != "" || p.SizeBytes != int64(len(raw)) {
			t.Errorf("expected binary preview without raw content, got %+v", p)
		}
	})

	t.Run("TruncatesOversizedTextFilesAndPreservesValidUTF8AtBoundaries", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), workbench.MaxPreviewBytes+512)
		p := workbench.BuildFilePreview("logs/output.txt", "main", oversized)
		if p.IsBinary || !p.Truncated {
			t.Errorf("expected Truncated=true and IsBinary=false, got %+v", p)
		}
		if p.SizeBytes != int64(len(oversized)) {
			t.Errorf("expected SizeBytes=%d, got %d", len(oversized), p.SizeBytes)
		}
		if len(p.Content) != workbench.MaxPreviewBytes {
			t.Errorf("expected Content capped at %d bytes, got %d", workbench.MaxPreviewBytes, len(p.Content))
		}

		// Place a 4-byte cuneiform rune (𒀭) straddling BOTH byte 8192 AND byte MaxPreviewBytes!
		prefix8k := strings.Repeat("a", 8190) + "𒀭" // bytes 8190..8193 straddle 8192!
		padToCap := strings.Repeat("b", workbench.MaxPreviewBytes-len(prefix8k)-2)
		utf8Straddling := []byte(prefix8k + padToCap + "𒀭" + "trailing")

		pUTF8 := workbench.BuildFilePreview("sumerian/tablet.md", "main", utf8Straddling)
		if pUTF8.IsBinary {
			t.Fatalf("multi-byte UTF-8 rune straddling 8192-byte sample boundary was falsely flagged IsBinary")
		}
		if !pUTF8.Truncated {
			t.Fatalf("expected Truncated=true for oversized UTF-8 file")
		}
		if !utf8.ValidString(pUTF8.Content) {
			t.Fatalf("truncated Content contains invalid trailing UTF-8 bytes (breaks protojson!)")
		}
	})
}

func TestLanguageFromPath(t *testing.T) {
	cases := map[string]string{
		"main.go":       "go",
		"app.ts":        "typescript",
		"view.tsx":      "typescript",
		"index.js":      "javascript",
		"page.html":     "html",
		"styles.scss":   "css",
		"config.json":   "json",
		"pipeline.yaml": "yaml",
		"README.md":     "markdown",
		"deploy.sh":     "shell",
		"schema.sql":    "sql",
		"api.proto":     "protobuf",
		"go.mod":        "gomod",
		"script.py":     "python",
		"lib.rs":        "rust",
		"custom.xyz":    "xyz",
	}
	for path, want := range cases {
		if got := workbench.LanguageFromPath(path); got != want {
			t.Errorf("LanguageFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}
