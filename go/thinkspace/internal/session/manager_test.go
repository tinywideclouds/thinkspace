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

func TestManager_ActivateChat_CachesSessionRehydratesColdAndPaginates(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "golang"
	chatID := "chat-mgr-activate"

	// 1. Seed 2 turns onto disk via a warm manager
	db1 := newInMemoryBadger(t)
	svcMgr1 := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, db1)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)
	_ = svcMgr1.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" })

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	client := &streamClient{
		responses: []llm.StreamChunk{
			{Text: "First reply"},
			{Text: "Second reply"},
		},
	}
	mgr1 := session.NewManager(logger, reg, svcMgr1, client, nil, nil)
	ui := &testUI{reviewApproved: true}
	if err := mgr1.RunTurn(ctx, spaceID, chatID, "First prompt", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(1) failed: %v", err)
	}
	if err := mgr1.RunTurn(ctx, spaceID, chatID, "Second prompt", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(2) failed: %v", err)
	}

	// 2. Cold boot a new Manager over a fresh BadgerDB and activate via Manager.ActivateChat
	db2 := newInMemoryBadger(t)
	svcMgr2 := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{spawnSandbox: true}
	}, db2)
	mgr2 := session.NewManager(logger, reg, svcMgr2, client, nil, nil)

	coldEmitter := &seMockEmitter{}
	sessA, snap1, err := mgr2.ActivateChat(ctx, spaceID, chatID, session.ActivationOptions{
		PageLimit:   2,
		DigestLimit: 10,
	}, coldEmitter)
	if err != nil {
		t.Fatalf("ActivateChat(cold) failed: %v", err)
	}
	if !snap1.HydratedFromDisk || len(snap1.RecentEvents) != 2 || !snap1.HasMore || snap1.NextCursor == "" {
		t.Fatalf("unexpected cold ActivationSnapshot: %+v", snap1)
	}
	if len(coldEmitter.events) != 1 || coldEmitter.events[0].Type != "session_hydrating" {
		t.Errorf("expected 'session_hydrating' telemetry on cold ActivateChat, got %+v", coldEmitter.events)
	}

	// 3. Paginated ActivateChat reuses the cached *ChatSession and skips hydration
	pageEmitter := &seMockEmitter{}
	sessB, snap2, err := mgr2.ActivateChat(ctx, spaceID, chatID, session.ActivationOptions{
		Cursor:    snap1.NextCursor,
		PageLimit: 2,
	}, pageEmitter)
	if err != nil {
		t.Fatalf("ActivateChat(page 2) failed: %v", err)
	}
	if sessA != sessB {
		t.Errorf("expected Manager.ActivateChat to reuse cached *ChatSession pointer")
	}
	if snap2.HydratedFromDisk || len(snap2.RecentEvents) != 2 || snap2.HasMore || len(pageEmitter.events) != 0 {
		t.Errorf("unexpected paginated ActivationSnapshot: %+v (telemetry=%+v)", snap2, pageEmitter.events)
	}
}