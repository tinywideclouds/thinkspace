package session_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestSessionBrancher_RootAsideAndForkMainTrackPersistBidirectionalVertices(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-session-brancher")
	close(client.blockMainCh)
	ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

	if err := chatSess.RunTurn(ctx, "Turn 1 on main", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunTurn(1) failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()
	mainNodes, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainNodes) != 2 {
		t.Fatalf("expected [prompt, model] on main, got %d (err=%v)", len(mainNodes), err)
	}
	prompt1ID := mainNodes[0].ID
	reply1ID := mainNodes[1].ID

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

	newTrack, newAddr, err := chatSess.ForkMainTrack(ctx, prompt1ID, ui)
	if err != nil {
		t.Fatalf("ForkMainTrack failed: %v", err)
	}
	if !strings.HasPrefix(newTrack, "main-") || chatSess.ActiveBranch() != newTrack {
		t.Fatalf("expected ActiveBranch switched to main-*, got track=%q active=%q", newTrack, chatSess.ActiveBranch())
	}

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

	if _, _, err := chatSess.ForkMainTrack(ctx, uuid.NewV7(), ui); err == nil {
		t.Errorf("expected ForkMainTrack to fail on non-existent targetEventID")
	}
}

func TestSessionBrancher_ParkContinueAndSealLifecycleEnforcesCausalBoundary(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-aside-lifecycle")
	close(client.blockMainCh)
	ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

	if err := chatSess.RunTurn(ctx, "Main Turn 1", ui, ui, testEmitter{}); err != nil {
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

	asideAddr, forkPoint, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch failed: %v", err)
	}
	asideName := asideAddr.SubGraph.Name
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusOpen) {
		t.Fatalf("expected initial aside_status='open', got %q", got)
	}

	if err := chatSess.RunAsideTurn(ctx, asideName, "Aside Q1", session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q1) failed: %v", err)
	}

	if err := chatSess.ParkAsideBranch(ctx, asideName, ui); err != nil {
		t.Fatalf("ParkAsideBranch failed: %v", err)
	}
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusIgnored) {
		t.Fatalf("expected parked aside_status='ignored', got %q", got)
	}

	if err := chatSess.RunAsideTurn(ctx, asideName, "Aside Q2 continuation", session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q2 on parked aside) failed: %v", err)
	}
	if got := readAsideForkStatus(asideName); got != string(thinkgraph.AsideStatusOpen) {
		t.Fatalf("expected continued aside_status='open', got %q", got)
	}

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

	if err := chatSess.RunAsideTurn(ctx, asideName, "Illegal post-join write", session.TurnOptions{}, ui, ui, testEmitter{}); err == nil {
		t.Fatalf("expected RunAsideTurn on sealed aside to fail")
	}
	if err := chatSess.ParkAsideBranch(ctx, asideName, ui); err == nil {
		t.Fatalf("expected ParkAsideBranch on sealed aside to fail")
	}
}

func TestSessionBrancher_IdleAsideAnchorsAtCompletedModelReplyAndNeverReAnswersPreviousPrompt(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-aside-idle-nineveh")
	close(client.blockMainCh)
	ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

	enheduannaPrompt := "Is the relegation of goddesses an accident of conquest or deliberate change?"
	if err := chatSess.RunTurn(ctx, enheduannaPrompt, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("main RunTurn failed: %v", err)
	}

	mainAddr := chatSess.GetActiveAddress()
	mainNodes, err := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	if err != nil || len(mainNodes) != 2 || mainNodes[1].Type != thinkgraph.EventModel {
		t.Fatalf("expected [prompt, model] on main timeline, got %+v (err=%v)", mainNodes, err)
	}
	completedModelReplyID := mainNodes[1].ID

	asideAddr, forkPoint, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch on idle completed chat failed: %v", err)
	}
	if forkPoint != completedModelReplyID {
		t.Fatalf("expected forkPoint to land on completed EventModel %s (not EventPrompt %s), got %s",
			completedModelReplyID, mainNodes[0].ID, forkPoint)
	}

	ninevehPrompt := "what is the modern name for Nineva?"
	if err := chatSess.RunAsideTurn(ctx, asideAddr.SubGraph.Name, ninevehPrompt, session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn failed: %v", err)
	}

	client.mu.Lock()
	asideBundle, ok := client.capturedBundles[ninevehPrompt]
	client.mu.Unlock()
	if !ok {
		t.Fatalf("expected Catalyst.Content to be strictly %q, captured keys: %+v", ninevehPrompt, client.capturedBundles)
	}
	if strings.Contains(asideBundle.Trajectory.Catalyst.Content, "accident of conquest") {
		t.Fatalf("previous main prompt leaked into Aside Catalyst: %q", asideBundle.Trajectory.Catalyst.Content)
	}
	if len(asideBundle.Trajectory.WorkingMemory) != 2 ||
		asideBundle.Trajectory.WorkingMemory[0].Role != "user" ||
		asideBundle.Trajectory.WorkingMemory[1].Role != "model" ||
		!strings.Contains(asideBundle.Trajectory.WorkingMemory[1].Content, "FAST_ASIDE_REPLY_FOR: "+enheduannaPrompt) {
		t.Fatalf("expected WorkingMemory to retain completed [user, model] pair, got: %+v", asideBundle.Trajectory.WorkingMemory)
	}
}

