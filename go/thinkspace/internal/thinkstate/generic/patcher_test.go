package generic_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
)

func TestSearchReplacePatcher_CreatePatchProseHeadingsCRLFAndContainment(t *testing.T) {
	ctx := context.Background()
	ws := newGenericMockWorkspace()
	ws.files["docs/spec.md"] = []byte("# Title\r\nOld paragraph.\r\nFooter.")

	patcher := generic.NewSearchReplacePatcher("Use search/replace")
	if patcher.SystemInstructions() != "Use search/replace" {
		t.Errorf("unexpected SystemInstructions: %q", patcher.SystemInstructions())
	}

	if err := patcher.Apply(ctx, nil, "### docs/a.md\n<<<< NEW FILE\nx\n>>>> END FILE"); err == nil {
		t.Fatalf("expected error when workspace is nil")
	}

	patchInput := "### Summary of Changes\r\nUpdating the guide and spec.\r\n\r\n" +
		"### `docs/new-guide.md`\r\n" +
		"<<<< NEW FILE\r\n" +
		"---\r\ntitle: New Guide\r\noverview: Created via NEW FILE block\r\ntags: [docs]\r\n---\r\n# New Guide\r\n" +
		">>>> END FILE\r\n\r\n" +
		"### docs/spec.md\r\n" +
		"<<<< SEARCH\r\nOld paragraph.\r\n====\r\nNew updated paragraph.\r\n>>>> REPLACE\r\n"

	if err := patcher.Apply(ctx, ws, patchInput); err != nil {
		t.Fatalf("Apply failed when prose contained ### heading or CRLF: %v", err)
	}

	if !strings.Contains(string(ws.files["docs/new-guide.md"]), "title: New Guide") {
		t.Errorf("expected NEW FILE block to create docs/new-guide.md, got %q", string(ws.files["docs/new-guide.md"]))
	}

	got := string(ws.files["docs/spec.md"])
	if !strings.Contains(got, "New updated paragraph.") || strings.Contains(got, "Old paragraph.") {
		t.Errorf("unexpected patched content:\n%s", got)
	}

	for _, forbiddenPath := range []string{"../outside.md", ".git/hooks/pre-commit", "/etc/passwd"} {
		badPatch := "### " + forbiddenPath + "\n<<<< NEW FILE\npwn\n>>>> END FILE"
		if err := patcher.Apply(ctx, ws, badPatch); err == nil {
			t.Errorf("expected path %q to be rejected by SearchReplacePatcher", forbiddenPath)
		}
	}

	truncatedPatch := "### docs/spec.md\n<<<< NEW FILE\ntruncated stream without end marker"
	if err := patcher.Apply(ctx, ws, truncatedPatch); err == nil {
		t.Errorf("expected unclosed NEW FILE block to return an error")
	}

	emptySearchPatch := "### docs/spec.md\n<<<< SEARCH\n   \n====\ninjected\n>>>> REPLACE"
	if err := patcher.Apply(ctx, ws, emptySearchPatch); err == nil {
		t.Errorf("expected empty SEARCH block to fail")
	}
}
