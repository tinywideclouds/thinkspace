package workbench_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestParseAndFormatFSURI(t *testing.T) {
	uri, err := workbench.FormatFSURI("main", "sumerian/ur-3/death-of-ur-nammu.md")
	if err != nil || uri != "fs://main/sumerian/ur-3/death-of-ur-nammu.md" {
		t.Fatalf("FormatFSURI = (%q, %v)", uri, err)
	}

	rootID, relPath, ok := workbench.ParseFSURI("FS://main/sumerian/ur-3/death-of-ur-nammu.md#susa-recension")
	if !ok || rootID != "main" || relPath != "sumerian/ur-3/death-of-ur-nammu.md" {
		t.Fatalf("ParseFSURI failed: ok=%v root=%q path=%q", ok, rootID, relPath)
	}

	for _, bad := range []string{
		"",
		"wiki://en/Gilgamesh",
		"fs://main",
		"fs://main/",
		"fs://main/../space.json",
		"fs://main/.git/HEAD",
		"fs://.hidden/file.md",
		"fs://chats/ledger.jsonl",
	} {
		if r, p, valid := workbench.ParseFSURI(bad); valid {
			t.Errorf("expected ParseFSURI(%q) to fail, got root=%q path=%q", bad, r, p)
		}
	}
}
