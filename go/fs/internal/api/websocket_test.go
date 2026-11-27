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
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

func TestWebSocketUI_RoutingAndBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var ui *api.TurnUI
	var connectionManager *api.ConnectionManager
	uiReady := make(chan struct{})
	chunkChan := make(chan thinkspace.NodeChunk, 10)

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

	nodeID := uuid.NewV7()
	go func() {
		ui.OnTextChunk(thinkspace.NodeChunk{NodeID: nodeID, Text: "hello world"})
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

	reviewDone := make(chan turn.CandidateReviewSelection)
	go func() {
		reviewDone <- ui.ReviewCandidateRoster("Pick winner", []turn.CandidateReviewOption{
			{CandidateID: "cand-1", BranchRef: "candidate/cand-1", AgentID: "agent-1", Passed: true},
			{CandidateID: "cand-2", BranchRef: "candidate/cand-2", AgentID: "agent-2", Passed: false},
		})
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read review request: %v", err)
	}
	if !strings.Contains(string(data), "candidate/cand-2") {
		t.Errorf("expected outbound requestReview JSON to include full candidate roster, got: %s", string(data))
	}
	connectionManager.PushReviewDecision("candidate/cand-2", true, "ship cand-2")

	select {
	case sel := <-reviewDone:
		if !sel.Accepted || sel.SelectedBranch != "candidate/cand-2" || sel.Reason != "ship cand-2" {
			t.Errorf("unexpected roster review selection: %+v", sel)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for review channel to unblock")
	}

	ctxDone := make(chan turn.ContextApprovalDecision)
	go func() {
		ctxDone <- ui.ReviewContext(turn.TurnContext{SpaceID: "space-1", ChatID: "chat-1"})
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read preview context request: %v", err)
	}
	connectionManager.PushContextApproval(turn.ContextApprovalDecision{Approved: true, RetainedFilePaths: []string{"src/main.go"}})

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
		if sel := cm.ReviewCandidateRoster("Pick", []turn.CandidateReviewOption{{CandidateID: "x", BranchRef: "candidate/x"}}); sel.Accepted {
			t.Errorf("expected Accepted=false on cancelled ReviewCandidateRoster")
		}
		if dec := cm.ReviewContext(turn.TurnContext{}); dec.Approved {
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

		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				break
			}
		}
	})

	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	conn1, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial conn1 failed: %v", err)
	}
	<-attached

	outcomeCh := make(chan turn.CandidateReviewSelection, 1)
	go func() {
		outcomeCh <- broker.ReviewCandidateRoster("Pick candidate", []turn.CandidateReviewOption{
			{CandidateID: "cand-reconnect", BranchRef: "candidate/cand-reconnect", Passed: true},
		})
	}()

	_, firstMsg, err := conn1.Read(ctx)
	if err != nil {
		t.Fatalf("conn1 read failed: %v", err)
	}
	if !strings.Contains(string(firstMsg), "candidate/cand-reconnect") {
		t.Fatalf("expected conn1 to receive candidate review request, got: %s", string(firstMsg))
	}

	_ = conn1.Close(websocket.StatusNormalClosure, "refreshing")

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

	broker.PushReviewDecision("candidate/cand-reconnect", true, "approved after refresh")

	select {
	case out := <-outcomeCh:
		if !out.Accepted || out.SelectedBranch != "candidate/cand-reconnect" || out.Reason != "approved after refresh" {
			t.Errorf("unexpected review outcome after reconnect: %+v", out)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for broker to unblock after reconnect")
	}
}
