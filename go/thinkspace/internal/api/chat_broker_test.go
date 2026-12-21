package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type wsHarness struct {
	server *httptest.Server
	wsURL  string
}

func newBrokerWSHarness(t *testing.T, broker *api.ChatBroker, attached chan<- *api.ConnectionManager) *wsHarness {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		cm := api.NewConnectionManager(r.Context(), conn, nil)
		broker.Attach(cm)
		defer broker.Detach(cm)
		if attached != nil {
			attached <- cm
		}
		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				break
			}
		}
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &wsHarness{
		server: srv,
		wsURL:  "ws" + strings.TrimPrefix(srv.URL, "http"),
	}
}

func TestChatBroker_BroadcastsAuthoritativeChatRuntimeState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	broker.SetCoordinate("golang", "chat-runtime-1")

	attached := make(chan *api.ConnectionManager, 1)
	harness := newBrokerWSHarness(t, broker, attached)

	conn, _, err := websocket.Dial(ctx, harness.wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	<-attached

	readRuntimeFrame := func() *pb.ChatRuntimeState {
		t.Helper()
		_, raw, rErr := conn.Read(ctx)
		if rErr != nil {
			t.Fatalf("conn.Read(ChatRuntimeState) failed: %v", rErr)
		}
		var ev pb.WSEvent
		if uErr := strictProtoUnmarshaler.Unmarshal(raw, &ev); uErr != nil {
			t.Fatalf("strict unmarshal WSEvent failed: %v\nraw: %s", uErr, string(raw))
		}
		if ev.GetChatRuntimeState() == nil {
			t.Fatalf("expected ChatRuntimeState payload, got %+v", ev.Payload)
		}
		return ev.GetChatRuntimeState()
	}

	st0 := readRuntimeFrame()
	if st0.SpaceId != "golang" || st0.ChatId != "chat-runtime-1" || st0.MainTurnActive || st0.MainAwaitingHumanGate || len(st0.ActiveAsideBranches) != 0 {
		t.Fatalf("expected idle runtime state on initial Attach, got %+v", st0)
	}

	if _, ok := broker.TryStartTurnContext(); !ok {
		t.Fatalf("TryStartTurnContext failed")
	}
	st1 := readRuntimeFrame()
	if !st1.MainTurnActive || st1.MainAwaitingHumanGate {
		t.Fatalf("expected MainTurnActive=true MainAwaitingHumanGate=false, got %+v", st1)
	}

	if _, ok := broker.TryStartAsideTurnContext("aside-99"); !ok {
		t.Fatalf("TryStartAsideTurnContext failed")
	}
	st2 := readRuntimeFrame()
	if !st2.MainTurnActive || len(st2.ActiveAsideBranches) != 1 || st2.ActiveAsideBranches[0] != "aside-99" {
		t.Fatalf("expected ActiveAsideBranches=['aside-99'] with MainTurnActive=true, got %+v", st2)
	}

	gateDone := make(chan gate.ContextApprovalDecision, 1)
	go func() {
		gateDone <- broker.ReviewContext(gate.TurnContext{SpaceID: "golang", ChatID: "chat-runtime-1"})
	}()
	stGateEnter := readRuntimeFrame()
	if !stGateEnter.MainTurnActive || !stGateEnter.MainAwaitingHumanGate {
		t.Fatalf("expected MainTurnActive=true MainAwaitingHumanGate=true on gate entry, got %+v", stGateEnter)
	}
	if _, rawPreview, pErr := conn.Read(ctx); pErr != nil || !strings.Contains(string(rawPreview), "previewContext") {
		t.Fatalf("expected previewContext frame after runtime gate update, got %q (err=%v)", string(rawPreview), pErr)
	}
	broker.PushContextApproval(gate.ContextApprovalDecision{Approved: true})
	<-gateDone

	stGateExit := readRuntimeFrame()
	if !stGateExit.MainTurnActive || stGateExit.MainAwaitingHumanGate {
		t.Fatalf("expected MainTurnActive=true MainAwaitingHumanGate=false on gate exit, got %+v", stGateExit)
	}

	broker.FinishAsideTurn("aside-99")
	st3 := readRuntimeFrame()
	if !st3.MainTurnActive || len(st3.ActiveAsideBranches) != 0 {
		t.Fatalf("expected empty ActiveAsideBranches while main still active, got %+v", st3)
	}

	broker.FinishTurn()
	st4 := readRuntimeFrame()
	if st4.MainTurnActive || st4.MainAwaitingHumanGate || len(st4.ActiveAsideBranches) != 0 {
		t.Fatalf("expected completely idle runtime state after FinishTurn, got %+v", st4)
	}
}

