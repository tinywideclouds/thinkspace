package thinkstate_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestDiscoverMarkerRoots_MultiRepoAndMonorepo(t *testing.T) {
	root := t.TempDir()

	files := []string{
		"go-server/src/go.mod",
		"services/auth/go.mod",
		"services/billing/go.mod",
		"vendor/ignored/go.mod",
		".git/hooks/go.mod",
		"chats/chat-1/go.mod",
	}
	for _, rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte("module test\n"), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	got, err := thinkstate.DiscoverMarkerRoots(root, "go.mod")
	if err != nil {
		t.Fatalf("DiscoverMarkerRoots failed: %v", err)
	}

	expected := []string{"go-server/src", "services/auth", "services/billing"}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected marker roots %v, got %v", expected, got)
	}
}
