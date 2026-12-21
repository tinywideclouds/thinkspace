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

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestWebSocketUI_RoutingAndBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var ui *api.TurnUI
	var connectionManager *api.ConnectionManager
	uiReady := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Fatalf("failed to accept ws: %v", err)
		}

		connectionManager = api.NewConnectionManager(r.Context(), conn, nil)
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

	address := &thinkgraph.ChatAddress{
		ProjectID: "space-1",
		ChatID:    "chat-1",
		SubGraph: thinkgraph.SubGraph{
			Name: "main",
		},
	}

	nodeID := uuid.NewV7()
	go func() {
		ui.StreamTextChunk(address, nodeID, "hello world")
	}()

	_, chunkData, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read chat stream frame: %v", err)
	}
	var pbChunkEv pb.WSEvent
	if err := strictProtoUnmarshaler.Unmarshal(chunkData, &pbChunkEv); err != nil {
		t.Fatalf("strict protojson decode of ChatStream failed: %v", err)
	}
	cs := pbChunkEv.GetChatStream()
	if cs == nil ||
		cs.NodeId != nodeID.String() ||
		cs.Text != "hello world" ||
		cs.GetCoordinate().GetSpaceId() != "space-1" ||
		cs.GetCoordinate().GetChatId() != "chat-1" ||
		cs.GetCoordinate().GetProjectionId() != "main" {
		t.Errorf("unexpected ChatStream envelope: %+v", cs)
	}

	graphNodeID := uuid.NewV7()
	node := thinkgraph.Node{
		Event: thinkgraph.Event{
			ID:      graphNodeID,
			Type:    thinkgraph.EventModel,
			Content: "Durable node test",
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

	scaffoldChosen := make(chan bool)
	go func() {
		scaffoldChosen <- ui.ConfirmScaffold(tools.ScaffoldApprovalRequest{
			Reasoning: "need code",
			Spec: thinkspace.ScaffoldSpec{
				ThinkState:         "golang",
				RecommendedRuntime: thinkstate.RuntimeContainer,
			},
		})
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read scaffold request: %v", err)
	}

	var pbScaffEv pb.WSEvent
	if err := strictProtoUnmarshaler.Unmarshal(data, &pbScaffEv); err != nil {
		t.Fatalf("strict protojson decode of RequestScaffold failed: %v", err)
	}
	scaffReq := pbScaffEv.GetRequestScaffold()
	if scaffReq == nil ||
		scaffReq.GetSpec().GetThinkState() != "golang" ||
		scaffReq.GetSpec().GetRecommendedRuntime() != pb.RuntimeKind_RUNTIME_KIND_CONTAINER {
		t.Errorf("expected golang / RUNTIME_KIND_CONTAINER on RequestScaffold.Spec, got %+v", scaffReq)
	}

	connectionManager.PushScaffoldDecision(true)

	select {
	case decision := <-scaffoldChosen:
		if !decision {
			t.Errorf("expected scaffold decision true, got false")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for scaffold channel to unblock")
	}

	reviewDone := make(chan gate.CandidateReviewSelection)
	go func() {
		reviewDone <- ui.ReviewCandidateRoster("Pick winner", []gate.CandidateReviewOption{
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

	ctxDone := make(chan gate.ContextApprovalDecision)
	go func() {
		ctxDone <- ui.ReviewContext(gate.TurnContext{SpaceID: "space-1", ChatID: "chat-1"})
	}()

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("failed to read preview context request: %v", err)
	}
	connectionManager.PushContextApproval(gate.ContextApprovalDecision{Approved: true, RetainedFilePaths: []string{"src/main.go"}})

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
	cm := api.NewConnectionManager(connCtx, nil, nil)

	done := make(chan struct{})
	go func() {
		if strategy, autoAccept := cm.ChooseNextStep(); strategy != flows.StrategySkip || autoAccept {
			t.Errorf("expected StrategySkip on cancelled context, got %v (auto=%v)", strategy, autoAccept)
		}
		if approved := cm.ConfirmScaffold(tools.ScaffoldApprovalRequest{Reasoning: "test", Spec: thinkspace.ScaffoldSpec{ThinkState: "golang"}}); approved {
			t.Errorf("expected false on cancelled ConfirmScaffold")
		}
		if sel := cm.ReviewCandidateRoster("Pick", []gate.CandidateReviewOption{{CandidateID: "x", BranchRef: "candidate/x"}}); sel.Accepted {
			t.Errorf("expected Accepted=false on cancelled ReviewCandidateRoster")
		}
		if dec := cm.ReviewContext(gate.TurnContext{}); dec.Approved {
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