func TestChatBroker_TurnConcurrencyLockCancelAndReuse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)

	turnCtx, ok := broker.TryStartTurnContext()
	if !ok || turnCtx == nil {
		t.Fatalf("expected first TryStartTurnContext() to succeed")
	}
	if broker.TryStartTurn() {
		t.Fatalf("expected concurrent TryStartTurn() while active to return false")
	}

	gateRes := make(chan bool, 1)
	go func() {
		approved, _, _ := broker.ReviewEpicPlan(&flows.EpicGraphPlan{
			Goal:     "Cancel mid-blueprint",
			Packages: []flows.WorkPackage{{ID: "wp-1", Instruction: "Do A"}},
		})
		gateRes <- approved
	}()

	waitForPendingPrompt(t, ctx, broker)
	if !broker.CancelActiveTurn() {
		t.Errorf("expected CancelActiveTurn() to report active turn cancelled")
	}
	if err := turnCtx.Err(); err != context.Canceled {
		t.Errorf("expected per-turn context to be Canceled, got %v", err)
	}
	select {
	case approved := <-gateRes:
		if approved {
			t.Errorf("expected cancelled ReviewEpicPlan to return approved=false")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("ReviewEpicPlan remained blocked after CancelActiveTurn()")
	}

	broker.FinishTurn()

	turnCtx2, ok2 := broker.TryStartTurnContext()
	if !ok2 || turnCtx2.Err() != nil {
		t.Fatalf("expected subsequent turn on same broker to start cleanly, ok=%v err=%v", ok2, turnCtx2.Err())
	}
	broker.FinishTurn()
}

func TestChatBroker_ConcurrentAsideLaneIsolationAndCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)

	mainCtx, mainOK := broker.TryStartTurnContext()
	if !mainOK || mainCtx == nil {
		t.Fatalf("expected primary turn to start")
	}
	defer broker.FinishTurn()

	asideCtx, asideOK := broker.TryStartAsideTurnContext("aside-1")
	if !asideOK || asideCtx == nil {
		t.Fatalf("expected aside turn to start concurrently with active primary turn")
	}
	if _, dupOK := broker.TryStartAsideTurnContext("aside-1"); dupOK {
		t.Errorf("expected duplicate turn on same aside branch to be rejected")
	}

	if !broker.CancelAsideTurn("aside-1") {
		t.Errorf("expected CancelAsideTurn('aside-1') to report active aside cancelled")
	}
	if asideCtx.Err() != context.Canceled {
		t.Errorf("expected asideCtx to be Canceled, got %v", asideCtx.Err())
	}
	if mainCtx.Err() != nil {
		t.Errorf("expected primary turn context to remain active after CancelAsideTurn, got %v", mainCtx.Err())
	}

	broker.FinishAsideTurn("aside-1")

	asideCtx2, asideOK2 := broker.TryStartAsideTurnContext("aside-1")
	if !asideOK2 || asideCtx2.Err() != nil {
		t.Fatalf("expected aside-1 slot to be reusable after FinishAsideTurn")
	}
	defer broker.FinishAsideTurn("aside-1")

	if !broker.CancelActiveTurn() {
		t.Errorf("expected CancelActiveTurn to cancel primary turn")
	}
	if asideCtx2.Err() != nil {
		t.Errorf("expected asideCtx2 to remain active after CancelActiveTurn, got %v", asideCtx2.Err())
	}
}

