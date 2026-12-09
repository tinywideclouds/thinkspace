package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

type wsHarness struct {
	server *httptest.Server
	wsURL  string
}

func newBrokerWSHarness(t *testing.T, broker *api.ChatBroker, chunkChan chan<- thinkspace.NodeChunk, attached chan<- *api.ConnectionManager) *wsHarness {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		cm := api.NewConnectionManager(r.Context(), conn, chunkChan, nil)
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

	// Gate blocked during active turn must unblock as soon as CancelActiveTurn() fires
	gateRes := make(chan bool, 1)
	go func() {
		approved, _, _ := broker.ReviewEpicPlan(&flows.EpicGraphPlan{
			Goal:     "Cancel mid-blueprint",
			Packages: []flows.WorkPackage{{ID: "wp-1", Instruction: "Do A"}},
		})
		gateRes <- approved
	}()

	time.Sleep(20 * time.Millisecond)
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

	// Next turn on the same broker must get a fresh non-cancelled context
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

	// Cancelling the aside turn must NOT cancel the active primary turn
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

	// Slot can be reused immediately after FinishAsideTurn
	asideCtx2, asideOK2 := broker.TryStartAsideTurnContext("aside-1")
	if !asideOK2 || asideCtx2.Err() != nil {
		t.Fatalf("expected aside-1 slot to be reusable after FinishAsideTurn")
	}
	defer broker.FinishAsideTurn("aside-1")

	// Cancelling the primary turn must NOT cancel the active aside turn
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

	if broker.GetChunkChannel() != nil {
		t.Errorf("expected nil GetChunkChannel when no ConnectionManager is attached")
	}
	broker.OnTextChunk(thinkspace.NodeChunk{NodeID: uuid.NewV7(), Text: "dropped safely"})
	broker.Emit("manager", []byte(`{"telemetryEvent":{}}`))
	broker.StreamGraphEvent(&thinkgraph.ChatAddress{
		ProjectID: "space-a",
		ChatID:    "chat-1",
		SubGraph:  thinkgraph.SubGraph{Name: "main"},
	}, thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "offline node")})

	chunkCh := make(chan thinkspace.NodeChunk, 4)
	attached := make(chan *api.ConnectionManager, 1)
	harness := newBrokerWSHarness(t, broker, chunkCh, attached)

	conn, _, err := websocket.Dial(ctx, harness.wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	cm := <-attached

	if broker.GetChunkChannel() != chunkCh {
		t.Errorf("expected attached GetChunkChannel to match underlying chunk channel")
	}

	chunkID := uuid.NewV7()
	broker.OnTextChunk(thinkspace.NodeChunk{NodeID: chunkID, Text: "live delta"})
	select {
	case got := <-chunkCh:
		if got.NodeID != chunkID || got.Text != "live delta" {
			t.Errorf("unexpected forwarded chunk: %+v", got)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for forwarded text chunk")
	}

	addr := &thinkgraph.ChatAddress{
		ProjectID: "space-a",
		ChatID:    "chat-1",
		SubGraph:  thinkgraph.SubGraph{Name: "main"},
	}
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Hello broker")
	broker.StreamGraphEvent(addr, thinkgraph.Node{Event: ev})

	_, rawBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("conn.Read failed: %v", err)
	}
	if !strings.Contains(string(rawBytes), "Hello broker") || (!strings.Contains(string(rawBytes), `"projectionId":"main"`) && !strings.Contains(string(rawBytes), `"projectionId": "main"`)) {
		t.Errorf("unexpected streamed graph event JSON: %s", string(rawBytes))
	}

	otherCM := api.NewConnectionManager(ctx, nil, nil, nil)
	broker.Detach(otherCM)
	if broker.GetChunkChannel() != chunkCh {
		t.Errorf("detaching non-active ConnectionManager should leave active connection intact")
	}

	broker.Detach(cm)
	if broker.GetChunkChannel() != nil {
		t.Errorf("expected GetChunkChannel to return nil after detaching active ConnectionManager")
	}
}

func TestChatBroker_GatekeeperMethodsModelFallbackAndContextCancelUnblock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	attached := make(chan *api.ConnectionManager, 1)
	harness := newBrokerWSHarness(t, broker, nil, attached)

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
			FallbackModel: "gemini-4-hydrogen",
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

	scaffDone := make(chan bool, 1)
	go func() {
		scaffDone <- broker.ConfirmScaffold(tools.ScaffoldApprovalRequest{
			TargetThinkState: "golang",
			Reasoning:        "scaffold domain",
			Runtime:          "container",
		})
	}()
	if _, msg, readErr := conn.Read(ctx); readErr != nil || !strings.Contains(string(msg), "requestScaffold") {
		t.Fatalf("expected requestScaffold frame, got %q (err=%v)", string(msg), readErr)
	}
	broker.PushScaffoldDecision(true)
	if !<-scaffDone {
		t.Errorf("expected ConfirmScaffold to return true")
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
		if cancelledBroker.ConfirmScaffold(tools.ScaffoldApprovalRequest{TargetThinkState: "golang", Reasoning: "x"}) {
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

func TestChatBroker_PhaseGatePauseResumeAndZeroDurationManualMode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("PauseThenResumeCompletesRemainingCountdown", func(t *testing.T) {
		broker := api.NewChatBroker(ctx, nil)
		attached := make(chan *api.ConnectionManager, 1)
		harness := newBrokerWSHarness(t, broker, nil, attached)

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