func TestSessionBrancher_ConcurrentAsideForkReadOnlyToolIsolationAndSpliceRejoin(t *testing.T) {
	ctx := context.Background()
	chatSess, client, graphDB := setupAsideSessionTest(t, "chat-aside-splice")
	ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

	close(client.blockMainCh)
	if err := chatSess.RunTurn(ctx, "Initial context question", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("seed RunTurn failed: %v", err)
	}

	mainAddr := chatSess.GetActiveAddress()
	seedNodes, _ := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
	completedSeedModelID := seedNodes[len(seedNodes)-1].ID

	client.blockMainCh = make(chan struct{})
	mainErrCh := make(chan error, 1)
	go func() {
		mainErrCh <- chatSess.RunTurnWithOptions(ctx, "MAIN_DEEP: Design distributed lock service", session.TurnOptions{
			RoleOverride: "manager",
		}, ui, ui, testEmitter{})
	}()
	<-client.mainStartedCh

	asideAddr, forkPoint, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
	if err != nil {
		t.Fatalf("StartAsideBranch failed: %v", err)
	}
	if forkPoint != completedSeedModelID {
		t.Fatalf("expected concurrent Aside forkPoint to anchor at last completed model node %s, got %s", completedSeedModelID, forkPoint)
	}
	if !thinkgraph.IsAsideSubGraph(asideAddr.SubGraph.Name) || asideAddr.GraphID.Prefix != thinkgraph.PrefixAside {
		t.Fatalf("expected PrefixAside aside-* subgraph, got %+v", asideAddr)
	}
	if chatSess.ActiveBranch() != thinkgraph.MainSubGraphName {
		t.Errorf("StartAsideBranch must NOT mutate session ActiveBranch, got %q", chatSess.ActiveBranch())
	}

	if err := chatSess.RunAsideTurn(ctx, asideAddr.SubGraph.Name, "Aside Q1: What does striped locking avoid?", session.TurnOptions{
		RoleOverride: "manager",
		FlowOverride: "guided_epic",
	}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q1) failed: %v", err)
	}
	if err := chatSess.RunAsideTurn(ctx, asideAddr.SubGraph.Name, "/guided Aside Q2: Even slash commands stay read-only", session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
		t.Fatalf("RunAsideTurn(Q2) failed: %v", err)
	}

	client.mu.Lock()
	var q1Tools []string
	for promptKey, toolList := range client.capturedTools {
		if strings.Contains(promptKey, "Aside Q1: What does striped locking avoid?") {
			q1Tools = toolList
			break
		}
	}
	q1Bundle := client.capturedBundles["Aside Q1: What does striped locking avoid?"]
	q2Bundle := client.capturedBundles["/guided Aside Q2: Even slash commands stay read-only"]
	client.mu.Unlock()

	for _, ev := range q1Bundle.Trajectory.WorkingMemory {
		if strings.Contains(ev.Content, "MAIN_DEEP") {
			t.Errorf("in-flight unanswered MAIN_DEEP prompt leaked into Aside Q1 WorkingMemory: %+v", q1Bundle.Trajectory.WorkingMemory)
		}
	}
	for _, forbidden := range []string{
		"escalate_to_architect",
		"scaffold_thinkstate",
		"propose_change",
		"propose_guided_epic",
		"propose_epic",
		"create_digest",
	} {
		if slices.Contains(q1Tools, forbidden) {
			t.Errorf("forbidden mutating/escalating tool %q leaked onto Aside lane: %v", forbidden, q1Tools)
		}
	}
	if !slices.Contains(q1Tools, "inspect_workspace") || !slices.Contains(q1Tools, "query_lens") {
		t.Errorf("expected read-only tools [inspect_workspace, query_lens] on Aside lane, got %v", q1Tools)
	}

	var q2WM strings.Builder
	for _, ev := range q2Bundle.Trajectory.WorkingMemory {
		q2WM.WriteString(ev.Content + "\n")
	}
	if !strings.Contains(q2WM.String(), "Initial context question") ||
		!strings.Contains(q2WM.String(), "FAST_ASIDE_REPLY_FOR: Aside Q1") {
		t.Errorf("expected Aside Q2 WorkingMemory to include completed seed history and Aside Q1, got:\n%s", q2WM.String())
	}

	close(client.blockMainCh)
	if mainErr := <-mainErrCh; mainErr != nil {
		t.Fatalf("MAIN_DEEP RunTurn failed: %v", mainErr)
	}

	rejoinRes, err := chatSess.RejoinAsideBranch(ctx, asideAddr.SubGraph.Name, thinkgraph.BranchJoinSplice, ui)
	if err != nil {
		t.Fatalf("RejoinAsideBranch(splice) failed: %v", err)
	}
	if rejoinRes.JoinNodeID == uuid.Nil() || rejoinRes.ForkPoint != forkPoint || rejoinRes.Mode != thinkgraph.BranchJoinSplice {
		t.Errorf("unexpected AsideRejoinResult: %+v", rejoinRes)
	}

	if err := chatSess.RunTurn(ctx, "Post-rejoin follow-up", ui, ui, testEmitter{}); err != nil {
		t.Fatalf("post-rejoin RunTurn failed: %v", err)
	}
	client.mu.Lock()
	postBundle := client.capturedBundles["Post-rejoin follow-up"]
	client.mu.Unlock()

	var postWM strings.Builder
	for _, ev := range postBundle.Trajectory.WorkingMemory {
		postWM.WriteString(ev.Content + "\n")
	}
	if !strings.Contains(postWM.String(), "DEEP_ARCHITECT_TREATISE_OUTPUT") ||
		!strings.Contains(postWM.String(), "FAST_ASIDE_REPLY_FOR:") {
		t.Errorf("expected post-splice WorkingMemory to contain both deep treatise and aside turns, got:\n%s", postWM.String())
	}
}

