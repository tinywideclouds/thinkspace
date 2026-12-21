package chat_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/gitfs/chat"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type ArchiverFactory func(chatsRoot string) thinkspace.LedgerArchiver

func TestLedgerArchivers(t *testing.T) {
	archivers := map[string]ArchiverFactory{
		"GoGitLedgerArchiver":  func(dir string) thinkspace.LedgerArchiver { return chat.NewGoGitLedgerArchiver(dir) },
		"GoExecLedgerArchiver": func(dir string) thinkspace.LedgerArchiver { return chat.NewGoExecLedgerArchiver(dir) },
	}

	for name, factory := range archivers {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			chatsRoot := filepath.Join(t.TempDir(), "chats")
			archiver := factory(chatsRoot)

			if err := archiver.Init(ctx); err != nil {
				t.Fatalf("Init failed: %v", err)
			}

			chatDir := filepath.Join(chatsRoot, "chat-1")
			digestPath := filepath.Join(chatDir, "ledger", "digests", "d1.md")
			metaPath := filepath.Join(chatDir, "meta.json")
			previewPath := filepath.Join(chatDir, "previews", "p1.md")
			debugPath := filepath.Join(chatDir, "debug_llm", "llm1.md")

			for _, p := range []string{digestPath, metaPath, previewPath, debugPath} {
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatalf("MkdirAll failed: %v", err)
				}
			}
			if err := os.WriteFile(digestPath, []byte("---\nid: d1\n---\nSummary\n"), 0644); err != nil {
				t.Fatalf("WriteFile digest failed: %v", err)
			}
			if err := os.WriteFile(metaPath, []byte(`{"id":"chat-1"}`), 0644); err != nil {
				t.Fatalf("WriteFile meta failed: %v", err)
			}
			if err := os.WriteFile(previewPath, []byte("ephemeral preview"), 0644); err != nil {
				t.Fatalf("WriteFile preview failed: %v", err)
			}
			if err := os.WriteFile(debugPath, []byte("ephemeral debug"), 0644); err != nil {
				t.Fatalf("WriteFile debug failed: %v", err)
			}

			wbHead := "0123456789abcdef0123456789abcdef01234567"
			sha1, err := archiver.Commit(ctx, "digest(auth): Added login", wbHead)
			if err != nil {
				t.Fatalf("Commit failed: %v", err)
			}
			if sha1 == "" {
				t.Fatalf("expected non-empty commit SHA")
			}

			// Second commit with no new durable changes must be a no-op returning the same HEAD SHA
			sha2, err := archiver.Commit(ctx, "digest(noop): nothing changed", wbHead)
			if err != nil {
				t.Fatalf("No-op Commit failed: %v", err)
			}
			if sha2 != sha1 {
				t.Errorf("expected clean Commit to return existing HEAD %s, got %s", sha1, sha2)
			}

			// Verify commit message includes Workbench-Head trailer and ignores previews/debug_llm
			logCmd := exec.Command("git", "log", "-1", "--format=%B")
			logCmd.Dir = chatsRoot
			logOut, err := logCmd.Output()
			if err != nil {
				t.Fatalf("git log failed: %v", err)
			}
			if !strings.Contains(string(logOut), "Workbench-Head: "+wbHead) {
				t.Errorf("expected commit message to contain Workbench-Head trailer, got:\n%s", string(logOut))
			}

			filesCmd := exec.Command("git", "show", "--name-only", "--pretty=format:", "HEAD")
			filesCmd.Dir = chatsRoot
			filesOut, err := filesCmd.Output()
			if err != nil {
				t.Fatalf("git show failed: %v", err)
			}
			committedFiles := string(filesOut)
			if !strings.Contains(committedFiles, "chat-1/ledger/digests/d1.md") || !strings.Contains(committedFiles, "chat-1/meta.json") {
				t.Errorf("expected digest and meta.json to be committed, got:\n%s", committedFiles)
			}
			if strings.Contains(committedFiles, "previews/") || strings.Contains(committedFiles, "debug_llm/") {
				t.Errorf("expected previews/ and debug_llm/ to be ignored, got:\n%s", committedFiles)
			}
		})
	}
}
