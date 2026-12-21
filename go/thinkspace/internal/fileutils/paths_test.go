package fileutils_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/fileutils"
)

func TestSanitizeRelativePath(t *testing.T) {
	valid := map[string]string{
		"src/main.go":       "src/main.go",
		"src/./nested/a.ts": "src/nested/a.ts",
		`src\nested\win.go`: "src/nested/win.go",
	}
	for in, want := range valid {
		got, err := fileutils.SanitizeRelativePath(in)
		if err != nil || got != want {
			t.Errorf("SanitizeRelativePath(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"../escape.go",
		`..\escape.go`,
		`src\..\..\escape.go`,
		"/etc/passwd",
		`C:\Windows\System32`,
		"C:/Windows/System32",
		"src/bad\x00file.go",
		".git",
		".git/HEAD",
		`.git\HEAD`,
		"sub/.git/config",
		`sub\.git\config`,
	}
	for _, in := range invalid {
		if got, err := fileutils.SanitizeRelativePath(in); err == nil {
			t.Errorf("expected SanitizeRelativePath(%q) to fail, got %q", in, got)
		}
	}
}

func TestComputeLineChanges_LargeFileFallbackStaysLinear(t *testing.T) {
	oldBig := strings.Repeat("old line\n", 1500)
	newBig := strings.Repeat("new line\n", 1500)

	blocks := fileutils.ComputeLineChanges(oldBig, newBig)
	if len(blocks) != 1 || blocks[0].Kind != fileutils.ChangeReplaced || blocks[0].OldCount != 1500 || blocks[0].NewCount != 1500 {
		t.Fatalf("expected linear single-block fallback on >1M-cell diff, got len=%d", len(blocks))
	}
}

func TestLanguageAndFenceMapping(t *testing.T) {
	if got := fileutils.LanguageFromPath("src/server.go"); got != "go" {
		t.Errorf("expected 'go', got %q", got)
	}
	if got := fileutils.LanguageFromPath("README.md"); got != "markdown" {
		t.Errorf("expected 'markdown', got %q", got)
	}
	if got := fileutils.FenceLanguageForPath("README.md"); got != "md" {
		t.Errorf("expected fence 'md', got %q", got)
	}
	if got := fileutils.FenceLanguageForPath("unknown.bin"); got != "" {
		t.Errorf("expected empty fence for unknown extension, got %q", got)
	}

	exts := fileutils.SourceExtensions()
	if !slices.Contains(exts, ".go") || !slices.Contains(exts, ".ts") || !slices.Contains(exts, ".md") {
		t.Errorf("expected SourceExtensions to include .go, .ts, .md, got %v", exts)
	}
}
