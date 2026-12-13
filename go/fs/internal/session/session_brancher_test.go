package session_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestSessionBrancher_RootAsideAndForkMainTrackPersistBidirectionalVertices(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-session-brancher")
	close(client.blockMainCh)
	ui := &blockingMainGateUI{csTestUI: csTestUI{reviewApproved: true}}

	// 1. Seed Turn 1 on main
	if err := chatSess.RunTurn(ctx, "Turn 1 on main", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(1) failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()
	mainNodes, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainNodes) != 2 {
		t.Fatalf("expected [prompt, model] on main, got %d (err=%v)", len(mainNodes), err)
	}
	prompt1ID := mainNodes[0].ID
	reply1ID := mainNodes[1].ID

	// 2. StartAsideBranch appends EventBranchFork(kind=aside, aside_status=open) onto main without changing ActiveBranch
	asideAddr, asideForkPoint, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch failed: %v", err)
	}
	if asideForkPoint != reply1ID {
		t.Fatalf("expected aside forkPoint %s, got %s", reply1ID, asideForkPoint)
	}
	if chatSess.ActiveBranch() != thinkgraph.MainSubGraphName {
		t.Fatalf("expected ActiveBranch to remain 'main', got %q", chatSess.ActiveBranch())
	}

	// 3. ForkMainTrack on prompt1ID advances forkPoint to reply1ID, writes EventBranchFork(kind=main) on main,
	// writes EventBranchAnchor on main-<8char>, and persists ActiveBranch in meta.json.
	newTrack, newAddr, err := chatSess.ForkMainTrack(ctx, prompt1ID, ui)
	if err != nil {
		t.Fatalf("ForkMainTrack failed: %v", err)
	}
	if !strings.HasPrefix(newTrack, "main-") || chatSess.ActiveBranch() != newTrack {
		t.Fatalf("expected ActiveBranch switched to main-*, got track=%q active=%q", newTrack, chatSess.ActiveBranch())
	}

	// Verify main timeline holds both EventBranchFork vertices (aside + main)
	updatedMainNodes, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline(main) failed: %v", err)
	}
	var sawAsideFork, sawMainFork bool
	for _, n := range updatedMainNodes {
		if n.Type != thinkgraph.EventBranchFork {
			continue
		}
		var bf thinkgraph.BranchFork
		if json.Unmarshal(n.Data, &bf) == nil {
			if bf.ForkedBranch == asideAddr.SubGraph.Name &&
				bf.Kind == thinkgraph.BranchForkAside &&
				bf.ForkPoint == reply1ID &&
				n.Metadata[thinkgraph.AsideStatusMetaKey] == string(thinkgraph.AsideStatusOpen) {
				sawAsideFork = true
			}
			if bf.ForkedBranch == newTrack && bf.Kind == thinkgraph.BranchForkMain && bf.ForkPoint == reply1ID {
				sawMainFork = true
			}
		}
	}
	if !sawAsideFork || !sawMainFork {
		t.Fatalf("expected both aside (open=%v) and main (%v) EventBranchFork nodes on main", sawAsideFork, sawMainFork)
	}

	// Verify forked main-* track carries EventBranchAnchor pointing back to main @ reply1ID
	forkedLocalNodes, err := graphDB.GetSubGraphTimeline(ctx, newAddr, newAddr.GraphID)
	if err != nil || len(forkedLocalNodes) != 1 || forkedLocalNodes[0].Type != thinkgraph.EventBranchAnchor {
		t.Fatalf("expected EventBranchAnchor at root of %s, got %+v (err=%v)", newTrack, forkedLocalNodes, err)
	}
	var anchor thinkgraph.BranchAnchor
	if err := json.Unmarshal(forkedLocalNodes[0].Data, &anchor); err != nil {
		t.Fatalf("unmarshal BranchAnchor failed: %v", err)
	}
	if anchor.ParentBranch != "main" || anchor.ForkPoint != reply1ID {
		t.Errorf("unexpected BranchAnchor on %s: %+v", newTrack, anchor)
	}

	// 4. Reject unknown targetEventID cleanly without mutating ActiveBranch
	if _, _, err := chatSess.ForkMainTrack(ctx, uuid.NewV7(), ui); err == nil {
		t.Errorf("expected ForkMainTrack to fail on non-existent targetEventID")
	}
}

func TestSessionBrancher_ParkContinueAndSealLifecycleEnforcesCausalBoundary(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-aside-lifecycle")
	close(client.blockMainCh)
	ui := &blockingMainGateUI{csTestUI: csTestUI{reviewApproved: true}}

	if err := chatSess.RunTurn(ctx, "Main Turn 1", ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunTurn(Main Turn 1) failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()

	readAsideForkStatus := func(asideName string) string {
		nodes, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
		if err != nil {
			t.Fatalf("GetSubGraphTimeline(main) failed: %v", err)
		}
		for _, n := range nodes {
			if n.Type != thinkgraph.EventBranchFork {
				continue
			}
			var bf thinkgraph.BranchFork
			if json.Unmarshal(n.Data, &bf) == nil && bf.ForkedBranch == asideName {
				return n.Metadata[thinkgraph.AsideStatusMetaKey]
			}
		}
		return ""
	}

	// 1. Start aside -> status starts "open"
	asideAddr, forkPoint, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch failed: %v", err)
	}
	asideName := asideAddr.SubGraph.Name
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusOpen) {
		t.Fatalf("expected initial aside_status='open', got %q", got)
	}

	if err := chatSess.RunAsideTurn(ctx, asideName, "Aside Q1", session.TurnOptions{}, ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q1) failed: %v", err)
	}

	// 2. Park/Fold aside -> status persists as "ignored" without writing any EventBranchJoin on main
	if err := chatSess.ParkAsideBranch(ctx, asideName, ui); err != nil {
		t.Fatalf("ParkAsideBranch failed: %v", err)
	}
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusIgnored) {
		t.Fatalf("expected parked aside_status='ignored', got %q", got)
	}

	// 3. Continue parked aside -> status returns to "open", head advances, forkPoint remains unchanged
	if err := chatSess.RunAsideTurn(ctx, asideName, "Aside Q2 continuation", session.TurnOptions{}, ui, ui, &csTestEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q2 on parked aside) failed: %v", err)
	}
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusOpen) {
		t.Fatalf("expected continued aside_status='open', got %q", got)
	}

	// 4. Rejoin aside -> appends EventBranchJoin and permanently seals the aside branch
	rejoinRes, err := chatSess.RejoinAsideBranch(ctx, asideName, thinkgraph.BranchJoinAsideDigest, ui)
	if err != nil {
		t.Fatalf("RejoinAsideBranch failed: %v", err)
	}
	if rejoinRes.ForkPoint != forkPoint {
		t.Errorf("expected preserved forkPoint %s across continuation, got %s", forkPoint, rejoinRes.ForkPoint)
	}
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusSealed) {
		t.Fatalf("expected rejoined aside_status='sealed', got %q", got)
	}

	// 5. Attempting to append or park after rejoin MUST fail to preserve causal auditability
	if err := chatSess.RunAsideTurn(ctx, asideName, "Illegal post-join write", session.TurnOptions{}, ui, ui, &csTestEmitter{}); err == nil {
		t.Fatalf("expected RunAsideTurn on sealed aside to fail")
	}
	if err := chatSess.ParkAsideBranch(ctx, asideName, ui); err == nil {
		t.Fatalf("expected ParkAsideBranch on sealed aside to fail")
	}
}