func TestChatBroker_DetachedNilSafetyAndStreamForwarding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	addr := &thinkgraph.ChatAddress{
		ProjectID: "space-a",
		ChatID:    "chat-1",
		SubGraph:  thinkgraph.SubGraph{Name: "aside-77"},
	}

	if broker.HasActiveConn() {
		t.Errorf("expected HasActiveConn() false when no ConnectionManager is attached")
	}
	broker.StreamTextChunk(addr, uuid.NewV7(), "dropped safely")
	broker.Emit("manager", []byte(`{"telemetryEvent":{}}`))
	broker.StreamGraphEvent(addr, thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "offline node")})

	attached := make(chan *api.ConnectionManager, 1)
	harness := newBrokerWSHarness(t, broker, attached)

	conn, _, err := websocket.Dial(ctx, harness.wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	cm := <-attached

	if !broker.HasActiveConn() {
		t.Errorf("expected HasActiveConn() true after Attach")
	}

	chunkID := uuid.NewV7()
	broker.StreamTextChunk(addr, chunkID, "live delta")
	_, chunkBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("conn.Read(ChatStream) failed: %v", err)
	}
	var chunkEv pb.WSEvent
	if err := strictProtoUnmarshaler.Unmarshal(chunkBytes, &chunkEv); err != nil {
		t.Fatalf("strict unmarshal ChatStream failed: %v", err)
	}
	if chunkEv.GetChatStream().GetNodeId() != chunkID.String() ||
		chunkEv.GetChatStream().GetText() != "live delta" ||
		chunkEv.GetChatStream().GetCoordinate().GetSpaceId() != "space-a" ||
		chunkEv.GetChatStream().GetCoordinate().GetChatId() != "chat-1" ||
		chunkEv.GetChatStream().GetCoordinate().GetProjectionId() != "aside-77" {
		t.Errorf("unexpected ChatStream frame: %+v", chunkEv.GetChatStream())
	}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Hello broker")
	broker.StreamGraphEvent(addr, thinkgraph.Node{Event: ev})

	_, rawBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("conn.Read(StreamedGraphEvent) failed: %v", err)
	}
	if !strings.Contains(string(rawBytes), "Hello broker") || !strings.Contains(string(rawBytes), "aside-77") {
		t.Errorf("unexpected streamed graph event JSON: %s", string(rawBytes))
	}

	otherCM := api.NewConnectionManager(ctx, nil, nil)
	broker.Detach(otherCM)
	if !broker.HasActiveConn() {
		t.Errorf("detaching non-active ConnectionManager should leave active connection intact")
	}

	broker.Detach(cm)
	if broker.HasActiveConn() {
		t.Errorf("expected HasActiveConn() false after detaching active ConnectionManager")
	}
}

