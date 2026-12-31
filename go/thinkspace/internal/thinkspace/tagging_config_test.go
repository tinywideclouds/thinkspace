package thinkspace_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSemanticTagNormalizationAndCleanChatMetaJSON(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(testLogger(), baseRoot, func(string) workbench.Versioner { return nil }, nil)

	gotTags := thinkspace.NormalizeSemanticTags([]string{
		" [Southern Gothic] ",
		"#Blues",
		"southern-gothic",
		"internal/math",
		"   ",
	})
	wantTags := []string{"southern-gothic", "blues", "internal/math"}
	if !slices.Equal(gotTags, wantTags) {
		t.Fatalf("NormalizeSemanticTags = %v, want %v", gotTags, wantTags)
	}

	chatMeta, err := mgr.CreateChat(ctx, "movies", "noir")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	rawInitialMeta, err := os.ReadFile(filepath.Join(baseRoot, "movies", "chats", chatMeta.ID, "meta.json"))
	if err != nil {
		t.Fatalf("ReadFile(meta.json) failed: %v", err)
	}
	for _, forbidden := range []string{`"digestion_horizon"`, `"evaluation_horizon"`, `"tag_warm_turns"`, `"umbrella_tags"`} {
		if strings.Contains(string(rawInitialMeta), forbidden) {
			t.Errorf("expected graph state %s omitted from meta.json, got:\n%s", forbidden, string(rawInitialMeta))
		}
	}
}