package config_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	cmdconfig "github.com/tinywideclouds.com/thinkspace/cmd/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestApplyDevSkeleton_SeedsSpaceChatsConfigsWithoutPollutingChatList(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)

	cmdconfig.ApplyDevSkeleton(nil, mgr)

	skeleton, err := cmdconfig.GetEmbeddedSkeleton()
	if err != nil {
		t.Fatalf("GetEmbeddedSkeleton failed: %v", err)
	}

	meta, err := mgr.GetChatMeta(skeleton.Space, skeleton.Chat)
	if err != nil {
		t.Fatalf("expected skeleton chat meta to be created: %v", err)
	}
	if meta.ActiveThinkState != skeleton.ThinkState {
		t.Errorf("expected ActiveThinkState %q, got %q", skeleton.ThinkState, meta.ActiveThinkState)
	}

	state, err := mgr.GetSpaceState(skeleton.Space)
	if err != nil {
		t.Fatalf("expected skeleton space state to be created: %v", err)
	}
	if state.ThinkState != skeleton.ThinkState {
		t.Errorf("expected SpaceState.ThinkState %q, got %q", skeleton.ThinkState, state.ThinkState)
	}

	// Verify space-scoped configs were scaffolded inside <space>/chats/configs/
	golangYAML := filepath.Join(baseRoot, skeleton.Space, "chats", thinkspace.ConfigsLocation, "golang.yaml")
	if _, err := os.Stat(golangYAML); err != nil {
		t.Errorf("expected space-scoped golang.yaml at %s: %v", golangYAML, err)
	}

	// Verify chats/configs/ is never returned as a conversation by ListChats
	chats, err := mgr.ListChats(context.Background(), skeleton.Space)
	if err != nil {
		t.Fatalf("ListChats failed: %v", err)
	}
	if len(chats) != 1 || chats[0].ID != skeleton.Chat {
		t.Errorf("expected only [%s] in ListChats, got %+v", skeleton.Chat, chats)
	}
}