func TestChatBroker_GatekeeperMethodsModelFallbackFlowRecoveryAndContextCancelUnblock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	attached := make(chan *api.ConnectionManager, 1)
	harness := newBrokerWSHarness(t, broker, attached)

	conn, _, err := websocket.Dial(ctx, harness.wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	<-attached

	fbDone := make(chan gate.ModelFallbackDecision, 1)
	go func() {
		fbDone <- broker.ResolveModelFallback(gate.ModelFallbackRequest{
			SpaceID:       "s1",
			ChatID:        "c1",
			Role:          "manager",
			PrimaryModel:  "gemini-4-carbon",
			FallbackModel: "gemini-4-helium",
			Reason:        "503 overloaded",
		})
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestModelFallback") {
		t.Fatalf("expected requestModelFallback frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushModelFallbackDecision(gate.ModelFallbackDecision{
		Action: gate.ModelFallbackUseFallback,
		Scope:  gate.FallbackScopeToday,
	})
	gotFB := <-fbDone
	if gotFB.Action != gate.ModelFallbackUseFallback || gotFB.Scope != gate.FallbackScopeToday {
		t.Errorf("unexpected ResolveModelFallback decision: %+v", gotFB)
	}

	recDone := make(chan flows.NodeRecoveryDecision, 1)
	go func() {
		recDone <- broker.RecoverEpicNodes([]flows.WorkPackage{
			{ID: "agent-1", Title: "agent-1", Status: flows.WorkPackageFailed, FailureTrace: "429 RESOURCE_EXHAUSTED"},
		}, "Auto-retry failed. Retry or cancel?")
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestFlowRecovery") {
		t.Fatalf("expected requestFlowRecovery frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushFlowRecoveryDecision(flows.NodeRecoveryDecision{
		Action:   flows.RecoveryRetry,
		Guidance: "Budget topped up",
	})
	gotRec := <-recDone
	if gotRec.Action != flows.RecoveryRetry || gotRec.Guidance != "Budget topped up" {
		t.Errorf("unexpected RecoverEpicNodes decision: %+v", gotRec)
	}

	scaffDone := make(chan bool, 1)
	go func() {
		scaffDone <- broker.ConfirmScaffold(tools.ScaffoldApprovalRequest{
			Reasoning: "scaffold domain",
			Spec: thinkspace.ScaffoldSpec{
				ThinkState:         "golang",
				RecommendedRuntime: thinkstate.RuntimeContainer,
			},
		})
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestScaffold") {
		t.Fatalf("expected requestScaffold frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushScaffoldDecision(true)
	if !<-scaffDone {
		t.Errorf("expected ConfirmScaffold to return true")
	}

	richScaffDone := make(chan tools.ScaffoldApprovalDecision, 1)
	go func() {
		richScaffDone <- broker.ConfirmScaffoldWithDecision(tools.ScaffoldApprovalRequest{
			Reasoning: "TypeScript safe local setup",
			Spec: thinkspace.ScaffoldSpec{
				ThinkState:             "typescript",
				HasToolchain:           true,
				RecommendedRuntime:     thinkstate.RuntimeContainer,
				RecommendedLocalVerify: thinkstate.VerifyLevelSafe,
				LocalProfiles: []thinkspace.LocalVerifyProfile{
					{
						Level:           thinkstate.VerifyLevelSafe,
						Ready:           true,
						ActiveCommands:  []string{"npx tsc --noEmit"},
						SkippedCommands: []string{"npx vitest run"},
					},
				},
			},
		})
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "skippedCommands") {
		t.Fatalf("expected enriched requestScaffold frame with localProfiles.skippedCommands, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushScaffoldDecisionResult(tools.ScaffoldApprovalDecision{
		Approved:         true,
		SelectedRuntime:  thinkstate.RuntimeLocal,
		LocalVerify:      thinkstate.VerifyLevelNone,
		CustomConfigYAML: "typescript:\n  version: 3\n",
	})
	gotRichScaff := <-richScaffDone
	if !gotRichScaff.Approved ||
		gotRichScaff.SelectedRuntime != thinkstate.RuntimeLocal ||
		gotRichScaff.LocalVerify != thinkstate.VerifyLevelNone ||
		!strings.Contains(gotRichScaff.CustomConfigYAML, "version: 3") {
		t.Errorf("unexpected ConfirmScaffoldWithDecision result: %+v", gotRichScaff)
	}

	ctxDone := make(chan gate.ContextApprovalDecision, 1)
	go func() {
		ctxDone <- broker.ReviewContext(gate.TurnContext{SpaceID: "s1", ChatID: "c1"})
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "previewContext") {
		t.Fatalf("expected previewContext frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushContextApproval(gate.ContextApprovalDecision{Approved: true, RetainedFilePaths: []string{"src/a.go"}})
	dec := <-ctxDone
	if !dec.Approved || len(dec.RetainedFilePaths) != 1 || dec.RetainedFilePaths[0] != "src/a.go" {
		t.Errorf("unexpected ReviewContext decision: %+v", dec)
	}

	stratDone := make(chan flows.FlowStrategy, 1)
	go func() {
		s, _ := broker.ChooseNextStep()
		stratDone <- s
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestStrategy") {
		t.Fatalf("expected requestStrategy frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushStrategy(flows.StrategyReview, false)
	if got := <-stratDone; got != flows.StrategyReview {
		t.Errorf("expected StrategyReview, got %v", got)
	}

	type planRevRes struct {
		approved bool
		plan     *flows.EpicGraphPlan
		reason   string
	}
	planDone := make(chan planRevRes, 1)
	origPlan := &flows.EpicGraphPlan{
		Goal: "Refactor models",
		Packages: []flows.WorkPackage{
			{ID: "wp-1", Title: "Core", Instruction: "Add ModelSpec", AgentCount: 1},
		},
	}
	go func() {
		ok, tuned, r := broker.ReviewEpicPlan(origPlan)
		planDone <- planRevRes{approved: ok, plan: tuned, reason: r}
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestPlanReview") {
		t.Fatalf("expected requestPlanReview frame, got %q (err=%v)", string(msg), readErr)
	}
	tunedCopy := origPlan.Clone()
	tunedCopy.Packages[0].AgentCount = 2
	broker.PushPlanReviewDecision(facade.PlanReviewDecision{
		Approved:  true,
		TunedPlan: tunedCopy,
		Reason:    "Use 2 agents on wp-1",
	})
	gotPlanRes := <-planDone
	if !gotPlanRes.approved || gotPlanRes.plan == nil || gotPlanRes.plan.Packages[0].AgentCount != 2 || gotPlanRes.reason != "Use 2 agents on wp-1" {
		t.Errorf("unexpected ReviewEpicPlan result: %+v", gotPlanRes)
	}

	cancelCtx, cancelNow := context.WithCancel(context.Background())
	cancelledBroker := api.NewChatBroker(cancelCtx, nil)
	unblocked := make(chan struct{})
	go func() {
		if s, auto := cancelledBroker.ChooseNextStep(); s != flows.StrategySkip || auto {
			t.Errorf("expected StrategySkip on cancelled broker, got %v", s)
		}
		if fbDec := cancelledBroker.ResolveModelFallback(gate.ModelFallbackRequest{PrimaryModel: "m1"}); fbDec.Action != gate.ModelFallbackCancel {
			t.Errorf("expected ModelFallbackCancel on cancelled broker, got %+v", fbDec)
		}
		if recDec := cancelledBroker.RecoverEpicNodes(nil, "recover"); recDec.Action != flows.RecoverySkip {
			t.Errorf("expected RecoverySkip on cancelled broker, got %+v", recDec)
		}
		if cancelledBroker.ConfirmScaffold(tools.ScaffoldApprovalRequest{Reasoning: "x", Spec: thinkspace.ScaffoldSpec{ThinkState: "golang"}}) {
			t.Errorf("expected false ConfirmScaffold on cancelled broker")
		}
		if cancelledBroker.ReviewContext(gate.TurnContext{}).Approved {
			t.Errorf("expected false ReviewContext on cancelled broker")
		}
		if cancelledBroker.ReviewCandidateRoster("pick", []gate.CandidateReviewOption{{CandidateID: "c1", BranchRef: "candidate/c1"}}).Accepted {
			t.Errorf("expected false ReviewCandidateRoster on cancelled broker")
		}
		if ok, _, _ := cancelledBroker.ReviewEpicPlan(origPlan); ok {
			t.Errorf("expected false ReviewEpicPlan on cancelled broker")
		}
		if pg := cancelledBroker.AwaitPhaseGate(flows.PhaseGateRequest{PhaseIndex: 1}, 300); pg.Action != flows.PhaseGateStop {
			t.Errorf("expected PhaseGateStop on cancelled broker, got %+v", pg)
		}
		close(unblocked)
	}()
	cancelNow()

	select {
	case <-unblocked:
	case <-time.After(1 * time.Second):
		t.Fatal("ChatBroker blocked after context cancellation")
	}
}

func TestChatBroker_ReviewEpicPlan_PreservesThinkStateAndRejectsInvalidTunedPlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	origPlan := &flows.EpicGraphPlan{
		Goal: "Polyglot stack feature",
		Packages: []flows.WorkPackage{
			{
				ID:          "wp-backend",
				Title:       "Go Server",
				ThinkState:  "golang",
				Instruction: "Add endpoint",
				TargetFiles: []string{"go-server/src/api.go"},
				AgentCount:  1,
			},
			{
				ID:          "wp-frontend",
				Title:       "Angular View",
				ThinkState:  "angular",
				Instruction: "Add component",
				DependsOn:   []string{"wp-backend"},
				TargetFiles: []string{"angular-view/src/app.ts"},
				AgentCount:  1,
			},
		},
	}

	pbPlan := facade.MapEpicPlanToProto(origPlan)
	pbPlan.Packages[0].AgentCount = 2
	wireTuned := facade.MapEpicPlanFromProto(pbPlan)

	resCh := make(chan *flows.EpicGraphPlan, 1)
	go func() {
		_, merged, _ := broker.ReviewEpicPlan(origPlan)
		resCh <- merged
	}()
	waitForPendingPrompt(t, ctx, broker)
	broker.PushPlanReviewDecision(facade.PlanReviewDecision{
		Approved:  true,
		TunedPlan: wireTuned,
	})

	merged := <-resCh
	if merged == nil || merged.Packages[0].AgentCount != 2 {
		t.Fatalf("expected tuned AgentCount=2, got %+v", merged)
	}
	if merged.Packages[0].ThinkState != "golang" || merged.Packages[1].ThinkState != "angular" {
		t.Fatalf("ReviewEpicPlan lost ThinkState domain assignments after UI tuning: %+v", merged.Packages)
	}

	badTuned := origPlan.Clone()
	badTuned.Packages[0].TargetFiles = []string{"../../etc/passwd"}
	go func() {
		_, safeMerged, _ := broker.ReviewEpicPlan(origPlan)
		resCh <- safeMerged
	}()
	waitForPendingPrompt(t, ctx, broker)
	broker.PushPlanReviewDecision(facade.PlanReviewDecision{
		Approved:  true,
		TunedPlan: badTuned,
	})
	safeMerged := <-resCh
	if safeMerged == nil || safeMerged.Packages[0].TargetFiles[0] != "go-server/src/api.go" {
		t.Errorf("expected invalid tunedPlan to fall back to origPlan, got %+v", safeMerged)
	}
}

func TestChatBroker_CancelPendingGateAndWait_AndMultiBranchReviewCapabilities(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	broker := api.NewChatBroker(ctx, logger)
	broker.SetCoordinate("concept", "chat-preempt")

	t.Run("PreemptsParkedGateButNotActivelyExecutingTurn", func(t *testing.T) {
		if _, started := broker.TryStartTurnContext(); !started {
			t.Fatalf("expected initial TryStartTurnContext to succeed")
		}

		gateExited := make(chan gate.CandidateReviewSelection, 1)
		go func() {
			defer broker.FinishTurn()
			gateExited <- broker.ReviewCandidateRoster("Recovered orphan candidates", []gate.CandidateReviewOption{
				{CandidateID: "cand-1", BranchRef: "candidate/cand-1", Passed: true},
			})
		}()

		waitForPendingPrompt(t, ctx, broker)
		snap := broker.SnapshotRuntimeState()
		if !snap.MainTurnActive || !snap.MainAwaitingHumanGate {
			t.Fatalf("expected MainTurnActive=true and MainAwaitingHumanGate=true while parked, got %+v", snap)
		}

		if !broker.CancelPendingGateAndWait(2 * time.Second) {
			t.Fatalf("expected CancelPendingGateAndWait to preempt parked review gate")
		}
		if sel := <-gateExited; sel.Accepted {
			t.Errorf("expected preempted review gate to resolve with Accepted=false, got %+v", sel)
		}

		if _, startedAfterPreempt := broker.TryStartTurnContext(); !startedAfterPreempt {
			t.Fatalf("expected TryStartTurnContext to succeed immediately after preempting parked gate")
		}
		if broker.CancelPendingGateAndWait(30 * time.Millisecond) {
			t.Errorf("expected CancelPendingGateAndWait to return false when turn is actively executing")
		}
		broker.FinishTurn()
	})

	t.Run("MultiBranchReviewAndMergeStrategyCapabilities", func(t *testing.T) {
		if _, started := broker.TryStartTurnContext(); !started {
			t.Fatalf("TryStartTurnContext failed")
		}
		defer broker.FinishTurn()

		type stratResult struct {
			strategy   flows.FlowStrategy
			autoAccept bool
			retention  string
		}
		stratCh := make(chan stratResult, 1)
		go func() {
			s, auto, ret := broker.ChooseNextStepWithCapabilities(true, true)
			stratCh <- stratResult{strategy: s, autoAccept: auto, retention: ret}
		}()

		waitForPendingPrompt(t, ctx, broker)
		broker.PushStrategy(flows.StrategyMerge, true)
		gotStrat := <-stratCh
		if gotStrat.strategy != flows.StrategyMerge || !gotStrat.autoAccept {
			t.Fatalf("expected StrategyMerge with autoAccept=true, got %+v", gotStrat)
		}

		revCh := make(chan gate.CandidateReviewSelection, 1)
		go func() {
			revCh <- broker.ReviewCandidateRoster("Select branches", []gate.CandidateReviewOption{
				{CandidateID: "cand-1", BranchRef: "candidate/cand-1", Passed: true},
				{CandidateID: "cand-2", BranchRef: "candidate/cand-2", Passed: true},
			})
		}()

		waitForPendingPrompt(t, ctx, broker)
		broker.PushReviewDecision("", true, "Merge both chapters", "candidate/cand-1", "candidate/cand-2")
		gotRev := <-revCh
		if !gotRev.Accepted || gotRev.SelectedBranch != "candidate/cand-1" {
			t.Fatalf("unexpected primary branch on multi-select review decision: %+v", gotRev)
		}
		if eff := gotRev.EffectiveSelectedBranches(); len(eff) != 2 || eff[0] != "candidate/cand-1" || eff[1] != "candidate/cand-2" {
			t.Errorf("expected EffectiveSelectedBranches=[candidate/cand-1, candidate/cand-2], got %v", eff)
		}
	})
}

func TestChatBroker_PhaseGatePauseResumeAndZeroDurationManualMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("PauseThenResumeCompletesRemainingCountdown", func(t *testing.T) {
		broker := api.NewChatBroker(ctx, nil)
		attached := make(chan *api.ConnectionManager, 1)
		harness := newBrokerWSHarness(t, broker, attached)

		conn, _, err := websocket.Dial(ctx, harness.wsURL, nil)
		if err != nil {
			t.Fatalf("websocket.Dial failed: %v", err)
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		<-attached

		resCh := make(chan flows.PhaseGateDecision, 1)
		go func() {
			resCh <- broker.AwaitPhaseGateWithDuration(flows.PhaseGateRequest{
				PhaseIndex:        2,
				TotalPackages:     4,
				CompletedPackages: 2,
				Prompt:            "Phase 2 complete.",
			}, 120*time.Millisecond)
		}()

		_, frame1, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read initial frame failed: %v", err)
		}
		var env1 map[string]map[string]any
		if err := json.Unmarshal(frame1, &env1); err != nil {
			t.Fatalf("unmarshal frame1 failed: %v", err)
		}
		if env1["requestPhaseGate"]["paused"] != false || env1["requestPhaseGate"]["autoContinueAt"] == "" {
			t.Errorf("expected active unpaused deadline in frame1, got %+v", env1["requestPhaseGate"])
		}

		time.Sleep(30 * time.Millisecond)
		broker.SetPhaseGatePaused(true)

		_, frame2, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read paused frame failed: %v", err)
		}
		var env2 map[string]map[string]any
		if err := json.Unmarshal(frame2, &env2); err != nil {
			t.Fatalf("unmarshal frame2 failed: %v", err)
		}
		if env2["requestPhaseGate"]["paused"] != true || env2["requestPhaseGate"]["autoContinueAt"] != "" {
			t.Errorf("expected paused=true and cleared autoContinueAt in frame2, got %+v", env2["requestPhaseGate"])
		}

		broker.SetPhaseGatePaused(false)
		_, frame3, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read resumed frame failed: %v", err)
		}
		var env3 map[string]map[string]any
		if err := json.Unmarshal(frame3, &env3); err != nil {
			t.Fatalf("unmarshal frame3 failed: %v", err)
		}
		if env3["requestPhaseGate"]["paused"] != false || env3["requestPhaseGate"]["autoContinueAt"] == "" {
			t.Errorf("expected resumed autoContinueAt in frame3, got %+v", env3["requestPhaseGate"])
		}

		select {
		case dec := <-resCh:
			if dec.Action != flows.PhaseGateContinue || !dec.AutoContinued {
				t.Errorf("expected AutoContinued PhaseGateContinue after resume, got %+v", dec)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for resumed phase gate timer to expire")
		}
	})

	t.Run("ZeroDurationManualModeWaitsForExplicitDecisionWithoutAutoExpiry", func(t *testing.T) {
		broker := api.NewChatBroker(ctx, nil)
		resCh := make(chan flows.PhaseGateDecision, 1)
		go func() {
			resCh <- broker.AwaitPhaseGate(flows.PhaseGateRequest{
				PhaseIndex: 1,
				Prompt:     "Manual continue only.",
			}, 0)
		}()

		time.Sleep(60 * time.Millisecond)
		broker.SetPhaseGatePaused(true)

		select {
		case unexpected := <-resCh:
			t.Fatalf("0-second manual gate must not auto-expire, got %+v", unexpected)
		default:
		}

		broker.PushPhaseGateDecision(flows.PhaseGateDecision{
			Action: flows.PhaseGateContinue,
		})

		select {
		case dec := <-resCh:
			if dec.Action != flows.PhaseGateContinue || dec.AutoContinued {
				t.Errorf("expected manual PhaseGateContinue (AutoContinued=false), got %+v", dec)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for manual PushPhaseGateDecision")
		}
	})
}
