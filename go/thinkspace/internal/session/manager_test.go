package session_test

import (
	"context"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestManager_SessionCachingAndAsideDelegation(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-mgr-aside"
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	client := &streamClient{
		responses: []llm.StreamChunk{
			{Text: "Primary reply"},
			{Text: "Aside reply"},
		},
	}

	mgr := session.NewManager(logger, reg, svcMgr, client, nil, nil)
	ui := &testUI{reviewApproved: true}

	s1, err := mgr.GetSession(ctx, spaceID, chatID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	s2, err := mgr.GetSession(ctx, spaceID, chatID)
	if err != nil || s1 != s2 {
		t.Fatalf("expected Manager.GetSession to cache and return identical *ChatSession instance")
	}

	if err := mgr.RunTurn(ctx, spaceID, chatID, "Primary prompt", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Manager.RunTurn failed: %v", err)
	}

	asideAddr, forkPoint, err := mgr.StartAsideBranch(ctx, spaceID, chatID, uuid.Nil(), ui)
	if err != nil || asideAddr == nil || forkPoint == uuid.Nil() {
		t.Fatalf("Manager.StartAsideBranch failed: addr=%+v fork=%s err=%v", asideAddr, forkPoint, err)
	}

	if err := mgr.RunAsideTurn(ctx, spaceID, chatID, asideAddr.SubGraph.Name, "Aside prompt", session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("Manager.RunAsideTurn failed: %v", err)
	}

	res, err := mgr.RejoinAsideBranch(ctx, spaceID, chatID, asideAddr.SubGraph.Name, thinkgraph.BranchJoinSplice, ui)
	if err != nil || res.JoinNodeID == uuid.Nil() {
		t.Fatalf("Manager.RejoinAsideBranch failed: res=%+v err=%v", res, err)
	}
}