func TestSessionBrancher_RejoinDigestModesAndDigestKindInvariants(t *testing.T) {
	ctx := context.Background()

	t.Run("AsideDigestDistillsAsideStampsKindAsideAndKeepsMainVerbatim", func(t *testing.T) {
		chatSess, client, _ := setupAsideSessionTest(t, "chat-rejoin-aside-digest")
		close(client.blockMainCh)
		ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

		_ = chatSess.RunTurnWithOptions(ctx, "MAIN_DEEP: Primary design", session.TurnOptions{RoleOverride: "manager"}, ui, ui, testEmitter{})
		asideAddr, _, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
		if err != nil {
			t.Fatalf("StartAsideBranch failed: %v", err)
		}
		_ = chatSess.RunAsideTurn(ctx, asideAddr.SubGraph.Name, "RAW_ASIDE_TANGENT_TEXT", session.TurnOptions{}, ui, ui, testEmitter{})

		res, err := chatSess.RejoinAsideBranch(ctx, asideAddr.SubGraph.Name, thinkgraph.BranchJoinAsideDigest, ui)
		if err != nil {
			t.Fatalf("RejoinAsideBranch(aside_digest) failed: %v", err)
		}
		if len(res.Digests) != 1 ||
			res.Digests[0].Summary != "DISTILLED_REJOIN_DIGEST_BODY" ||
			res.Digests[0].Kind != thinkgraph.DigestKindAside ||
			!res.Digests[0].IsAside() {
			t.Fatalf("expected 1 distilled aside digest with DigestKindAside, got %+v", res.Digests)
		}

		_ = chatSess.RunTurn(ctx, "After aside_digest", ui, ui, testEmitter{})
		client.mu.Lock()
		b := client.capturedBundles["After aside_digest"]
		client.mu.Unlock()

		var wm strings.Builder
		for _, ev := range b.Trajectory.WorkingMemory {
			wm.WriteString(ev.Content + "\n")
		}
		if !strings.Contains(wm.String(), "DEEP_ARCHITECT_TREATISE_OUTPUT") {
			t.Errorf("expected deep output kept verbatim in WorkingMemory, got:\n%s", wm.String())
		}
		if strings.Contains(wm.String(), "RAW_ASIDE_TANGENT_TEXT") {
			t.Errorf("expected raw aside turns omitted from WorkingMemory in aside_digest mode, got:\n%s", wm.String())
		}
		if !strings.Contains(strings.Join(b.Trajectory.LongTermMemory, "\n"), "DISTILLED_REJOIN_DIGEST_BODY") {
			t.Errorf("expected distilled aside digest in LongTermMemory, got %+v", b.Trajectory.LongTermMemory)
		}
	})

	t.Run("MainDigestCompactsDeepTurnStampsKindAsideAndSplicesAside", func(t *testing.T) {
		chatSess, client, graphDB := setupAsideSessionTest(t, "chat-rejoin-main-digest")
		ui := &blockingMainGateUI{testUI: testUI{reviewApproved: true}}

		client.blockMainCh = make(chan struct{})
		client.mainStartedCh = make(chan struct{})
		client.mainOnce = sync.Once{}
		mainDone := make(chan error, 1)
		go func() {
			mainDone <- chatSess.RunTurnWithOptions(ctx, "MAIN_DEEP: Long treatise prompt", session.TurnOptions{RoleOverride: "manager"}, ui, ui, testEmitter{})
		}()
		<-client.mainStartedCh

		asideAddr, _, err := chatSess.StartAsideBranch(ctx, uuid.Nil(), ui)
		if err != nil {
			t.Fatalf("StartAsideBranch failed: %v", err)
		}
		_ = chatSess.RunAsideTurn(ctx, asideAddr.SubGraph.Name, "KEEP_THIS_ASIDE_TURN_VERBATIM", session.TurnOptions{}, ui, ui, testEmitter{})

		close(client.blockMainCh)
		if err := <-mainDone; err != nil {
			t.Fatalf("main turn failed: %v", err)
		}

		res, err := chatSess.RejoinAsideBranch(ctx, asideAddr.SubGraph.Name, thinkgraph.BranchJoinMainDigest, ui)
		if err != nil {
			t.Fatalf("RejoinAsideBranch(main_digest) failed: %v", err)
		}
		if len(res.Digests) != 1 || res.Digests[0].Kind != thinkgraph.DigestKindAside || !res.Digests[0].IsAside() {
			t.Fatalf("expected 1 distilled digest stamped DigestKindAside, got %+v", res.Digests)
		}

		mainAddr := chatSess.GetActiveAddress()
		mainNodes, _ := graphDB.GetSubGraphTimeline(ctx, mainAddr, mainAddr.GraphID)
		foundCompactedDeep := false
		for _, n := range mainNodes {
			if strings.Contains(n.Content, "DEEP_ARCHITECT_TREATISE_OUTPUT") && n.Metadata["context_compacted"] == "true" && !n.Tombstoned {
				foundCompactedDeep = true
			}
		}
		if !foundCompactedDeep {
			t.Errorf("expected deep model node to be marked context_compacted=true while remaining non-tombstoned")
		}

		_ = chatSess.RunTurn(ctx, "After main_digest", ui, ui, testEmitter{})
		client.mu.Lock()
		b := client.capturedBundles["After main_digest"]
		client.mu.Unlock()

		var wm strings.Builder
		for _, ev := range b.Trajectory.WorkingMemory {
			wm.WriteString(ev.Content + "\n")
		}
		if strings.Contains(wm.String(), "DEEP_ARCHITECT_TREATISE_OUTPUT") {
			t.Errorf("expected compacted deep treatise omitted from WorkingMemory, got:\n%s", wm.String())
		}
		if !strings.Contains(wm.String(), "KEEP_THIS_ASIDE_TURN_VERBATIM") {
			t.Errorf("expected aside turn spliced verbatim into WorkingMemory, got:\n%s", wm.String())
		}
		if !strings.Contains(strings.Join(b.Trajectory.LongTermMemory, "\n"), "DISTILLED_REJOIN_DIGEST_BODY") {
			t.Errorf("expected distilled deep digest in LongTermMemory, got %+v", b.Trajectory.LongTermMemory)
		}
	})

	t.Run("DeterministicFallbackSynthesizeDigestStampsKindAsideWhenDigestManagerIsNil", func(t *testing.T) {
		logger := testLogger()
		workspaceRoot := t.TempDir()
		spaceID := "golang"
		chatID := "chat-aside-fallback-kind"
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
				{Text: "Main answer"},
				{Text: "Aside answer"},
			},
		}
		mgr := session.NewManager(logger, reg, svcMgr, client, nil, nil)
		ui := &testUI{reviewApproved: true}

		if err := mgr.RunTurn(ctx, spaceID, chatID, "Seed turn", ui, ui, testEmitter{}); err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		asideAddr, _, err := mgr.StartAsideBranch(ctx, spaceID, chatID, uuid.Nil(), ui)
		if err != nil {
			t.Fatalf("StartAsideBranch failed: %v", err)
		}
		if err := mgr.RunAsideTurn(ctx, spaceID, chatID, asideAddr.SubGraph.Name, "Fallback aside question", session.TurnOptions{}, ui, ui, testEmitter{}); err != nil {
			t.Fatalf("RunAsideTurn failed: %v", err)
		}
		res, err := mgr.RejoinAsideBranch(ctx, spaceID, chatID, asideAddr.SubGraph.Name, thinkgraph.BranchJoinAsideDigest, ui)
		if err != nil {
			t.Fatalf("RejoinAsideBranch(fallback) failed: %v", err)
		}
		if len(res.Digests) != 1 || res.Digests[0].Kind != thinkgraph.DigestKindAside {
			t.Fatalf("expected fallbackSynthesizeDigest to stamp DigestKindAside, got %+v", res.Digests)
		}
	})
}
