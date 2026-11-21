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
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

func TestWebSocketUI_RoutingAndBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var ui *api.TurnUI
	var connectionManager *api.ConnectionManager
	uiReady := make(chan struct{})
	chunkChan := make(chan workspace.NodeChunk, 10)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Fatalf("failed to accept ws: %v", err)
		}

		connectionManager = api.NewConnectionManager(r.Context(), conn, chunkChan, nil)
		ui = api.NewTurnUI(connectionManager)
		close(uiReady)

		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				break
			}
		}
	})

	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("failed to dial websocket: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	<-uiReady

	// Test 1: OnTextChunk routing pushes to chunkChan via embedded struct
	nodeID := uuid.NewV7()
	go func() {
		ui.OnTextChunk(workspace.NodeChunk{NodeID: nodeID, Text: "hello world"})
	}()

	select {
	case chunk := <-chunkChan:
		if chunk.Text != "hello world" {
			t.Errorf("expected text 'hello world', got '%s'", chunk.Text)
		}
		if chunk.NodeID != nodeID {
			t.Errorf("expected nodeId %s, got '%s'", nodeID.String(), chunk.NodeID.String())
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for chunkChan push")
	}

	// Test 2: StreamGraphEvent routing via TurnUI with domain address
	graphNodeID := uuid.NewV7()
	node := thinkgraph.Node{
		Event: thinkgraph.Event{
			ID:      graphNodeID,
			Type:    thinkgraph.EventModel,
			Content: "Durable node test",
		},
	}

	address := &thinkgraph.ChatAddress{
		ProjectID: "space-1",
		ChatID:    "chat-1",
		SubGraph: thinkgraph.SubGraph{
			Name: "main",
		},
	}

	go func() {
		ui.StreamGraphEvent(address, node)
	}()

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read streamed graph event: %v", err)
	}

	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	streamedEvent, ok := result["streamedGraphEvent"].(map[string]any)
	if !ok {
		t.Fatalf("expected streamedGraphEvent wrapper")
	}

	if streamedEvent["projectionId"] != "main" {
		t.Errorf("expected scoped ProjectionID 'main' to be attached to envelope, got: %v", streamedEvent["projectionId"])
	}

	graphEvent, ok := streamedEvent["event"].(map[string]any)
	if !ok {
		t.Fatalf("expected nested 'event' object")
	}
	if graphEvent["id"] != graphNodeID.String() {
		t.Errorf("expected node ID %s, got: %v", graphNodeID.String(), graphEvent["id"])
	}

	// Test 3: ChooseNextStep Blocking and Channel Push via embedded struct
	type stratRes struct {
		strategy   flows.FlowStrategy
		autoAccept bool
	}
	strategyChosen := make(chan stratRes)
	go func() {
		s, a := ui.ChooseNextStep()
		strategyChosen <- stratRes{strategy: s, autoAccept: a}
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read strategy request: %v", err)
	}

	var reqPayload struct {
		RequestStrategy struct {
			Active bool `json:"active"`
		} `json:"requestStrategy"`
	}

	if err := json.Unmarshal(data, &reqPayload); err != nil {
		t.Fatalf("failed to unmarshal strategy request: %v", err)
	}
	if !reqPayload.RequestStrategy.Active {
		t.Errorf("expected active true, got false")
	}

	connectionManager.PushStrategy(flows.StrategyRefine, true)

	select {
	case res := <-strategyChosen:
		if res.strategy != flows.StrategyRefine {
			t.Errorf("expected StrategyRefine, got %v", res.strategy)
		}
		if !res.autoAccept {
			t.Errorf("expected autoAccept true, got false")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for strategy channel to unblock")
	}

	// Test 4: ConfirmTransition Blocking and Channel Push via embedded struct
	transitionChosen := make(chan bool)
	go func() {
		transitionChosen <- ui.ConfirmTransition("golang", "need code")
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read transition request: %v", err)
	}

	var transPayload struct {
		RequestTransition struct {
			TargetThinkState string `json:"targetThinkState"`
			Reasoning        string `json:"reasoning"`
		} `json:"requestTransition"`
	}

	if err := json.Unmarshal(data, &transPayload); err != nil {
		t.Fatalf("failed to unmarshal transition request: %v", err)
	}
	if transPayload.RequestTransition.TargetThinkState != "golang" {
		t.Errorf("expected golang, got %s", transPayload.RequestTransition.TargetThinkState)
	}

	connectionManager.PushTransitionDecision(true)

	select {
	case decision := <-transitionChosen:
		if !decision {
			t.Errorf("expected transition decision true, got false")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for transition channel to unblock")
	}

	// Test 5: ReviewCandidate Blocking and Channel Push
	type revRes struct {
		accepted bool
		reason   string
	}
	reviewDone := make(chan revRes)
	go func() {
		acc, rsn := ui.ReviewCandidate("candidate/cand-1")
		reviewDone <- revRes{accepted: acc, reason: rsn}
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read review request: %v", err)
	}
	connectionManager.PushReviewDecision(true, "ship it")

	select {
	case res := <-reviewDone:
		if !res.accepted || res.reason != "ship it" {
			t.Errorf("unexpected review result: %+v", res)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for review channel to unblock")
	}

	// Test 6: ReviewContext Blocking and Channel Push
	ctxDone := make(chan session.ContextApprovalDecision)
	go func() {
		ctxDone <- ui.ReviewContext(session.TurnContext{SpaceID: "space-1", ChatID: "chat-1"})
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read preview context request: %v", err)
	}
	connectionManager.PushContextApproval(session.ContextApprovalDecision{Approved: true, RetainedFilePaths: []string{"src/main.go"}})

	select {
	case dec := <-ctxDone:
		if !dec.Approved || len(dec.RetainedFilePaths) != 1 || dec.RetainedFilePaths[0] != "src/main.go" {
			t.Errorf("unexpected context approval decision: %+v", dec)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for context approval channel to unblock")
	}
}

func TestConnectionManager_UnblocksImmediatelyOnContextCancel(t *testing.T) {
	connCtx, cancel := context.WithCancel(context.Background())
	cm := api.NewConnectionManager(connCtx, nil, nil, nil)

	done := make(chan struct{})
	go func() {
		if strategy, autoAccept := cm.ChooseNextStep(); strategy != flows.StrategySkip || autoAccept {
			t.Errorf("expected StrategySkip on cancelled context, got %v (auto=%v)", strategy, autoAccept)
		}
		if approved := cm.ConfirmTransition("golang", "test"); approved {
			t.Errorf("expected false on cancelled ConfirmTransition")
		}
		if acc, _ := cm.ReviewCandidate("candidate/x"); acc {
			t.Errorf("expected false on cancelled ReviewCandidate")
		}
		if dec := cm.ReviewContext(session.TurnContext{}); dec.Approved {
			t.Errorf("expected false on cancelled ReviewContext")
		}
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("ConnectionManager blocked after context cancellation (goroutine leak)")
	}
}

func TestChatBroker_SurvivesDisconnectAndReplaysPendingPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	connCount := 0
	attached := make(chan int, 2)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Fatalf("failed to accept ws: %v", err)
		}
		connCount++
		id := connCount
		cm := api.NewConnectionManager(r.Context(), conn, nil, nil)
		broker.Attach(cm)
		defer broker.Detach(cm)
		attached <- id

		// Pump incoming frames so WebSocket close handshakes complete immediately on disconnect.
		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				break
			}
		}
	})

	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	// 1. Connect client 1 and block on ReviewCandidate
	conn1, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial conn1 failed: %v", err)
	}
	<-attached

	type reviewOutcome struct {
		accepted bool
		reason   string
	}
	outcomeCh := make(chan reviewOutcome, 1)
	go func() {
		acc, rsn := broker.ReviewCandidate("candidate/cand-reconnect")
		outcomeCh <- reviewOutcome{accepted: acc, reason: rsn}
	}()

	_, firstMsg, err := conn1.Read(ctx)
	if err != nil {
		t.Fatalf("conn1 read failed: %v", err)
	}
	if !strings.Contains(string(firstMsg), "candidate/cand-reconnect") {
		t.Fatalf("expected conn1 to receive candidate review request, got: %s", string(firstMsg))
	}

	// 2. Simulate page refresh: close conn1 while broker is still waiting for user input
	_ = conn1.Close(websocket.StatusNormalClosure, "refreshing")

	// 3. Connect client 2 and verify pending review prompt is automatically replayed
	conn2, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial conn2 failed: %v", err)
	}
	defer conn2.Close(websocket.StatusNormalClosure, "")
	<-attached

	_, replayedMsg, err := conn2.Read(ctx)
	if err != nil {
		t.Fatalf("conn2 read replayed prompt failed: %v", err)
	}
	if !strings.Contains(string(replayedMsg), "candidate/cand-reconnect") {
		t.Fatalf("expected conn2 to receive replayed candidate review request, got: %s", string(replayedMsg))
	}

	// 4. Respond via broker and confirm blocked turn unblocks cleanly
	broker.PushReviewDecision(true, "approved after refresh")

	select {
	case out := <-outcomeCh:
		if !out.accepted || out.reason != "approved after refresh" {
			t.Errorf("unexpected review outcome after reconnect: %+v", out)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for broker to unblock after reconnect")
	}
}
